// Package service holds the business orchestration.
package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// GitHub talks to the GitHub REST API.
type GitHub struct {
	Token   string
	BaseURL string
	Client  *http.Client
}

// NewGitHub builds a client. An empty token still works for public repositories.
func NewGitHub(token, baseURL string) *GitHub {
	if baseURL == "" {
		baseURL = "https://api.github.com"
	}
	return &GitHub{Token: token, BaseURL: baseURL, Client: &http.Client{Timeout: 30 * time.Second}}
}

func (g *GitHub) do(method, path string, body any, accept string) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, g.BaseURL+path, reader)
	if err != nil {
		return nil, err
	}
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	req.Header.Set("Accept", accept)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("github %s %s: HTTP %d: %s", method, path, resp.StatusCode, truncate(string(data), 300))
	}
	return data, nil
}

// RawFile reads a file from a repository at a specific ref.
func (g *GitHub) RawFile(repo, path, ref string) ([]byte, error) {
	p := fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, path, ref)
	return g.do(http.MethodGet, p, nil, "application/vnd.github.raw")
}

// Comment posts a comment on an issue or pull request.
func (g *GitHub) Comment(repo string, number int, body string) error {
	p := fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number)
	_, err := g.do(http.MethodPost, p, map[string]string{"body": body}, "application/vnd.github+json")
	return err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
