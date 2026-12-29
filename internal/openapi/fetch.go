package openapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CacheTTL is how long a downloaded spec is used before it is fetched again.
// The spec only changes when the server is upgraded.
const CacheTTL = time.Hour

// maxSpecBytes caps the download; the Pangolin spec is around 1 MB.
const maxSpecBytes = 32 << 20

// Loader fetches the spec a server publishes and caches it on disk.
type Loader struct {
	// SpecURL is the full URL of openapi.json.
	SpecURL string
	// CacheDir holds cached specs; empty disables caching.
	CacheDir string
	// Refresh skips a fresh cache entry and downloads the spec.
	Refresh bool
	// UserAgent is sent with the download.
	UserAgent string
	// HTTPClient defaults to a client with a 30 second timeout.
	HTTPClient *http.Client
	// Warn, when set, is told when a stale cached copy is used because the
	// download failed.
	Warn func(format string, args ...any)
}

// DefaultCacheDir is <user cache dir>/pangolin/openapi.
func DefaultCacheDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "pangolin", "openapi")
}

func (l *Loader) cacheFile() string {
	if l.CacheDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(l.SpecURL))
	return filepath.Join(l.CacheDir, hex.EncodeToString(sum[:8])+".json")
}

// Load returns the spec, from the cache when it is fresh enough.
func (l *Loader) Load(ctx context.Context) (*Spec, error) {
	cacheFile := l.cacheFile()

	if cacheFile != "" && !l.Refresh {
		if info, err := os.Stat(cacheFile); err == nil && time.Since(info.ModTime()) < CacheTTL {
			if data, err := os.ReadFile(cacheFile); err == nil {
				if spec, err := Parse(data); err == nil {
					return spec, nil
				}
			}
		}
	}

	data, fetchErr := l.download(ctx)
	if fetchErr == nil {
		spec, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.SpecURL, err)
		}
		if cacheFile != "" {
			l.writeCache(cacheFile, data)
		}
		return spec, nil
	}

	// Fall back to a stale copy rather than failing outright.
	if cacheFile != "" {
		if data, err := os.ReadFile(cacheFile); err == nil {
			if spec, err := Parse(data); err == nil {
				if l.Warn != nil {
					l.Warn("Could not refresh the API spec (%v); using a cached copy", fetchErr)
				}
				return spec, nil
			}
		}
	}
	return nil, fetchErr
}

func (l *Loader) download(ctx context.Context) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.SpecURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if l.UserAgent != "" {
		req.Header.Set("User-Agent", l.UserAgent)
	}

	client := l.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch the API spec from %s: %w", l.SpecURL, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSpecBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to read the API spec from %s: %w", l.SpecURL, err)
	}
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%s was not found: this Pangolin server does not publish its integration API spec there (it needs Pangolin 1.29 or newer)", l.SpecURL)
		}
		return nil, fmt.Errorf("failed to fetch the API spec from %s: HTTP %d", l.SpecURL, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.Contains(ct, "json") {
		return nil, fmt.Errorf("%s returned %s, not JSON: this Pangolin server does not publish its integration API spec there (it needs Pangolin 1.29 or newer)", l.SpecURL, ct)
	}
	return data, nil
}

func (l *Loader) writeCache(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".openapi-*")
	if err != nil {
		return
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return
	}
	tmp.Close()
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
	}
}
