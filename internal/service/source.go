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
)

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
	url := fmt.Sprintf("%s/repos/%s/tarball/%s", g.BaseURL, repo, ref)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if g.Token != "" {
		req.Header.Set("Authorization", "Bearer "+g.Token)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("下载源码包失败: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	raw, err := extractSubtree(io.LimitReader(resp.Body, maxSourceBytes), prefix)
	if err != nil {
		return nil, err
	}
	logger.Info("source archive prepared", "repo", repo, "ref", ref, "prefix", prefix,
		"bytes", len(raw), "took", time.Since(started).Round(time.Millisecond).String())
	storeSource(key, raw)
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
