#!/bin/sh
set -eu

# Run in an isolated nginx:1.28-alpine container with /repo, /release and /tls read-only.
mkdir -p /srv/hashcrab/release/nginx /etc/hashcrab /etc/nginx/snippets /etc/letsencrypt/live/hashcrab-lab /run/hashcrab/safety
cp /release/nginx/hashcrab-maps.conf /srv/hashcrab/release/nginx/
cp /repo/deploy/nginx/hashcrab-tls.conf /etc/nginx/snippets/
cp /tls/fullchain.pem /tls/privkey.pem /etc/letsencrypt/live/hashcrab-lab/
sed \
  -e 's#__PUBLIC_HOSTS__#web.hashcrab.example models.hashcrab.example climate.hashcrab.example#g' \
  -e 's#__AGENT_HOSTS__#agent-web.hashcrab.example agent-models.hashcrab.example agent-climate.hashcrab.example#g' \
  -e 's#__CONTROL_HOST__#api.hashcrab.example#g' \
  -e 's#__ALL_HOSTS__#web.hashcrab.example models.hashcrab.example climate.hashcrab.example agent-web.hashcrab.example agent-models.hashcrab.example agent-climate.hashcrab.example api.hashcrab.example#g' \
  /repo/deploy/nginx/hashcrab.conf > /etc/nginx/conf.d/hashcrab.conf
printf '%s\n' 'map $host $hashcrab_traffic_origin { default external; }' 'map $host $hashcrab_origin_reason { default fixture; }' > /etc/hashcrab/internal-origin-map.conf
rm -f /etc/nginx/conf.d/default.conf
ln -s /repo/deploy/observation/nginx-status.conf /etc/nginx/conf.d/local-status.conf
ln -s /release/hosts /srv/hashcrab/release/hosts
nginx -t
nginx
request() {
    host=$1
    path=$2
    expected=$3
    result=$(wget --no-check-certificate --header="Host: $host" -S -O /dev/null "https://127.0.0.1$path" 2>&1 || true)
    printf '%s\n' "$result" | grep -q "HTTP/1.1 $expected"
    printf '%s %s %s\n' "$host" "$path" "$expected"
}
request api.hashcrab.example /overview 502
for site in web models climate; do
    request "$site.hashcrab.example" / 200
    request "$site.hashcrab.example" /robots.txt 200
    request "agent-$site.hashcrab.example" /.well-known/c4c.json 200
done
request web.hashcrab.example /nginx_status 404
wget -q -O - http://127.0.0.1:8091/nginx_status | grep '^Active connections:'
printf '%s\n' "Static public and agent hosts served with Control Plane stopped."
