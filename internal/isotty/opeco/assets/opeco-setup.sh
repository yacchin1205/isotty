set -euo pipefail

minimum_version="__OPECO_MINIMUM_VERSION__"
qr_port="__OPECO_QR_PORT__"
install_claude="__INSTALL_CLAUDE__"
install_codex="__INSTALL_CODEX__"
persist="__PERSIST__"
repository="https://github.com/yacchin1205/opeco-link"
marker=/usr/local/share/isotty/opeco-version
open_client="__OPEN_CLIENT__"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

latest="$(curl -fsSIo /dev/null -w '%{redirect_url}' "$repository/releases/latest")"
version="${latest##*/tag/v}"
if [ -z "$version" ] || [ "$version" = "$latest" ]; then
  echo "could not resolve the latest opeco release from $repository/releases/latest (got '$latest')" >&2
  exit 1
fi
if [ "$(printf '%s\n%s\n' "$minimum_version" "$version" | sort -V | head -n1)" != "$minimum_version" ]; then
  echo "latest opeco release is $version but isotty needs at least $minimum_version" >&2
  exit 1
fi
releases="$repository/releases/download/v${version}"
raw="https://raw.githubusercontent.com/yacchin1205/opeco-link/v${version}"

if [ ! -f "$marker" ] || [ "$(cat "$marker")" != "$version" ]; then
  arch="$(dpkg --print-architecture)"
  archive="opeco_${version}_linux_${arch}.tar.gz"
  curl -fsSL -o "$tmp/$archive" "$releases/$archive"
  curl -fsSL -o "$tmp/checksums.txt" "$releases/checksums.txt"
  (cd "$tmp" && sha256sum --ignore-missing -c checksums.txt)
  tar -xzf "$tmp/$archive" -C "$tmp" opeco
  sudo install -m 0755 "$tmp/opeco" /usr/local/bin/opeco
  sudo mkdir -p "$(dirname "$marker")"
  echo "$version" | sudo tee "$marker" >/dev/null
fi

merge="__MERGE_SCRIPT__"
env="{\"BROWSER\": \"$open_client\"}"

mkdir -p "$tmp/skill/references"
curl -fsSL -o "$tmp/skill/SKILL.md" "$raw/skills/opeco-link/SKILL.md"
curl -fsSL -o "$tmp/skill/references/security.md" "$raw/skills/opeco-link/references/security.md"
install_skill() {
  mkdir -p "$1/opeco-link"
  cp -R "$tmp/skill/." "$1/opeco-link/"
}

if [ "$install_claude" = 1 ]; then
  install_skill "$HOME/.claude/skills"
  curl -fsSL -o "$tmp/claude-hooks.json" "$raw/examples/agent-hooks/claude.json"
  /usr/bin/python3 "$merge" mcp-json "$HOME/.claude.json" opeco-link "$env" /usr/local/bin/opeco --qr-port "$qr_port" mcp
  /usr/bin/python3 "$merge" hooks "$HOME/.claude/settings.json" "$tmp/claude-hooks.json" opeco-link
  printf %s "__CLAUDE_PAIRING_HOOKS__" | base64 -d > "$tmp/claude-pairing-hooks.json"
  /usr/bin/python3 "$merge" hooks "$HOME/.claude/settings.json" "$tmp/claude-pairing-hooks.json" opeco-link
fi

if [ "$install_codex" = 1 ]; then
  install_skill "$HOME/.codex/skills"
  curl -fsSL -o "$tmp/codex-hooks.json" "$raw/examples/agent-hooks/codex.json"
  /usr/bin/python3 "$merge" mcp-toml "$HOME/.codex/config.toml" opeco-link "$env" /usr/local/bin/opeco --qr-port "$qr_port" mcp
  /usr/bin/python3 "$merge" hooks "$HOME/.codex/hooks.json" "$tmp/codex-hooks.json" opeco-link
  printf %s "__CODEX_PAIRING_HOOKS__" | base64 -d > "$tmp/codex-pairing-hooks.json"
  /usr/bin/python3 "$merge" hooks "$HOME/.codex/hooks.json" "$tmp/codex-pairing-hooks.json" opeco-link
fi

# One session for the VM, kept on its disk, when the host asked for it: the
# agents started after a power-off, or by a wake, use the session the human
# already paired instead of asking for another pairing.
session_dir="__SESSION_DIR__"
session_client="__SESSION_CLIENT__"
boot_unit=/etc/systemd/system/isotty-opeco-boot.service
if [ "$persist" = 1 ]; then
  sudo install -d -m 700 -o "$(id -un)" -g "$(id -gn)" "$session_dir"
  install -d -m 700 "$HOME/.opeco"
  printf '{"session_dir": "%s"}\n' "$session_dir" > "$HOME/.opeco/config.json"
  chmod 600 "$HOME/.opeco/config.json"
  printf %s "__SESSION_SCRIPT__" | base64 -d | sudo tee "$session_client" >/dev/null
  sudo chmod 755 "$session_client"
  printf '%s\n' "# Written by isotty up." "[Unit]" "Description=Tell the paired device that the VM started (isotty)" \
    "Wants=network-online.target" "After=network-online.target" "" "[Service]" "Type=oneshot" "User=$(id -un)" \
    "ExecStart=$session_client status VM started" "" "[Install]" "WantedBy=multi-user.target" | sudo tee "$boot_unit" >/dev/null
  sudo systemctl daemon-reload
  sudo systemctl enable isotty-opeco-boot.service
else
  __UNPERSIST__
fi
