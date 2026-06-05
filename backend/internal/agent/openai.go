package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"review-platform/backend/internal/config"
	"review-platform/backend/internal/domain"
	"review-platform/backend/internal/runner"
)

type OpenAICompatibleAgent struct {
	httpClient *http.Client
}

func NewOpenAICompatibleAgent() *OpenAICompatibleAgent {
	return &OpenAICompatibleAgent{}
}

func (a *OpenAICompatibleAgent) Review(ctx context.Context, model config.Model, review domain.Review, snapshot runner.Snapshot) (string, error) {
	prompt := buildPrompt(review, snapshot)
	payload := chatRequest{
		Model: model.ModelID,
		Messages: []chatMessage{
			{Role: "system", Content: "You are a strict internal code review agent. Check only whether the uploaded YouTrack task and team code style are satisfied by the provided git diff. Do not ask to run tests or linters. Return Markdown only."},
			{Role: "user", Content: prompt},
		},
		Temperature: 0.1,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal chat request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(model.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create chat request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if model.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+model.APIKey)
	}

	client := a.httpClient
	if client == nil {
		client = &http.Client{Timeout: model.Timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("send chat request: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read chat response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("chat response status %d: %s", resp.StatusCode, string(raw))
	}

	var decoded chatResponse
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return "", fmt.Errorf("decode chat response: %w", err)
	}
	if len(decoded.Choices) == 0 {
		return "", fmt.Errorf("chat response has no choices")
	}
	return decoded.Choices[0].Message.Content, nil
}

func buildPrompt(review domain.Review, snapshot runner.Snapshot) string {
	var b strings.Builder
	b.WriteString("# Review request\n\n")
	b.WriteString("Repository: ")
	b.WriteString(review.RepoURL)
	b.WriteString("\nBranch: ")
	b.WriteString(review.Branch)
	b.WriteString("\nBase branch: ")
	b.WriteString(review.BaseBranch)
	b.WriteString("\n\n# YouTrack task\n\n")
	b.WriteString(review.Task.Content)
	b.WriteString("\n\n# Team style files\n\n")
	for _, file := range review.StyleFiles {
		b.WriteString("## ")
		b.WriteString(file.Name)
		b.WriteString("\n\n")
		b.WriteString(file.Content)
		b.WriteString("\n\n")
	}
	b.WriteString("# Repository files\n\n```text\n")
	b.WriteString(limit(snapshot.Tree, 30000))
	b.WriteString("\n```\n\n# Git diff to review\n\n```diff\n")
	b.WriteString(limit(snapshot.Diff, 180000))
	b.WriteString("\n```\n\n")
	b.WriteString("Return a Markdown report in Russian with this structure: summary, blocking findings, non-blocking findings, matched requirements, and code references with file paths and line/function names when possible.")
	return b.String()
}

func limit(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "\n\n[truncated]"
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
}
