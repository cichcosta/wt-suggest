package keyring

import (
	"bytes"
	"errors"
	"fmt"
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

// Lookup retrieves an API key from GNOME Keyring (checks wt-suggest first, then legacy aichat).
func Lookup(provider string) string {
	bin, err := secretToolPath()
	if err != nil {
		return ""
	}
	for _, svc := range []string{PrimaryService, LegacyService} {
		out, err := exec.Command(bin, "lookup", "service", svc, "provider", provider).Output()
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
	for _, svc := range []string{PrimaryService, LegacyService} {
		_ = exec.Command(bin, "clear", "service", svc, "provider", provider).Run()
	}
	return nil
}
