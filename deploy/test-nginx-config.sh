#!/bin/sh
set -eu

workspace=${1:-/workspace}
mkdir -p /srv/hashcrab/release/nginx /etc/hashcrab /etc/nginx/snippets /etc/letsencrypt/live/hashcrab-lab /run/hashcrab/safety /var/log/nginx
cp "${workspace}/dist/nginx/hashcrab-maps.conf" /srv/hashcrab/release/nginx/
cp "${workspace}/deploy/nginx/hashcrab-tls.conf" /etc/nginx/snippets/
sed \
  -e 's#__PUBLIC_HOSTS__#web.hashcrab.example models.hashcrab.example climate.hashcrab.example#g' \
  -e 's#__AGENT_HOSTS__#agent-web.hashcrab.example agent-models.hashcrab.example agent-climate.hashcrab.example#g' \
  -e 's#__CONTROL_HOST__#api.hashcrab.example#g' \
  -e 's#__ALL_HOSTS__#web.hashcrab.example models.hashcrab.example climate.hashcrab.example agent-web.hashcrab.example agent-models.hashcrab.example agent-climate.hashcrab.example api.hashcrab.example#g' \
  "${workspace}/deploy/nginx/hashcrab.conf" > /etc/nginx/conf.d/hashcrab.conf
cat > /etc/hashcrab/internal-origin-map.conf <<'EOF'
map $http_x_hashcrab_internal_token $hashcrab_traffic_origin { default external; token internal; }
map $hashcrab_traffic_origin $hashcrab_origin_reason { default public_edge; internal authenticated_monitor; }
EOF
openssl req -x509 -newkey rsa:2048 -nodes -subj /CN=hashcrab -keyout /etc/letsencrypt/live/hashcrab-lab/privkey.pem -out /etc/letsencrypt/live/hashcrab-lab/fullchain.pem -days 1 >/dev/null 2>&1
nginx -t
