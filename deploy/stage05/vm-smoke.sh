#!/usr/bin/env bash
# Use on GitHub-hosted Ubuntu with KVM and an already verified candidate kit.
set -euo pipefail
[[ $# == 4 || $# == 5 ]] || { printf '%s\n' 'usage: vm-smoke.sh KIT SCRIPTS EVIDENCE REFERENCE_KIT [LOCAL_IMAGES]' >&2; exit 64; }
kit=$(realpath -e "$1")
scripts=$(realpath -e "$2")
out=$(realpath -m "$3")
reference=$(realpath -e "$4")
local_images=${5:-}
mkdir -p "$out"
work=$(mktemp -d)
pid="$work/guest.pid"
cleanup() {
    if sudo test -s "$pid"; then sudo kill "$(sudo cat "$pid")" || true; fi
}
trap cleanup EXIT
if [[ -c /dev/kvm ]]; then
    acceleration=(-accel kvm -cpu host)
    printf '%s\n' kvm > "$out/acceleration.txt"
else
    acceleration=(-accel 'tcg,thread=multi' -cpu max)
    printf '%s\n' tcg > "$out/acceleration.txt"
fi
sudo apt-get update -qq
sudo apt-get install -y -qq qemu-system-x86 qemu-utils cloud-image-utils
base=https://cloud-images.ubuntu.com/noble/current
name=noble-server-cloudimg-amd64.img
for file in SHA256SUMS SHA256SUMS.gpg "$name"; do
    curl --fail --silent --show-error --location --max-redirs 4 --max-time 360 --retry 2 \
        --proto '=https' --proto-redir '=https' "$base/$file" -o "$work/$file"
done
(
    cd "$work"
    gpgv --keyring /usr/share/keyrings/ubuntu-cloudimage-keyring.gpg SHA256SUMS.gpg SHA256SUMS
    awk -v f="$name" '$2==f || $2=="*"f' SHA256SUMS > selected
    test "$(wc -l < selected)" -eq 1
    sha256sum --check selected
)
cp "$work/selected" "$out/ubuntu-image-sha256.txt"
qemu-img create -f qcow2 -F qcow2 -b "$work/$name" "$work/vm.qcow2" 20G
ssh-keygen -q -t ed25519 -N '' -f "$work/fixture-key"
cat > "$work/user-data" <<EOF
#cloud-config
ssh_authorized_keys:
  - $(cat "$work/fixture-key.pub")
growpart:
  mode: auto
resize_rootfs: true
swap:
  size: 0
EOF
printf '%s\n' 'instance-id: hashcrab-stage05-ci' 'local-hostname: hashcrab-stage05-ci' > "$work/meta-data"
cloud-localds "$work/seed.img" "$work/user-data" "$work/meta-data"
sudo qemu-system-x86_64 "${acceleration[@]}" -smp 2 -m 2048 -display none \
    -drive "file=$work/vm.qcow2,if=virtio,format=qcow2" -drive "file=$work/seed.img,if=virtio,format=raw" \
    -netdev user,id=net,hostfwd=tcp:127.0.0.1:22251-:22 -device virtio-net-pci,netdev=net \
    -serial "file:$work/serial.txt" -pidfile "$pid" -daemonize
opts=(-o BatchMode=yes -o ConnectTimeout=4 -o StrictHostKeyChecking=accept-new -o "UserKnownHostsFile=$work/known-hosts" -i "$work/fixture-key")
for attempt in $(seq 1 80); do
    if ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 true 2>/dev/null; then break; fi
    test "$attempt" -lt 80
    sleep 5
done
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 'cloud-init status --wait && sudo apt-get update -qq && sudo apt-get install -y -qq docker.io docker-compose-v2 nginx jq && sudo apt-get clean'
scp "${opts[@]}" -P 22251 -r "$kit" "$scripts" "$reference" ubuntu@127.0.0.1:/home/ubuntu/
if [[ -n $local_images ]]; then
    scp "${opts[@]}" -P 22251 -r "$local_images" ubuntu@127.0.0.1:/home/ubuntu/
    ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 sudo bash /home/ubuntu/scripts/guest-registry.sh
elif [[ -n ${GHCR_READ_TOKEN:-} ]]; then
    printf '%s' "$GHCR_READ_TOKEN" | ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 \
        sudo docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
fi
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 'mkdir -p result && sudo bash scripts/fixture.sh kit result /home/ubuntu/reference'
if [[ -n $local_images ]]; then
    ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 sudo docker stop hashcrab-fixture-registry
fi
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 'set -eu
    root=/srv/hashcrab-stage05-fixture
    before=$(sudo sha256sum "$root/active.json")
    avail=$(df -B1 --output=avail / | tail -n1)
    target=$((3800*1024*1024)); test "$avail" -gt "$target"
    sudo fallocate -l "$((avail-target))" /var/tmp/hc-five-disk-fault
    trap "sudo rm -f /var/tmp/hc-five-disk-fault" EXIT
    if sudo "$root/deploy.sh" doctor; then exit 1; fi
    test "$before" = "$(sudo sha256sum "$root/active.json")"
    printf "%s\n" "{\"lowDiskRejected\":true,\"activePreserved\":true}" > /home/ubuntu/result/low-disk.json'
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 \
    'avail=$(df -B1 --output=avail / | tail -n1); target=$((16*1024*1024*1024)); if [ "$avail" -gt "$target" ]; then sudo fallocate -l "$((avail-target+1048576))" /var/tmp/hc-five-disk-budget; fi; sudo python3 scripts/load.py /home/ubuntu/result'
boot=$(ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 cat /proc/sys/kernel/random/boot_id)
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 sudo systemctl reboot || true
for attempt in $(seq 1 80); do
    now=$(ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 cat /proc/sys/kernel/random/boot_id 2>/dev/null || true)
    if [[ -n $now && $now != "$boot" ]]; then break; fi
    test "$attempt" -lt 80
    sleep 3
done
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 \
    'sudo /srv/hashcrab-stage05-fixture/deploy.sh install >/home/ubuntu/result/after-reboot.json &&
     jq -e ".state==\"UNCHANGED\"" /home/ubuntu/result/after-reboot.json &&
     systemctl is-active hashcrab-stage05-intake.timer hashcrab-stage05-daily.timer hashcrab-stage05-monitor.timer'
ssh "${opts[@]}" -p 22251 ubuntu@127.0.0.1 'sudo chown -R ubuntu:ubuntu /home/ubuntu/result'
scp "${opts[@]}" -P 22251 -r ubuntu@127.0.0.1:/home/ubuntu/result/ "$out/ubuntu"
jq -e '.success == true' "$out/ubuntu/resource-load.json"
