# wt-suggest

Zero-RAM, Warp-style **universal inline CLI completion** and **automatic Next Command** engine built for **WezTerm + Zsh** on Linux (Fedora, Void Linux, and any other distro).

- **Zero manual hotkeys:** suggestions appear automatically as gray ghost-text (`POSTDISPLAY`) — press **`→` (Right Arrow)** to accept the full line, or **`Alt+→`** to accept word-by-word. Your existing `Tab` menu (`fzf-tab` / Zsh `compsys`) stays completely untouched.
- **Universal Local-First CLI Engine (works 100% offline & on corporate VPN):**
  1. **Native dynamic protocols** (`< 25 ms`): queries modern CLIs directly — `usage-argv` (**`mise`** subcommands, flags, tasks, tool versions), **Cobra** (`podman`, `gh`, `kubectl`, `helm`, `docker`, ...), and **Clap v4.5+** (`COMPLETE=zsh`).
  2. **Optional `carapace-bin` JSON fallback** *(NOT a prerequisite!)*: if installed and version-compatible (`1.x`, homologated `v1.8.6`), silently enriches suggestions with 1,000+ curated CLI specs without hooking into Zsh `Tab`.
  3. **Universal `--help` auto-introspector** (`< 2 ms` cached): automatically learns subcommands and flags for **any** other CLI (including tools installed via `mise`, `brew`, `cargo`, `go`, `npm`, or internal company scripts) and caches them by binary `mtime` + size in `~/.cache/wt-suggest/specs/`.
  4. **Cloud AI fallback** (Groq / Gemini / OpenRouter): handles multi-step Next Command predictions from terminal output, error fixes, complex pipes, and free-form flags — grounded with locally discovered CLI options so the model does not hallucinate invalid flags.
- **Zero proxy PTY / zero daemon RAM:** uses WezTerm's native `user-var-changed` (`OSC 1337`) + `pane:get_lines_as_text()` + per-shell FIFO (`zle -F`), so idle RAM overhead is **0 MB** and typing never freezes.
- **Corporate-safe by design:**
  - API keys encrypted in **GNOME Keyring** (`secret-tool`) — zero plaintext `.env` files.
  - **Auto-pause cloud on VPN:** automatically detects active VPN tunnels (`tun*`, `wg*`, `gpd*`, `gp*`, GlobalProtect lock, NetworkManager VPN) and pauses cloud uploads while keeping all 3 local CLI completion layers fully active.
  - **Secret & internal-data redaction:** strips ANSI escapes, redacts Bearer/Basic tokens, API keys, URL passwords, RFC1918 private IPs, and emails; hard-blocks private keys and credential dumps.
- **Single static Go binary** (Go stdlib only — zero external Go dependencies).

---

## How It Works

### 1. Universal Inline Completion (`wt-suggest complete`)
When you type a command (`>= 3` characters) and local history (`zsh-autosuggestions` / `atuin`) has no suggestion yet:
1. After a short **60 ms** debounce, `wt-suggest` runs its **3 local offline layers** in order:
   - **Layer 1 — Native Protocols:** `mise __complete_word__`, Cobra `__complete`, Clap `COMPLETE=zsh`.
   - **Layer 2 — Optional Carapace JSON:** `carapace <cmd> export <cmd> ...` (only if installed and major version `1.x` matches; skipped silently otherwise).
   - **Layer 3 — `--help` Spec Cache:** parses `<cmd> --help` / `<cmd> <sub> --help` once and caches the result in `~/.cache/wt-suggest/specs/`.
2. If no local layer matches, after the remaining debounce (`250 ms` total) and only when VPN is inactive (or `WT_ALLOW_VPN=1`), `wt-suggest` queries **Layer 4 — Cloud LLM**, sending `cwd`, visible files, recent sanitized screen context, and any cached CLI flags as grounding hints.
3. The suffix renders as gray ghost-text — press **`→`** (full line) or **`Alt+→`** (next word) to accept, or keep typing to dismiss.

### 2. Automatic Next Command (`wt-suggest next`)
1. When a command finishes (`precmd`), Zsh emits an `OSC 1337` user variable (`wt_done`) with `pid|exit_code|seq|last_cmd` (0 ms blocking).
2. WezTerm reads the last 60 lines of the pane (`pane:get_lines_as_text(60)`) and runs `wt-suggest next` asynchronously.
3. A fast local filter skips trivial successful commands (`ls`, `clear`, `pwd`) in `< 1 ms` and triggers on failed commands or actionable output (installer `Next steps`, `export PATH`, `git` hints, missing packages).
4. The predicted next command is delivered through the shell's private FIFO (`$XDG_RUNTIME_DIR/wt-suggest/next-<pid>.fifo`, `0600`) directly to ZLE (`zle -F`) with zero signals.

See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for sequence diagrams and internals.

---

## Requirements

- **WezTerm** (Wayland or X11)
- **Zsh** (`zsh-autosuggestions` and `fzf-tab` optional and 100% compatible)
- **Go 1.24+** (to build from source)
- **Optional — Cloud AI:** **libsecret (`secret-tool`)** + **GNOME Keyring** + one free API key from **Groq**, **Google Gemini**, or **OpenRouter**
- **Optional — Carapace JSON Fallback:** **`carapace-bin` v1.x** (homologated: **`v1.8.6`**). *Not required* — `wt-suggest` works completely without it and checks major-version compatibility automatically so future breaking changes never affect your shell UX.

---

## Installation

### Quick Install
```bash
# Interactive (asks whether to also install optional homologated carapace-bin v1.8.6)
git clone https://github.com/cichcosta/wt-suggest.git && cd wt-suggest && ./install.sh

# Non-interactive without Carapace
curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --without-carapace

# Non-interactive with homologated Carapace v1.8.6 (silent JSON fallback only)
curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --with-carapace
```

Uninstall cleanly:
```bash
curl -fsSL https://raw.githubusercontent.com/cichcosta/wt-suggest/main/install.sh | bash -s -- --uninstall
```

### Optional: Set a Cloud API Key (Encrypted in GNOME Keyring)
```bash
wt-suggest key set gemini    # free (aistudio.google.com/apikey)
# or
wt-suggest key set groq      # free & fastest (console.groq.com/keys)
# or
wt-suggest key set openrouter
```

---

## Daily Usage & Commands

| Action | Key / Command |
| :--- | :--- |
| Accept full ghost-text suggestion | **`→` (Right Arrow)** or **`End`** |
| Accept next word of ghost-text | **`Alt + →`** |
| Fuzzy completion menu (`fzf-tab`) | **`Tab`** *(unchanged)* |
| Dismiss ghost-text | Just keep typing |
| Show local engines, Carapace compatibility, LLM & VPN status | `wt-suggest status` |
| List locally cached CLI specs | `wt-suggest specs list` |
| Inspect detected protocol & parsed flags for any CLI | `wt-suggest specs inspect <cmd>` |
| Clear local CLI spec cache | `wt-suggest specs clear` |
| Debug which completion layer answered a buffer | `wt-suggest complete --explain --buffer "mise use --g"` |
| Generate Zsh completion for `wt-suggest` itself | `wt-suggest completion zsh` |
| Manage encrypted API keys | `wt-suggest key {set\|rm\|list} [groq\|gemini\|openrouter]` |
| Test VPN detection & secret redaction offline | `wt-suggest check "<sample>"` |
| Temporarily allow cloud AI on VPN (current shell only) | `wt-vpn-allow on` / `wt-vpn-allow off` |
| Pause/resume suggestions in current shell | `wt-toggle` |

---

## Configuration (Environment Variables)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `WT_SUGGEST_DEBOUNCE_MS` | `250` | Total debounce delay (ms) before cloud LLM fires (local engine runs at `<= 60 ms`) |
| `WT_DISABLE_LOCAL` | `0` | Set to `1` to disable local CLI completion layers and use cloud LLM only |
| `WT_DISABLE_CARAPACE` | `0` | Set to `1` to skip the optional Carapace JSON backend even if installed |
| `WT_CARAPACE_ALLOW_UNVERIFIED` | `0` | Set to `1` to allow an untested Carapace major version (outside `1.x`) |
| `WT_ALLOW_VPN` | `0` | Set to `1` (or run `wt-vpn-allow on`) to allow cloud requests while VPN is active |
| `WT_GROQ_MODEL` | `llama-3.3-70b-versatile` | Model used for `next` on Groq |
| `WT_GROQ_FAST_MODEL` | `llama-3.1-8b-instant` | Fast model used for `complete` on Groq |
| `WT_GEMINI_MODEL` | `gemini-3.5-flash-lite` | Model used on Google Gemini |
| `WT_OPENROUTER_MODEL` | `qwen/qwen-2.5-coder-32b-instruct:free` | Model used on OpenRouter |

---

## Development & Tests

```bash
make test     # runs unit tests with -race (localcomp, security, filter, llm)
make build    # builds stripped binary ./wt-suggest
```

## License

MIT — see [LICENSE](LICENSE).
