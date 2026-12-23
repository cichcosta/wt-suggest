package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type ProviderConfig struct {
	Name    string
	APIKey  string
	BaseURL string
	Model   string
}

type Client struct {
	HTTP *http.Client
}

func NewClient(timeout time.Duration) *Client {
	return &Client{
		HTTP: &http.Client{Timeout: timeout},
	}
}

// DefaultProviders builds the prioritized provider chain from available keys.
// fastMode selects ultra-low-latency models (~120-200ms) for inline typing completion.
func DefaultProviders(lookup func(string) string, fastMode bool) []ProviderConfig {
	var list []ProviderConfig

	if k := lookup("groq"); k != "" {
		model := envOr("WT_GROQ_MODEL", "llama-3.3-70b-versatile")
		if fastMode {
			model = envOr("WT_GROQ_FAST_MODEL", "llama-3.1-8b-instant")
		}
		list = append(list, ProviderConfig{
			Name:    "groq",
			APIKey:  k,
			BaseURL: envOr("WT_GROQ_BASE_URL", "https://api.groq.com/openai/v1"),
			Model:   model,
		})
	}

	if k := lookup("gemini"); k != "" {
		model := envOr("WT_GEMINI_MODEL", "gemini-3.5-flash-lite")
		list = append(list, ProviderConfig{
			Name:    "gemini",
			APIKey:  k,
			BaseURL: envOr("WT_GEMINI_BASE_URL", "https://generativelanguage.googleapis.com"),
			Model:   model,
		})
	}

	if k := lookup("openrouter"); k != "" {
		model := envOr("WT_OPENROUTER_MODEL", "qwen/qwen-2.5-coder-32b-instruct:free")
		list = append(list, ProviderConfig{
			Name:    "openrouter",
			APIKey:  k,
			BaseURL: envOr("WT_OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1"),
			Model:   model,
		})
	}

	return list
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// Query tries each configured provider in priority order and returns a clean single-line command.
func (c *Client) Query(ctx context.Context, providers []ProviderConfig, systemPrompt, userPrompt string) (string, string, error) {
	if len(providers) == 0 {
		return "", "", errors.New("no API key configured (run: wt-suggest key set groq | gemini)")
	}
	var lastErr error
	for _, p := range providers {
		var raw string
		var err error
		if p.Name == "gemini" {
			raw, err = c.callGemini(ctx, p, systemPrompt, userPrompt)
		} else {
			raw, err = c.callOpenAICompat(ctx, p, systemPrompt, userPrompt)
		}
		if err != nil {
			lastErr = fmt.Errorf("%s: %w", p.Name, err)
			continue
		}
		cmd := CleanCommand(raw)
		if cmd != "" {
			return cmd, p.Name, nil
		}
		lastErr = fmt.Errorf("%s: empty command returned", p.Name)
	}
	return "", "", lastErr
}

func (c *Client) callOpenAICompat(ctx context.Context, p ProviderConfig, systemPrompt, userPrompt string) (string, error) {
	payload := map[string]any{
		"model":       p.Model,
		"temperature": 0.1,
		"max_tokens":  128,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := strings.TrimRight(p.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(respBytes), 180))
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("no choices returned")
	}
	return parsed.Choices[0].Message.Content, nil
}

func (c *Client) callGemini(ctx context.Context, p ProviderConfig, systemPrompt, userPrompt string) (string, error) {
	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
		"generationConfig": map[string]any{
			"temperature":     0.1,
			"maxOutputTokens": 128,
			"thinkingConfig": map[string]any{
				"thinkingLevel": "minimal",
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", strings.TrimRight(p.BaseURL, "/"), p.Model)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", p.APIKey)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(respBytes), 180))
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", errors.New("no candidates returned")
	}
	return parsed.Candidates[0].Content.Parts[0].Text, nil
}

// CleanCommand extracts a single runnable shell command from LLM output,
// stripping markdown code fences, backticks, prompt prefixes, and refusing NONE.
func CleanCommand(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for _, line := range lines {
		l := strings.TrimSpace(line)
		if l == "" || strings.HasPrefix(l, "```") {
			continue
		}
		l = strings.Trim(l, "`")
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "$ ") {
			l = strings.TrimSpace(strings.TrimPrefix(l, "$ "))
		}
		if strings.EqualFold(l, "NONE") || strings.EqualFold(l, "N/A") {
			return ""
		}
		// Never return multi-line or control characters into ZLE POSTDISPLAY.
		if strings.ContainsAny(l, "\x00\x1b\r\n") {
			return ""
		}
		return l
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
