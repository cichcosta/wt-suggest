#!/usr/bin/env bash
# One-line installer/uninstaller for wt-suggest (WezTerm + Zsh)
#
# Install:
#   curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash
# Install with optional homologated Carapace JSON backend (silent fallback, no Zsh Tab hook):
#   curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --with-carapace
# Install without Carapace (non-interactive):
#   curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --without-carapace
# Uninstall:
#   curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --uninstall
set -euo pipefail

REPO_URL="https://github.com/cichcosta/wt-suggest.git"
CARAPACE_VERSION="1.8.6"
PREFIX="${PREFIX:-$HOME/.local/bin}"
WEZ_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/wezterm"
ZSH_CONF_D="$HOME/.zsh/conf.d"
ZSH_INSTALL_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/wt-suggest"
ZSH_COMP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/zsh/completions"

UNINSTALL=0
CARAPACE_MODE="ask" # ask | yes | no

for arg in "$@"; do
    case "$arg" in
        --uninstall)        UNINSTALL=1 ;;
        --with-carapace)    CARAPACE_MODE="yes" ;;
        --without-carapace) CARAPACE_MODE="no" ;;
        -h|--help)
            echo "Usage: install.sh [--with-carapace | --without-carapace | --uninstall]"
            exit 0
            ;;
        *)
            echo "[wt-suggest] Unknown option: $arg" >&2
            exit 1
            ;;
    esac
done

if [ "$UNINSTALL" -eq 1 ]; then
    rm -f "$PREFIX/wt-suggest" "$WEZ_DIR/wt-suggest.lua" "$ZSH_CONF_D/55-wt-suggest.zsh" "$ZSH_COMP_DIR/_wt-suggest"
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

# 3. Install Zsh completion for wt-suggest itself when local completion dir exists
if [ -d "$ZSH_COMP_DIR" ]; then
    "$PREFIX/wt-suggest" completion zsh > "$ZSH_COMP_DIR/_wt-suggest" 2>/dev/null || true
fi

# 4. Optional homologated Carapace backend (silent JSON fallback only — never hooks Zsh Tab)
install_carapace_homologated() {
    if command -v carapace >/dev/null 2>&1; then
        echo "[wt-suggest] Carapace already detected: $(carapace --version 2>/dev/null || echo unknown)"
        return 0
    fi

    local os arch url work
    os="$(uname -s | tr '[:upper:]' '[:lower:]')"
    arch="$(uname -m)"
    case "$arch" in
        x86_64|amd64)  arch="amd64" ;;
        aarch64|arm64) arch="arm64" ;;
        *)
            echo "[wt-suggest] Skipping optional Carapace: unsupported architecture '$arch'." >&2
            return 0
            ;;
    esac

    if [ "$os" != "linux" ]; then
        echo "[wt-suggest] Skipping automatic Carapace download on '$os'; install v${CARAPACE_VERSION} manually if desired." >&2
        return 0
    fi

    url="https://github.com/carapace-sh/carapace-bin/releases/download/v${CARAPACE_VERSION}/carapace-bin_${CARAPACE_VERSION}_linux_${arch}.tar.gz"
    work="$(mktemp -d /tmp/wt-carapace.XXXXXX)"
    echo "[wt-suggest] Installing optional homologated carapace-bin v${CARAPACE_VERSION} into $PREFIX/carapace..."
    if curl -fsSL "$url" | tar -xz -C "$work" && [ -f "$work/carapace" ]; then
        install -m 755 "$work/carapace" "$PREFIX/carapace"
        echo "[wt-suggest] Installed $("${PREFIX}/carapace" --version 2>/dev/null || echo "carapace v${CARAPACE_VERSION}") (silent JSON mode; Zsh Tab UX unchanged)."
    else
        echo "[wt-suggest] Optional Carapace download failed; wt-suggest still works using native protocols, --help cache, and LLM." >&2
    fi
    rm -rf "$work"
}

if [ "$CARAPACE_MODE" = "ask" ]; then
    if command -v carapace >/dev/null 2>&1; then
        echo "[wt-suggest] Optional Carapace backend already available: $(carapace --version 2>/dev/null || true)"
    elif [ -t 0 ]; then
        echo ""
        echo "[wt-suggest] Optional enhancement: carapace-bin v${CARAPACE_VERSION} (1,000+ offline CLI specs)."
        echo "  - NOT required: wt-suggest already supports native protocols (mise/Cobra/Clap), --help auto-cache, and LLM."
        echo "  - Used strictly as a silent JSON fallback; it will NOT alter your Zsh Tab menu or keybindings."
        read -r -p "Install homologated carapace-bin v${CARAPACE_VERSION} now? [y/N] " reply
        case "${reply:-n}" in
            [yY]|[yY][eE][sS]) install_carapace_homologated ;;
            *) echo "[wt-suggest] Skipped optional Carapace. You can install it later with: install.sh --with-carapace" ;;
        esac
    else
        echo "[wt-suggest] Non-interactive install: skipping optional Carapace (pass --with-carapace to install v${CARAPACE_VERSION})."
    fi
elif [ "$CARAPACE_MODE" = "yes" ]; then
    install_carapace_homologated
fi

echo ""
echo "[wt-suggest] Installed successfully!"
echo "  1. Check local engines & status:  wt-suggest status"
echo "  2. Set a free API key (optional): wt-suggest key set gemini   (or: wt-suggest key set groq)"
echo "  3. Open a new WezTerm tab and test: mise u   or   git sttaus"
