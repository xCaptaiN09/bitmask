// Package update implements self-update from GitHub releases.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const repo = "xCaptaiN09/bitmask"

// Latest returns the newest release tag (e.g. "v0.2.0").
func Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github releases HTTP %d", resp.StatusCode)
	}
	var out struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return "", err
	}
	if out.TagName == "" {
		return "", fmt.Errorf("no releases found")
	}
	return out.TagName, nil
}

// Self downloads the current platform's release binary and replaces the
// running executable atomically. Returns the installed version.
func Self(ctx context.Context, currentVersion string) (string, error) {
	tag, err := Latest(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimPrefix(tag, "v") == strings.TrimPrefix(currentVersion, "v") {
		return tag, nil // already current
	}
	version := strings.TrimPrefix(tag, "v")
	name := fmt.Sprintf("bitmask_%s_%s_%s", version, runtime.GOOS, runtime.GOARCH)
	ext := "tar.gz"
	if runtime.GOOS == "windows" {
		ext = "zip"
	}
	base := fmt.Sprintf("https://github.com/%s/releases/download/%s/", repo, tag)

	client := &http.Client{Timeout: 120 * time.Second}
	archive, err := download(ctx, client, base+name+"."+ext)
	if err != nil {
		return "", err
	}
	if sums, err := download(ctx, client, base+"checksums.txt"); err == nil {
		expected := ""
		for _, line := range strings.Split(string(sums), "\n") {
			if strings.Contains(line, name+"."+ext) {
				expected = strings.Fields(line)[0]
				break
			}
		}
		if expected != "" {
			actual := sha256.Sum256(archive)
			if hex.EncodeToString(actual[:]) != expected {
				return "", fmt.Errorf("checksum mismatch")
			}
		}
	}

	bin, err := extractBinary(archive, ext)
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	tmp, err := os.CreateTemp(dir, ".bitmask-update-*")
	if err != nil {
		return "", fmt.Errorf("cannot write next to %s (try reinstalling via install.sh): %w", exe, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(bin); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, exe); err != nil {
		return "", err
	}
	return tag, nil
}

func download(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 64<<20))
}

func extractBinary(archive []byte, ext string) ([]byte, error) {
	binName := "bitmask"
	if runtime.GOOS == "windows" {
		binName = "bitmask.exe"
	}
	if ext == "zip" {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == binName {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(rc)
			}
		}
		return nil, fmt.Errorf("binary not found in archive")
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == binName {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("binary not found in archive")
}