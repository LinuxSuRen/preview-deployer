package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/LinuxSuRen/preview-deployer/internal/logger"
	"github.com/LinuxSuRen/preview-deployer/internal/model"
)

// maxSourceBytes bounds the compressed repository archive we are willing to
// transfer into a preview VM.
const maxSourceBytes = 64 << 20

// sourceArchiveTTL keeps a downloaded subtree around long enough for retries and
// several environments of the same commit, without growing without bound.
const (
	sourceArchiveTTL   = 10 * time.Minute
	sourceArchiveLimit = 16
)

type cachedArchive struct {
	raw     []byte
	expires time.Time
}

var (
	sourceCacheMu sync.Mutex
	sourceCache   = map[string]cachedArchive{}

	// sourceFlight deduplicates concurrent downloads of the same tree: the
	// deployment warm-up and the agent request usually race for the same commit.
	sourceFlightMu sync.Mutex
	sourceFlight   = map[string]chan struct{}{}
)

// sourceError classifies a failed archive download so the agent (and the UI) can
// tell "try again later" from "this will never work".
type sourceError struct {
	reason    string
	transient bool
	err       error
}

func (e *sourceError) Error() string { return e.reason + ": " + e.err.Error() }
func (e *sourceError) Unwrap() error { return e.err }

// SourceErrorReason renders a short, human readable reason for the agent.
func SourceErrorReason(err error) (string, bool) {
	var se *sourceError
	if errors.As(err, &se) {
		return se.reason, se.transient
	}
	return "源码包下载失败", true
}

func cachedSource(key string) ([]byte, bool) {
	sourceCacheMu.Lock()
	defer sourceCacheMu.Unlock()
	entry, ok := sourceCache[key]
	if !ok || time.Now().After(entry.expires) {
		delete(sourceCache, key)
		return nil, false
	}
	return entry.raw, true
}

func storeSource(key string, raw []byte) {
	sourceCacheMu.Lock()
	defer sourceCacheMu.Unlock()
	if len(sourceCache) >= sourceArchiveLimit {
		for k := range sourceCache {
			delete(sourceCache, k)
			break
		}
	}
	sourceCache[key] = cachedArchive{raw: raw, expires: time.Now().Add(sourceArchiveTTL)}
}

// sourceArchive downloads the repository at ref and repacks the entries below
// prefix into a tar.gz with paths relative to that prefix. An empty result means
// there is nothing to deliver.
//
// The download is much slower than an API call (seconds to a minute for a real
// repository), so it gets its own generous timeout and a short lived cache.
func (g *GitHub) sourceArchive(repo, ref, prefix string) ([]byte, error) {
	key := repo + "@" + ref + "#" + prefix
	if raw, ok := cachedSource(key); ok {
		return raw, nil
	}
	sourceFlightMu.Lock()
	if ch, running := sourceFlight[key]; running {
		sourceFlightMu.Unlock()
		<-ch
		if raw, ok := cachedSource(key); ok {
			return raw, nil
		}
		return g.downloadSource(key, repo, ref, prefix)
	}
	ch := make(chan struct{})
	sourceFlight[key] = ch
	sourceFlightMu.Unlock()
	defer func() {
		sourceFlightMu.Lock()
		delete(sourceFlight, key)
		sourceFlightMu.Unlock()
		close(ch)
	}()
	return g.downloadSource(key, repo, ref, prefix)
}

// downloadSource fetches the tarball with one retry on a transient failure: the
// link to GitHub is the flaky part, not the request itself.
func (g *GitHub) downloadSource(key, repo, ref, prefix string) ([]byte, error) {
	raw, err := g.fetchSource(repo, ref, prefix)
	if err != nil {
		var se *sourceError
		if errors.As(err, &se) && se.transient {
			time.Sleep(3 * time.Second)
			raw, err = g.fetchSource(repo, ref, prefix)
		}
	}
	if err != nil {
		logger.Warn("source archive failed", "repo", repo, "ref", ref, "prefix", prefix, "err", err)
		return nil, err
	}
	storeSource(key, raw)
	return raw, nil
}

func (g *GitHub) fetchSource(repo, ref, prefix string) ([]byte, error) {
	url := fmt.Sprintf("%s/repos/%s/tarball/%s", g.BaseURL, repo, ref)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	client := &http.Client{Timeout: 10 * time.Minute, Transport: outboundTransport}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, &sourceError{reason: "源码包下载超时或网络不可达", transient: true, err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &sourceError{reason: "仓库或提交不存在（检查 ref 与访问权限）", transient: false,
			err: fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))}
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, &sourceError{reason: fmt.Sprintf("GitHub 返回 HTTP %d", resp.StatusCode), transient: resp.StatusCode >= 500,
			err: fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))}
	}
	raw, err := extractSubtree(io.LimitReader(resp.Body, maxSourceBytes), prefix)
	if err != nil {
		return nil, &sourceError{reason: "源码包解析失败（可能超过 64MB 上限）", transient: false, err: err}
	}
	logger.Info("source archive prepared", "repo", repo, "ref", ref, "prefix", prefix,
		"bytes", len(raw), "took", time.Since(started).Round(time.Millisecond).String())
	return raw, nil
}

// extractSubtree copies the tar entries under prefix from a GitHub tarball into a
// new tar.gz whose paths are relative to prefix. GitHub wraps everything in one
// top level directory ("<owner>-<repo>-<sha>/"), which is stripped here.
func extractSubtree(archive io.Reader, prefix string) ([]byte, error) {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return nil, fmt.Errorf("读取源码包失败: %w", err)
	}
	defer gz.Close()

	prefix = strings.Trim(path.Clean("/"+prefix), "/")
	var out bytes.Buffer
	outGz := gzip.NewWriter(&out)
	outTar := tar.NewWriter(outGz)
	reader := tar.NewReader(gz)

	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		// Strip the wrapping directory GitHub adds.
		parts := strings.SplitN(strings.TrimPrefix(header.Name, "./"), "/", 2)
		if len(parts) < 2 {
			continue
		}
		rel := parts[1]
		if prefix != "" {
			switch {
			case rel == prefix:
				rel = "."
			case strings.HasPrefix(rel, prefix+"/"):
				rel = strings.TrimPrefix(rel, prefix+"/")
			default:
				continue
			}
		}
		if rel == "." {
			continue
		}
		if strings.Contains(rel, "..") {
			continue
		}
		header.Name = rel
		if header.Typeflag == tar.TypeDir {
			header.Name = strings.TrimSuffix(rel, "/") + "/"
		}
		if err := outTar.WriteHeader(header); err != nil {
			return nil, err
		}
		if header.Typeflag == tar.TypeReg && header.Size > 0 {
			if _, err := io.CopyN(outTar, reader, header.Size); err != nil {
				return nil, err
			}
		}
	}
	if err := outTar.Close(); err != nil {
		return nil, err
	}
	if err := outGz.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// composeDir is the directory the compose file lives in; relative bind mounts and
// build contexts resolve against it.
func composeDir(project *model.Project) string {
	dir := path.Dir(composePath(project))
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}
