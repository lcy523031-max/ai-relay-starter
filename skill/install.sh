#!/usr/bin/env bash
set -euo pipefail

SERVER_URL="${RELAY_SERVER:-https://relay.example.com}"
echo "=== AI Relay Installer ($SERVER_URL) ==="

# 1. Detect OS / Arch
OS_RAW="$(uname -s)"
ARCH_RAW="$(uname -m)"
IS_TERMUX=0
if [ -n "${TERMUX_VERSION:-}" ]; then
  IS_TERMUX=1
fi

case "$OS_RAW" in
  Linux)  OS="linux" ;;
  Darwin) OS="darwin" ;;
  *) echo "Unsupported OS: $OS_RAW"; exit 1 ;;
esac

case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported arch: $ARCH_RAW"; exit 1 ;;
esac

# 2. Ensure git & ssh exist
if ! command -v git >/dev/null 2>&1; then
  echo "Installing git..."
  if [ "$IS_TERMUX" -eq 1 ]; then
    pkg update -y && pkg install -y git openssh curl
  elif [ "$OS" = "darwin" ] && command -v brew >/dev/null 2>&1; then
    brew install git
  elif command -v apt-get >/dev/null 2>&1; then
    sudo apt-get update -y && sudo apt-get install -y git openssh-client curl
  else
    echo "Please install git manually."
  fi
fi

# 3. Download relay binary
if [ "$IS_TERMUX" -eq 1 ]; then
  BIN_DIR="${PREFIX}/bin"
else
  BIN_DIR="${HOME}/.local/bin"
fi
mkdir -p "$BIN_DIR"
BIN_NAME="relay-${OS}-${ARCH}"
echo "Downloading ${SERVER_URL}/dl/${BIN_NAME} -> ${BIN_DIR}/relay"
curl -fsSL "${SERVER_URL}/dl/${BIN_NAME}" -o "${BIN_DIR}/relay"
chmod 755 "${BIN_DIR}/relay"

# Ensure ~/.local/bin is in shell profile (non-Termux)
if [ "$IS_TERMUX" -eq 0 ]; then
  case ":${PATH}:" in
    *":${BIN_DIR}:"*) ;;
    *)
      for rc in "$HOME/.bashrc" "$HOME/.zshrc"; do
        if [ -f "$rc" ] && ! grep -q '.local/bin' "$rc"; then
          echo 'export PATH="$HOME/.local/bin:$PATH"' >> "$rc"
        fi
      done
      export PATH="$BIN_DIR:$PATH"
      ;;
  esac
fi

# 4. Install universal SKILL.md for Antigravity, Claude Code, Codex, .agents
TMP_SKILL="$(mktemp)"
curl -fsSL "${SERVER_URL}/dl/SKILL.md" -o "$TMP_SKILL"
for dir in \
  "$HOME/.gemini/config/skills/ai-relay" \
  "$HOME/.claude/skills/ai-relay" \
  "$HOME/.codex/skills/ai-relay" \
  "$HOME/.agents/skills/ai-relay"
do
  mkdir -p "$dir"
  cp "$TMP_SKILL" "$dir/SKILL.md"
done
rm -f "$TMP_SKILL"
echo "Installed ai-relay SKILL.md for Antigravity, Claude Code, Codex, and .agents."

echo ""
echo "Installation complete!"
echo "Next step: run 'relay join --server ${SERVER_URL}' (enter master passphrase once)."
