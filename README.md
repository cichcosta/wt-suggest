# wt-suggest

Zero-RAM, Warp-style **automatic Next Command** and **inline parameter ghost-text** engine built specifically for **WezTerm + Zsh** on Linux (Fedora, Void Linux, etc.).

- **Zero manual hotkeys:** suggestions appear automatically as gray ghost-text (`POSTDISPLAY`) — press **`→` (Right Arrow)** to accept the full line, or **`Alt+→`** to accept word-by-word.
- **Zero proxy PTY / zero daemon RAM:** uses WezTerm's native `user-var-changed` (`OSC 1337`) + `pane:get_lines_as_text()` + `wezterm.background_child_process()`, so idle RAM overhead is **0 MB** and typing never freezes.
- **Corporate-safe by design:**
  - API keys encrypted in **GNOME Keyring** (`secret-tool`) — zero plaintext `.env` files.
  - **Auto-pause on VPN:** automatically detects active VPNs (`tun*`, `wg*`, `gpd*`, `gp*`, GlobalProtect lock, NetworkManager VPN) and pauses cloud requests.
  - **Secret & internal-data redaction:** strips ANSI escapes, redacts Bearer/Basic tokens, API keys, URL passwords, RFC1918 private IPs, and emails; hard-blocks private keys and secret dumps.
- **Single static Go binary** (zero external dependencies) — builds identically on Fedora, Void Linux (glibc/runit), and any Linux workstation.

---

## How It Works

1. **Automatic Next Command (reads real terminal output):**
   - When a command finishes (`precmd`), Zsh emits an `OSC 1337` user variable (`wt_done`) with `pid|exit_code|last_cmd` (0 ms blocking).
   - WezTerm catches `user-var-changed`, reads the last 60 lines of the pane (`pane:get_lines_as_text(60)`), and spawns `wt-suggest next` asynchronously (`wezterm.background_child_process`).
   - A fast local filter skips trivial successful commands (`ls`, `clear`, `pwd`, etc.) in <1 ms and triggers on failed commands or actionable output (installer `Next steps`, `export PATH`, `git` hints, missing dependencies, errors).
   - When the prediction returns (~200–350 ms on Groq / Gemini), `wt-suggest` writes it to `$XDG_RUNTIME_DIR/wt-suggest/next-<pid>.txt` (`0600`) and signals Zsh with `SIGUSR2`.
   - If your prompt is still empty, Zsh renders the predicted next command in gray ghost-text — press **`→`** + **`Enter`** to run it. Multi-step instructions advance automatically one command at a time.

2. **Automatic Inline Parameter/Flag Suggestions (350 ms debounce):**
   - Local history (`atuin` / `zsh-autosuggestions`) always runs first in <2 ms.
   - If you type a new command (`>= 3` chars) with no local match and pause for `350 ms`, Zsh runs `wt-suggest complete` asynchronously via `zle -F` (sending `cwd`, visible directory entries, and recent sanitized screen context).
   - The suffix is rendered inline as gray ghost-text — press **`→`** (line) or **`Alt+→`** (word) to accept, or keep typing to dismiss.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for sequence diagrams and internals.

---

## Requirements

- **WezTerm** (Wayland or X11)
- **Zsh** (`zsh-autosuggestions` optional and fully compatible)
- **Go 1.24+** (to build from source)
- **libsecret (`secret-tool`)** + **GNOME Keyring** (for encrypted API key storage)
- One free API key from **Groq** *(recommended — fastest, ~120–250 ms)*, **Google Gemini**, or **OpenRouter**

---

## Installation

### Quick Install (1 command)
```bash
curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash
```

Uninstall cleanly:
```bash
curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --uninstall
```

### Manual Installation
1. Build and install binary:
```bash
git clone git@github.com:cichcosta/wt-suggest.git
cd wt-suggest
make install   # installs ~/.local/bin/wt-suggest
```
2. Copy `integrations/wezterm/wt-suggest.lua` to `~/.config/wezterm/wt-suggest.lua` and add `require('wt-suggest').setup()` to `wezterm.lua`.
3. Source `integrations/zsh/wt-suggest.zsh` after `zsh-autosuggestions` and `atuin`.

### Set an API key (encrypted in GNOME Keyring)
```bash
wt-suggest key set groq      # free & fastest (console.groq.com/keys)
# or
wt-suggest key set gemini    # free (aistudio.google.com/apikey)
# or
wt-suggest key set openrouter
```

---

## Daily Usage & Commands

| Action | Key / Command |
| :--- | :--- |
| Accept full ghost-text suggestion | **`→` (Right Arrow)** or **`End`** |
| Accept next word of ghost-text | **`Alt + →`** |
| Dismiss ghost-text | Just keep typing |
| Check active models, Keyring & VPN guardrail | `wt-suggest status` |
| Manage encrypted API keys | `wt-suggest key {set\|rm\|list} [groq\|gemini\|openrouter]` |
| Test VPN detection & secret redaction offline | `wt-suggest check "<sample>"` |
| Temporarily allow cloud AI on VPN (current shell only) | `wt-vpn-allow on` / `wt-vpn-allow off` |
| Pause/resume suggestions in current shell | `wt-toggle` |

---

## Configuration (Environment Variables)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `WT_GROQ_MODEL` | `llama-3.3-70b-versatile` | Model used for `next` on Groq |
| `WT_GROQ_FAST_MODEL` | `llama-3.1-8b-instant` | Ultra-fast model used for `complete` on Groq |
| `WT_GEMINI_MODEL` | `gemini-3.5-flash-lite` | Model used on Google Gemini |
| `WT_OPENROUTER_MODEL` | `qwen/qwen-2.5-coder-32b-instruct:free` | Model used on OpenRouter |
| `WT_SUGGEST_DEBOUNCE` | `0.35` | Debounce delay (seconds) before inline parameter AI fires |
| `WT_ALLOW_VPN` | `0` | Set to `1` (or run `wt-vpn-allow on`) to override VPN auto-pause |

---

## Development & Tests

```bash
make test     # runs unit tests with -race (security, filter, llm httptest mocks)
make build    # builds stripped binary ./wt-suggest
```

## License

MIT — see [LICENSE](LICENSE).
