package localcomp

import (
	"strings"
	"unicode"
)

// ParsedLine represents the active command segment at the end of a Zsh buffer.
type ParsedLine struct {
	// Command is the executable name for the active segment (e.g. "mise", "git").
	Command string
	// Args are completed tokens after Command, excluding the token currently being typed.
	Args []string
	// Current is the partial word at the cursor (empty when buffer ends with whitespace).
	Current string
	// TrailingSpace is true when the buffer ends with whitespace.
	TrailingSpace bool
	// PrefixBeforeCurrent is the verbatim substring of the original buffer before Current.
	// Concatenating PrefixBeforeCurrent + candidate guarantees the result starts with the buffer.
	PrefixBeforeCurrent string
	// Segment is the trimmed active command segment (useful for --line protocols like mise).
	Segment string
}

// ParseBuffer extracts the active simple command at the end of a shell buffer.
// Returns ok=false if the buffer cannot be safely completed (empty, unclosed quote,
// shell keyword, or redirection target).
func ParseBuffer(buffer string) (ParsedLine, bool) {
	if strings.TrimSpace(buffer) == "" {
		return ParsedLine{}, false
	}

	// Find the start of the last simple command segment after &&, ||, ;, or |.
	segStart := findLastSegmentStart(buffer)
	if segStart < 0 {
		// Unclosed quote in buffer; do not attempt local token completion.
		return ParsedLine{}, false
	}

	segment := buffer[segStart:]
	tokens, spans, closed := tokenizeWithSpans(segment)
	if !closed || len(tokens) == 0 {
		return ParsedLine{}, false
	}

	// Skip leading environment variable assignments (e.g. FOO=1 BAR=2 cmd ...)
	// and common non-destructive transparent wrappers like "command" or "env".
	idx := 0
	for idx < len(tokens) {
		tok := tokens[idx]
		if isEnvAssign(tok) || tok == "command" || tok == "nocorrect" || tok == "noglob" {
			idx++
			continue
		}
		break
	}
	if idx >= len(tokens) {
		return ParsedLine{}, false
	}

	// Handle "sudo [flags...] <cmd>" transparently only when the real command follows.
	if tokens[idx] == "sudo" {
		idx++
		for idx < len(tokens) && strings.HasPrefix(tokens[idx], "-") {
			idx++
		}
		if idx >= len(tokens) {
			return ParsedLine{}, false
		}
	}

	cmd := tokens[idx]
	if !isSafeCommandToken(cmd) {
		return ParsedLine{}, false
	}

	trailingSpace := len(buffer) > 0 && unicode.IsSpace(rune(buffer[len(buffer)-1]))

	// Do not complete the command name itself; Zsh handles command-name completion natively.
	if idx == len(tokens)-1 && !trailingSpace {
		return ParsedLine{}, false
	}

	// Avoid completing filenames right after shell redirection operators.
	if len(tokens) >= 2 {
		prev := tokens[len(tokens)-1]
		if trailingSpace && isRedirectOp(prev) {
			return ParsedLine{}, false
		}
		if !trailingSpace && len(tokens) >= 2 && isRedirectOp(tokens[len(tokens)-2]) {
			return ParsedLine{}, false
		}
	}

	var args []string
	var current string
	var prefixBefore string

	if trailingSpace {
		if idx+1 < len(tokens) {
			args = append(args, tokens[idx+1:]...)
		}
		current = ""
		prefixBefore = buffer
	} else {
		lastIdx := len(tokens) - 1
		if idx+1 < lastIdx {
			args = append(args, tokens[idx+1:lastIdx]...)
		}
		current = tokens[lastIdx]
		absStart := segStart + spans[lastIdx][0]
		prefixBefore = buffer[:absStart]
	}

	// Build a clean command-only segment for protocols like `mise __complete_word__ --line`.
	cmdOffset := spans[idx][0]
	cleanSegment := segment[cmdOffset:]

	return ParsedLine{
		Command:             cmd,
		Args:                args,
		Current:             current,
		TrailingSpace:       trailingSpace,
		PrefixBeforeCurrent: prefixBefore,
		Segment:             cleanSegment,
	}, true
}

// findLastSegmentStart scans the buffer respecting single/double quotes and escapes,
// returning the byte index right after the last command separator (;, |, &&, ||).
// Returns -1 if a quote is left unclosed.
func findLastSegmentStart(s string) int {
	inSingle := false
	inDouble := false
	escaped := false
	lastSep := 0

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case ';':
			lastSep = i + 1
		case '|':
			if i+1 < len(s) && s[i+1] == '|' {
				i++
			}
			lastSep = i + 1
		case '&':
			if i+1 < len(s) && s[i+1] == '&' {
				i++
				lastSep = i + 1
			}
		}
	}

	if inSingle || inDouble || escaped {
		return -1
	}
	return lastSep
}

// tokenizeWithSpans splits a simple command segment into tokens and their [start, end) byte spans.
func tokenizeWithSpans(s string) ([]string, [][2]int, bool) {
	var tokens []string
	var spans [][2]int

	i := 0
	n := len(s)
	for i < n {
		for i < n && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= n {
			break
		}
		start := i
		var b strings.Builder
		inSingle := false
		inDouble := false
		escaped := false

		for i < n {
			c := s[i]
			if escaped {
				b.WriteByte(c)
				escaped = false
				i++
				continue
			}
			if inSingle {
				if c == '\'' {
					inSingle = false
				} else {
					b.WriteByte(c)
				}
				i++
				continue
			}
			if inDouble {
				if c == '\\' {
					escaped = true
				} else if c == '"' {
					inDouble = false
				} else {
					b.WriteByte(c)
				}
				i++
				continue
			}
			if unicode.IsSpace(rune(c)) {
				break
			}
			switch c {
			case '\\':
				escaped = true
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			default:
				b.WriteByte(c)
			}
			i++
		}

		if inSingle || inDouble || escaped {
			return nil, nil, false
		}
		tokens = append(tokens, b.String())
		spans = append(spans, [2]int{start, i})
	}

	return tokens, spans, true
}

func isEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := tok[i]
		if i == 0 && !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func isRedirectOp(tok string) bool {
	switch tok {
	case ">", ">>", "<", "<<", "2>", "2>>", "&>", "&>>", "1>", "1>>":
		return true
	}
	return false
}

func isSafeCommandToken(cmd string) bool {
	if cmd == "" || strings.HasPrefix(cmd, "-") || strings.ContainsAny(cmd, "$`()[]{}*?<>") {
		return false
	}
	// Skip shell keywords and builtins that are not external CLI binaries.
	switch cmd {
	case "if", "then", "else", "elif", "fi", "for", "while", "until", "do", "done",
		"case", "esac", "in", "function", "time", "!", "{", "}", "[[", "]]",
		"cd", "echo", "printf", "export", "unset", "local", "typeset", "alias",
		"unalias", "source", ".", "exit", "return", "shift", "read", "eval", "exec",
		"history", "jobs", "fg", "bg", "wait", "true", "false", "test":
		return false
	}
	return true
}
