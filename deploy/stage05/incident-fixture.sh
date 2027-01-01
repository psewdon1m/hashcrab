#!/usr/bin/env bash
set -euo pipefail
root=$1
initial=$2
published=$3
kit=$4
evidence=$5
: "${scratch:?}" "${zone:?}" "${port:?}"
runner=("$kit/deploy.sh" --root "$root" --fixture)
# Sourced only in the disposable 0.0.8 upgrade fixture after the original installation.
old="$root/releases/$initial/published/content/twins-manifest.json"
old_id=twins-28d
cli="$root/deploy.sh"
[[ $(jq -r .revision "$root/active.json") == fc21e3fcbf9c9060419c4bc2ff96b15e08ba2081 ]]
jq -n '{prefixes:[{ipv4Prefix:"198.51.100.0/24"}]}' > "$scratch/feed.json"
admit_window() {
    local id=$1 date=$2 manifest=$3
    retry_maintenance_lock "$cli" window-prepare --window "$id" --fixture-at "$date" --fixture-registry "$scratch/feed.json" >/dev/null
    jq --arg now "$date" '{manifestHash,mode:"local",checkedAt:$now,hosts,tls:true,intake:true,isolation:true,barrier:true}' \
        "$manifest" > "$scratch/admission.json"
    retry_maintenance_lock "$cli" admit --window "$id" --fixture-at "$date" --evidence "$scratch/admission.json" | jq -er .sha256
}
retry_maintenance_lock "$cli" indexnow-prepare >/dev/null
retry_maintenance_lock "$cli" indexnow-test --window "$old_id" | jq -e '.attempted==81 and .receiverRequests==1' >/dev/null
approval=$(admit_window "$old_id" "$published" "$old")
retry_maintenance_lock "$cli" open --window "$old_id" --approval "$approval" --fixture-at "$published" >/dev/null
request climate-a --fail "https://climate-a.$zone:$port/" >/dev/null
retry_maintenance_lock "$cli" _job intake >/dev/null
if retry_maintenance_lock "${runner[@]}" install 2> "$scratch/blocked"; then exit 1; fi
grep -Fq 'active observation blocks changes to the release' "$scratch/blocked"
rm /run/hashcrab-stage05/public
retry_maintenance_lock "$cli" close --fixture-at "$published" | jq -e '.invalidated=="twins-28d"' >/dev/null
retry_maintenance_lock "$cli" backup > "$evidence/pre-switch.json"
archive=$(jq -er .backup "$evidence/pre-switch.json")
sha256sum "$root/private/backups/$archive" "$root/.env" "$root/role-secrets/"*.env > "$scratch/before"
history() {
    python3 - "$root/private/observation.db" <<'PY'
import sqlite3,sys,json
with sqlite3.connect("file:"+sys.argv[1]+"?mode=ro",uri=True) as db:
    assert db.execute("PRAGMA integrity_check").fetchone()==("ok",)
    row=db.execute("SELECT state,manifest_hash,registry_hash,admission_sha256 FROM twins_windows WHERE id='twins-28d'").fetchone()
    count=db.execute("SELECT COUNT(*) FROM request_facts").fetchone()[0]
    assert count>0 and row[0]=="INVALID"
    queue=db.execute("SELECT mode,state,COUNT(*),SUM(attempts) FROM twins_index_queue GROUP BY mode,state").fetchall()
    print(json.dumps(dict(window=row,events=count,queue=queue)))
PY
}
history > "$evidence/old-history.json"
retry_maintenance_lock "${runner[@]}" install > "$evidence/migration.json"
sha256sum -c "$scratch/before" >/dev/null
history | cmp - "$evidence/old-history.json"
retry_maintenance_lock "$cli" verify-backup --archive "$archive" >/dev/null
retry_maintenance_lock "$cli" restore --archive "$archive" --name migration-check >/dev/null
detected=$(date -u -d "$published + 1 minute" +%Y-%m-%dT%H:%M:%SZ)
ended=$(date -u +%Y-%m-%dT%H:%M:%SZ)
retry_maintenance_lock "$cli" record-gap --window "$old_id" --start "$published" --detected "$detected" --end "$ended" --reason gate-absent >/dev/null
retry_maintenance_lock "$cli" metrics --window "$old_id" | jq -e '.coverage.decision=="INVALID" and (.gaps|length)==1' >/dev/null
retry_maintenance_lock "$cli" status | jq -e '.public.required=="closed" and .public.gate=="closed"' >/dev/null
retry_maintenance_lock "$cli" _job public | jq -e '.gate=="closed"' >/dev/null
test ! -e /run/hashcrab-stage05/public
systemctl cat hashcrab-stage05-daily.timer | grep -Fx 'Persistent=true' >/dev/null
systemctl cat hashcrab-stage05-public.timer | grep -Fx 'OnUnitActiveSec=60s' >/dev/null
next=$(date -u -d '15 minutes' +%Y-%m-%dT%H:%M:%SZ)
retry_maintenance_lock "$cli" window-reschedule --t0 "$next" > "$evidence/next.json"
edition=$(jq -er .edition "$root/active.json")
manifest="$root/releases/$(jq -er .version "$root/active.json")/editions/$edition/published/content/twins-manifest.json"
test "$(jq -er .manifestHash "$old")" != "$(jq -er .manifestHash "$manifest")"
new_approval=$(admit_window replacement "$next" "$manifest")
test "$new_approval" != "$approval"
retry_maintenance_lock "$cli" indexnow-status --window replacement | jq -e '.queue|length==0' >/dev/null
test ! -e /run/hashcrab-stage05/public
jq -n '{source:"v0.0.8",activeUpgradeDenied:true,oldWindow:"INVALID",archiveVerified:true,restore:true,historyPreserved:true,secretsPreserved:true,separateAdmission:true,gateClosed:true,indexNowLiveCalls:0}' > "$evidence/incident-proof.json"
