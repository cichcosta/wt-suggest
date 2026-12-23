package filter

import (
	"regexp"
	"strings"
)

var (
	// Commands whose successful execution does not warrant an automatic Next Command API call.
	trivialCommands = map[string]bool{
		"ls": true, "ll": true, "la": true, "l": true, "eza": true, "lz": true, "lzl": true, "lza": true,
		"cd": true, "pwd": true, "clear": true, "cls": true, "exit": true, "history": true,
		"whoami": true, "id": true, "date": true, "uptime": true, "uname": true, "htop": true, "btop": true,
		"fastfetch": true, "neofetch": true, "nvim": true, "vim": true, "vi": true, "less": true, "man": true,
		"cat": true, "bat": true, "echo": true, "true": true, "false": true, "reset": true,
		"ai-status": true, "wt-suggest": true,
	}

	// Patterns in recent terminal output that strongly signal actionable follow-up commands.
	actionableOutputRe = regexp.MustCompile(`(?i)(next steps|to get started|add .+ to (your )?path|export path=|eval "\$\(|run:|try:|hint:|did you mean|not found|command not found|permission denied|no such file|error:|fatal:|failed|cannot |missing |install |please run|git push --set-upstream|git pull|git add|git commit|systemctl |sv up |source ~|exec zsh|brew install|dnf install|xbps-install|go get |npm install|pip install|cargo install|already exists|conflict|untracked files|changes not staged|your branch is ahead|your branch is behind)`)
)

// ShouldTriggerNext returns true when running Next Command prediction is useful
// (avoids wasting API calls on trivial successful commands like `ls` or `clear`).
func ShouldTriggerNext(lastCmd string, exitCode int, screenTail string) bool {
	if exitCode != 0 && exitCode != 130 && exitCode != 148 {
		return true
	}

	fields := strings.Fields(strings.TrimSpace(lastCmd))
	if len(fields) > 0 {
		base := fields[0]
		if base == "sudo" && len(fields) > 1 {
			base = fields[1]
		}
		if trivialCommands[base] {
			return false
		}
	}

	// Only check the bottom portion of the captured screen (most recent output).
	tail := screenTail
	if len(tail) > 1800 {
		tail = tail[len(tail)-1800:]
	}
	return actionableOutputRe.MatchString(tail)
}
