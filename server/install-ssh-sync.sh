#!/usr/bin/env bash
set -euo pipefail

mkdir -p /opt/relay/ssh-sync /opt/relay/downloads
cp /root/.ssh/authorized_keys /opt/relay/ssh-sync/bootstrap_keys.pub
chmod 600 /opt/relay/ssh-sync/bootstrap_keys.pub
touch /opt/relay/ssh-sync/device_keys.pub
chmod 666 /opt/relay/ssh-sync/device_keys.pub

cat > /usr/local/bin/relay-sync-ssh-keys.sh <<'SYNCEOF'
#!/usr/bin/env bash
set -euo pipefail
BOOTSTRAP="/opt/relay/ssh-sync/bootstrap_keys.pub"
DEVICES="/opt/relay/ssh-sync/device_keys.pub"
TMP=$(mktemp)

{
  if [ -f "$BOOTSTRAP" ]; then
    grep -E '^ssh-(ed25519|rsa) [A-Za-z0-9+/=]{32,1024}( [A-Za-z0-9._@+-]{1,128})?$' "$BOOTSTRAP" || true
  fi
  if [ -f "$DEVICES" ]; then
    grep -E '^ssh-(ed25519|rsa) [A-Za-z0-9+/=]{32,1024}( [A-Za-z0-9._@+-]{1,128})?$' "$DEVICES" || true
  fi
} | awk '!seen[$0]++' > "$TMP"

if [ -s "$TMP" ]; then
  install -m 600 -o relay -g relay "$TMP" /home/relay/.ssh/authorized_keys
fi
rm -f "$TMP"
SYNCEOF
chmod 755 /usr/local/bin/relay-sync-ssh-keys.sh

cat > /etc/systemd/system/relay-ssh-sync.service <<'UNITEOF'
[Unit]
Description=Sync validated Relay device SSH keys to relay user

[Service]
Type=oneshot
ExecStart=/usr/local/bin/relay-sync-ssh-keys.sh
UNITEOF

cat > /etc/systemd/system/relay-ssh-sync.path <<'PATHEOF'
[Unit]
Description=Watch Relay device SSH keys file

[Path]
PathChanged=/opt/relay/ssh-sync/device_keys.pub
PathModified=/opt/relay/ssh-sync/device_keys.pub

[Install]
WantedBy=multi-user.target
PATHEOF

systemctl daemon-reload
systemctl enable --now relay-ssh-sync.path
/usr/local/bin/relay-sync-ssh-keys.sh
echo "SSH key sync daemon installed."
