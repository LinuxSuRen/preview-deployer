// Package service holds the business orchestration.
package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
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
	return &GitHub{Token: token, BaseURL: baseURL, Client: &http.Client{Timeout: 30 * time.Second, Transport: outboundTransport}}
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
		return nil, &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: string(data)}
	}
	return data, nil
}

// APIError is a non-2xx GitHub response.
type APIError struct {
	Method string
	Path   string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("github %s %s: HTTP %d: %s", e.Method, e.Path, e.Status, truncate(e.Body, 300))
}

// RawFileError carries the context of a failed contents request so callers can
// tell a missing ref ("no commit found") apart from a missing file.
type RawFileError struct {
	Repo   string
	Path   string
	Ref    string
	Status int
	Body   string
}

// Error reports the reason only: callers already know which repo and ref they
// asked for and add that context themselves, so repeating it here would nest
// "repo@ref" twice in the final message.
func (e *RawFileError) Error() string {
	switch {
	case e.Status == http.StatusNotFound && isMissingRefBody(e.Body):
		return "ref 不存在"
	case e.Status == http.StatusNotFound:
		return "该 ref 上没有这个文件"
	default:
		return fmt.Sprintf("HTTP %d", e.Status)
	}
}

// IsMissingRef reports whether err means the ref itself does not exist. GitHub
// answers that with 404 and a "No commit found for the ref" message, which is
// the signal to retry with a branch name or the fork repository.
func IsMissingRef(err error) bool {
	var e *RawFileError
	if !errors.As(err, &e) || e.Status != http.StatusNotFound {
		return false
	}
	return isMissingRefBody(e.Body)
}

func isMissingRefBody(body string) bool {
	return strings.Contains(strings.ToLower(body), "no commit found")
}

// RawFile reads a file from a repository at a specific ref.
func (g *GitHub) RawFile(repo, path, ref string) ([]byte, error) {
	p := fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, path, ref)
	data, err := g.do(http.MethodGet, p, nil, "application/vnd.github.raw")
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			return nil, &RawFileError{Repo: repo, Path: path, Ref: ref, Status: apiErr.Status, Body: apiErr.Body}
		}
		return nil, err
	}
	return data, nil
}

// Comment posts a comment on an issue or pull request.
func (g *GitHub) Comment(repo string, number int, body string) error {
	p := fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number)
	_, err := g.do(http.MethodPost, p, map[string]string{"body": body}, "application/vnd.github+json")
	return err
}

// PullRequest is the subset of a GitHub pull request the poller needs.
type PullRequest struct {
	Number int `json:"number"`
	Head   struct {
		SHA  string `json:"sha"`
		Ref  string `json:"ref"`
		Repo struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
}

// LabelNames lists the label names of the pull request.
func (p PullRequest) LabelNames() []string {
	names := make([]string, 0, len(p.Labels))
	for _, label := range p.Labels {
		names = append(names, label.Name)
	}
	return names
}

// ListOpenPRs returns the open pull requests of a repository. It pages up to
// 500 PRs, which is far beyond what a preview environment can serve anyway.
func (g *GitHub) ListOpenPRs(repo string) ([]PullRequest, error) {
	const (
		perPage = 100
		maxPage = 5
	)
	out := make([]PullRequest, 0, perPage)
	for page := 1; page <= maxPage; page++ {
		path := fmt.Sprintf("/repos/%s/pulls?state=open&per_page=%d&page=%d", repo, perPage, page)
		raw, err := g.do(http.MethodGet, path, nil, "application/vnd.github+json")
		if err != nil {
			return nil, err
		}
		var batch []PullRequest
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, err
		}
		out = append(out, batch...)
		if len(batch) < perPage {
			break
		}
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// LatestTag returns the newest tag and the commit it points at. An empty name
// means the repository has no tags yet.
func (g *GitHub) LatestTag(repo string) (string, string, error) {
	path := fmt.Sprintf("/repos/%s/tags?per_page=1", repo)
	raw, err := g.do(http.MethodGet, path, nil, "application/vnd.github+json")
	if err != nil {
		return "", "", err
	}
	var tags []struct {
		Name   string `json:"name"`
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(raw, &tags); err != nil {
		return "", "", err
	}
	if len(tags) == 0 {
		return "", "", nil
	}
	return tags[0].Name, tags[0].Commit.SHA, nil
}

// BranchHeadSHA returns the head commit of a branch. A missing branch surfaces
// as a 404 so the poller can recycle its environment.
func (g *GitHub) BranchHeadSHA(repo, branch string) (string, error) {
	path := fmt.Sprintf("/repos/%s/branches/%s", repo, branch)
	raw, err := g.do(http.MethodGet, path, nil, "application/vnd.github+json")
	if err != nil {
		return "", err
	}
	var payload struct {
		Commit struct {
			SHA string `json:"sha"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", err
	}
	if payload.Commit.SHA == "" {
		return "", fmt.Errorf("branch %s has no commit", branch)
	}
	return payload.Commit.SHA, nil
}

// IsNotFound reports whether err is a 404 from the GitHub API.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// ComposeCandidates lists compose-looking files at a ref. It is used only when
// the configured compose file is missing, to turn a dead end into a hint.
func (g *GitHub) ComposeCandidates(repo, ref string) []string {
	path := fmt.Sprintf("/repos/%s/git/trees/%s?recursive=1", repo, ref)
	raw, err := g.do(http.MethodGet, path, nil, "application/vnd.github+json")
	if err != nil {
		return nil
	}
	var payload struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	out := make([]string, 0, 4)
	for _, entry := range payload.Tree {
		if entry.Type != "blob" {
			continue
		}
		base := entry.Path
		if index := strings.LastIndex(base, "/"); index >= 0 {
			base = base[index+1:]
		}
		if base == "docker-compose.yml" || base == "docker-compose.yaml" ||
			base == "compose.yml" || base == "compose.yaml" {
			out = append(out, entry.Path)
			if len(out) == 5 {
				break
			}
		}
	}
	return out
}
