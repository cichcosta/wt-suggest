package keyring

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	PrimaryService = "wt-suggest"
	LegacyService  = "aichat"
)

var ValidProviders = []string{"groq", "gemini", "openrouter"}

func IsValidProvider(p string) bool {
	for _, v := range ValidProviders {
		if p == v {
			return true
		}
	}
	return false
}

func secretToolPath() (string, error) {
	p, err := exec.LookPath("secret-tool")
	if err != nil {
		return "", errors.New("secret-tool (libsecret) is not installed")
	}
	return p, nil
}

// commandEnv ensures DBUS_SESSION_BUS_ADDRESS and XDG_RUNTIME_DIR are populated
// even when wt-suggest is spawned from a compositor/WezTerm daemon lacking them.
func commandEnv() []string {
	env := os.Environ()
	uid := os.Getuid()
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		cand := fmt.Sprintf("/run/user/%d", uid)
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			runtimeDir = cand
			env = append(env, "XDG_RUNTIME_DIR="+runtimeDir)
		}
	}
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" && runtimeDir != "" {
		bus := runtimeDir + "/bus"
		if _, err := os.Stat(bus); err == nil {
			env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path="+bus)
		}
	}
	return env
}

// Lookup retrieves an API key from GNOME Keyring (checks wt-suggest first, then legacy aichat).
func Lookup(provider string) string {
	bin, err := secretToolPath()
	if err != nil {
		return ""
	}
	env := commandEnv()
	for _, svc := range []string{PrimaryService, LegacyService} {
		cmd := exec.Command(bin, "lookup", "service", svc, "provider", provider)
		cmd.Env = env
		out, err := cmd.Output()
		if err == nil {
			key := strings.TrimSpace(string(out))
			if key != "" {
				return key
			}
		}
	}
	return ""
}

// Store saves an API key encrypted in GNOME Keyring.
func Store(provider, apiKey string) error {
	bin, err := secretToolPath()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "store",
		"--label", fmt.Sprintf("wt-suggest (%s)", provider),
		"service", PrimaryService,
		"provider", provider,
	)
	cmd.Env = commandEnv()
	cmd.Stdin = bytes.NewBufferString(apiKey)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("secret-tool store failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Remove deletes an API key from both primary and legacy keyring entries.
func Remove(provider string) error {
	bin, err := secretToolPath()
	if err != nil {
		return err
	}
	env := commandEnv()
	for _, svc := range []string{PrimaryService, LegacyService} {
		cmd := exec.Command(bin, "clear", "service", svc, "provider", provider)
		cmd.Env = env
		_ = cmd.Run()
	}
	return nil
}
