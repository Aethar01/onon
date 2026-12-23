package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"onon/internal/paths"
)

// A downloaded onon can replace itself: Prepare downloads a release and
// checks it, and Staged.Install puts it in place of the one running, which
// then quits and is started again. How differs between systems, which each
// say in installable, assetName, stage and Staged.Install.

// downloadTimeout bounds a download, which may be slow but must not hang.
const downloadTimeout = 30 * time.Minute

// release is what the GitHub API says of a release.
type release struct {
	TagName string  `json:"tag_name"`
	Assets  []asset `json:"assets"`
}

type asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // sha256:HEX
}

// Installable reports whether this onon can install the release info
// found: one that is newer, for an onon that was downloaded rather than
// installed by a package manager, and that lives where it can be replaced.
func Installable(info Info) bool {
	return info.Available && info.Method == "" && info.URL == ReleasesURL && installable() == nil
}

// Staged is a release downloaded and checked, ready to install.
type Staged struct {
	Version string
	staging
}

// Prepare downloads the latest release for this system and checks it. As it
// downloads it calls progress with the release's version and how much of it,
// out of 100, has arrived.
func Prepare(ctx context.Context, progress func(version string, percent int)) (*Staged, error) {
	if err := installable(); err != nil {
		return nil, err
	}
	var latest release
	if err := getJSON(ctx, latestURL, &latest); err != nil {
		return nil, err
	}
	if _, ok := parseVersion(latest.TagName); !ok {
		return nil, fmt.Errorf("latest release has an unexpected tag %q", latest.TagName)
	}
	name := assetName(latest.TagName)
	for _, a := range latest.Assets {
		if a.Name != name {
			continue
		}
		dir := downloadDir()
		if err := CleanUp(); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		file := filepath.Join(dir, name)
		err := download(ctx, a, file, func(percent int) { progress(latest.TagName, percent) })
		if err == nil {
			var staged staging
			if staged, err = stage(ctx, file, a.Digest, latest.TagName); err == nil {
				return &Staged{Version: latest.TagName, staging: staged}, nil
			}
		}
		CleanUp()
		return nil, err
	}
	return nil, fmt.Errorf("onon %s has no download for this system", latest.TagName)
}

func downloadDir() string { return filepath.Join(paths.CacheDir(), "update") }

// CleanUp removes what an earlier update downloaded.
func CleanUp() error { return os.RemoveAll(downloadDir()) }

// download writes a to file, failing unless it is what GitHub says it is.
func download(ctx context.Context, a asset, file string, progress func(percent int)) error {
	if !strings.HasPrefix(a.Digest, "sha256:") || a.Size <= 0 {
		return fmt.Errorf("%s has no checksum to check it with", a.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError{resp.StatusCode, resp.Status}
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	sum := sha256.New()
	count := &percentWriter{total: a.Size, percent: -1, report: progress}
	// One byte over the size is enough to fail the checksum.
	_, err = io.Copy(io.MultiWriter(out, sum, count), io.LimitReader(resp.Body, a.Size+1))
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	return checkSum(sum, a.Digest, a.Name)
}

// checkSum fails unless sum, of the file name, is digest.
func checkSum(sum hash.Hash, digest, name string) error {
	if got := "sha256:" + hex.EncodeToString(sum.Sum(nil)); !strings.EqualFold(got, digest) {
		return fmt.Errorf("%s does not match its checksum", name)
	}
	return nil
}

// percentWriter reports how much of total was written to it, each time that
// comes to another percent.
type percentWriter struct {
	written, total int64
	percent        int
	report         func(percent int)
}

func (w *percentWriter) Write(p []byte) (int, error) {
	w.written += int64(len(p))
	if percent := int(min(w.written*100/w.total, 100)); percent != w.percent {
		w.percent = percent
		w.report(percent)
	}
	return len(p), nil
}
