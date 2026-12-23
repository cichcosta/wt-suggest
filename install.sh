#!/usr/bin/env bash
# One-line installer/uninstaller for wt-suggest (WezTerm + Zsh)
# Install:   curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash
# Uninstall: curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --uninstall
set -euo pipefail

REPO_URL="https://github.com/cichcosta/wt-suggest.git"
PREFIX="${PREFIX:-$HOME/.local/bin}"
WEZ_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/wezterm"
ZSH_CONF_D="$HOME/.zsh/conf.d"
ZSH_INSTALL_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/wt-suggest"

if [ "${1:-}" = "--uninstall" ]; then
    rm -f "$PREFIX/wt-suggest" "$WEZ_DIR/wt-suggest.lua" "$ZSH_CONF_D/55-wt-suggest.zsh"
    rm -rf "$ZSH_INSTALL_DIR"
    if [ -f "$HOME/.zshrc" ]; then
        sed -i '/# wt-suggest start/,/# wt-suggest end/d' "$HOME/.zshrc"
    fi
    if [ -f "$WEZ_DIR/wezterm.lua" ]; then
        sed -i '/-- wt-suggest start/,/-- wt-suggest end/d' "$WEZ_DIR/wezterm.lua"
    fi
    echo "[wt-suggest] Uninstalled cleanly."
    exit 0
fi

command -v go >/dev/null 2>&1 || { echo "[wt-suggest] Go 1.24+ is required to build from source." >&2; exit 1; }
command -v git >/dev/null 2>&1 || { echo "[wt-suggest] git is required." >&2; exit 1; }

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" 2>/dev/null && pwd || true)"
TMP_DIR=""
cleanup() { [ -n "$TMP_DIR" ] && rm -rf "$TMP_DIR"; }
trap cleanup EXIT

if [ -f "$SCRIPT_DIR/go.mod" ] && [ -f "$SCRIPT_DIR/cmd/wt-suggest/main.go" ]; then
    SRC_DIR="$SCRIPT_DIR"
else
    TMP_DIR="$(mktemp -d /tmp/wt-suggest-install.XXXXXX)"
    echo "[wt-suggest] Cloning $REPO_URL..."
    git clone --depth 1 "$REPO_URL" "$TMP_DIR/repo"
    SRC_DIR="$TMP_DIR/repo"
fi

mkdir -p "$PREFIX" "$WEZ_DIR" "$ZSH_INSTALL_DIR"
echo "[wt-suggest] Building static Go binary..."
(cd "$SRC_DIR" && go build -ldflags="-s -w" -o "$PREFIX/wt-suggest" ./cmd/wt-suggest)
chmod 755 "$PREFIX/wt-suggest"

# 1. WezTerm integration
install -m 644 "$SRC_DIR/integrations/wezterm/wt-suggest.lua" "$WEZ_DIR/wt-suggest.lua"
if [ -f "$WEZ_DIR/wezterm.lua" ] && ! grep -q "require.*wt-suggest" "$WEZ_DIR/wezterm.lua"; then
    python3 -c '
import pathlib, sys
p = pathlib.Path(sys.argv[1])
txt = p.read_text()
snippet = """-- wt-suggest start
package.loaded[\x27wt-suggest\x27] = nil
local ok_wts, wt_suggest = pcall(require, \x27wt-suggest\x27)
if ok_wts and type(wt_suggest) == \x27table\x27 and type(wt_suggest.setup) == \x27function\x27 then
    wt_suggest.setup()
end
-- wt-suggest end

return config"""
if "return config" in txt:
    txt = txt.replace("return config", snippet, 1)
    p.write_text(txt)
' "$WEZ_DIR/wezterm.lua"
fi

# 2. Zsh integration (supports ~/.zsh/conf.d modular setups or standard ~/.zshrc)
if [ -d "$ZSH_CONF_D" ]; then
    install -m 644 "$SRC_DIR/integrations/zsh/wt-suggest.zsh" "$ZSH_CONF_D/55-wt-suggest.zsh"
else
    install -m 644 "$SRC_DIR/integrations/zsh/wt-suggest.zsh" "$ZSH_INSTALL_DIR/wt-suggest.zsh"
    touch "$HOME/.zshrc"
    if ! grep -q "wt-suggest.zsh" "$HOME/.zshrc"; then
        cat << EOF >> "$HOME/.zshrc"

# wt-suggest start
source "$ZSH_INSTALL_DIR/wt-suggest.zsh"
# wt-suggest end
EOF
    fi
fi

echo ""
echo "[wt-suggest] Installed successfully!"
echo "  1. Set a free API key:  wt-suggest key set gemini   (or: wt-suggest key set groq)"
echo "  2. Open a new WezTerm tab and test: git sttaus"
