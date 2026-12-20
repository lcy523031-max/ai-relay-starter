#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

echo "=== 1. Add 2G Swap if missing ==="
if ! swapon --show | grep -q '/swapfile'; then
  fallocate -l 2G /swapfile || dd if=/dev/zero of=/swapfile bs=1M count=2048
  chmod 600 /swapfile
  mkswap /swapfile
  swapon /swapfile
  grep -q '/swapfile' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
fi
free -h

echo "=== 2. Update & install base packages ==="
apt-get update -y
apt-get install -y ca-certificates curl gnupg ufw fail2ban unattended-upgrades jq git

echo "=== 3. Create relay admin user with sudo ==="
if ! id -u relay >/dev/null 2>&1; then
  useradd -m -s /bin/bash -G sudo relay
fi
echo "relay ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/90-relay
chmod 440 /etc/sudoers.d/90-relay
mkdir -p /home/relay/.ssh
cp /root/.ssh/authorized_keys /home/relay/.ssh/authorized_keys
chown -R relay:relay /home/relay/.ssh
chmod 700 /home/relay/.ssh
chmod 600 /home/relay/.ssh/authorized_keys

echo "=== 4. Harden SSH & fix slow login ==="
cat > /etc/ssh/sshd_config.d/00-aisync.conf <<'SSHEOF'
PubkeyAuthentication yes
PasswordAuthentication no
KbdInteractiveAuthentication no
ChallengeResponseAuthentication no
PermitRootLogin prohibit-password
UseDNS no
GSSAPIAuthentication no
SSHEOF
sshd -t
systemctl restart ssh

echo "=== 5. Configure UFW ==="
ufw --force reset
ufw default deny incoming
ufw default allow outgoing
ufw allow 22/tcp
ufw allow 80/tcp
ufw allow 443/tcp
ufw --force enable
ufw status

echo "=== 6. Enable fail2ban ==="
systemctl enable --now fail2ban

echo "=== 7. Install Docker ==="
if ! command -v docker >/dev/null 2>&1; then
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc
  chmod a+r /etc/apt/keyrings/docker.asc
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.asc] https://download.docker.com/linux/ubuntu $(. /etc/os-release && echo "$VERSION_CODENAME") stable" > /etc/apt/sources.list.d/docker.list
  apt-get update -y
  apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
fi
usermod -aG docker relay
systemctl enable --now docker
docker --version
docker compose version

echo "=== 8. Prepare /opt/relay directory ==="
mkdir -p /opt/relay/data /opt/relay/caddy
chown -R relay:relay /opt/relay

echo "=== SETUP COMPLETE ==="
