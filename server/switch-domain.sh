#!/usr/bin/env bash
set -euo pipefail

if [ $# -lt 1 ]; then
  echo "Usage: $0 <new-domain>  (e.g. relay.example.com)"
  exit 1
fi

NEW_DOMAIN="$1"
NEW_URL="https://${NEW_DOMAIN}"
OLD_DOMAIN="$(cat /opt/relay/CURRENT_DOMAIN 2>/dev/null || echo 'relay.example.com')"
OLD_URL="https://${OLD_DOMAIN}"

echo "=== Switching Relay Hub from ${OLD_URL} to ${NEW_URL} ==="
cat > /opt/relay/Caddyfile <<EOF
${NEW_DOMAIN} {
    encode gzip
    reverse_proxy relay-hub:8000
}
EOF

# Update skill & installer templates
for f in /opt/relay/downloads/SKILL.md /opt/relay/downloads/install.sh /opt/relay/downloads/install.ps1 /opt/relay/downloads/AGENTS.md; do
  if [ -f "$f" ]; then
    sed -i "s|${OLD_URL}|${NEW_URL}|g" "$f"
  fi
done

# Rebuild client binaries with new default server URL
/opt/relay/build-clients.sh /opt/relay/client-src /opt/relay/downloads "$NEW_URL"
echo "${NEW_DOMAIN}" > /opt/relay/CURRENT_DOMAIN

# Restart Caddy to provision TLS cert for new domain
cd /opt/relay && docker compose restart caddy
echo "=== Done! Test with: curl -fsSL ${NEW_URL}/health ==="
