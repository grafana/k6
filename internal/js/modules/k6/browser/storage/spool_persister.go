package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/env"
)

// spoolManifestName is the name of the manifest file inside a run folder.
const spoolManifestName = "manifest.jsonl"

// spoolManifestEntry is one line of the manifest. It describes one saved screenshot.
type spoolManifestEntry struct {
	N          int       `json:"n"`
	File       string    `json:"file"`
	Path       string    `json:"path"`
	CapturedAt time.Time `json:"captured_at"` //nolint:tagliatelle
	Size       int       `json:"size"`
	Format     string    `json:"format"`
}

// SpoolFilePersister saves screenshots into a folder created for the test run
// inside dir. Each screenshot is saved as <n>.<ext>, where n counts the
// screenshots of the run from 1, and is listed in a manifest file in the same
// folder. The path given by the script is only recorded in the manifest.
//
// Once a screenshot is saved and listed, "screenshot:<n>" is logged, so that
// the screenshot can be tied to the point of the test where it was taken.
//
// Persist never returns an error: failing to save a screenshot is logged and
// must not fail the test.
type SpoolFilePersister struct {
	dir    string
	logger logrus.FieldLogger
	now    func() time.Time

	mu     sync.Mutex
	runDir string
	n      int
}

// NewSpoolFilePersister creates a SpoolFilePersister that saves into dir.
// No folder is created until the first screenshot is saved.
func NewSpoolFilePersister(dir string, logger logrus.FieldLogger) *SpoolFilePersister {
	return &SpoolFilePersister{
		dir:    dir,
		logger: logger,
		now:    time.Now,
	}
}

// Persist saves data as the next screenshot of the run, lists it in the
// manifest and logs its marker.
func (s *SpoolFilePersister) Persist(_ context.Context, path string, data io.Reader) error {
	// Screenshots are saved one at a time so numbers are given out in the
	// order the screenshots are listed, with no gaps.
	s.mu.Lock()
	defer s.mu.Unlock()

	capturedAt := s.now()
	n := s.n + 1
	if err := s.save(n, path, capturedAt, data); err != nil {
		s.logFailure(err)
		return nil
	}
	s.n = n

	s.logger.Info("screenshot:" + strconv.Itoa(n))

	return nil
}

func (s *SpoolFilePersister) save(n int, path string, capturedAt time.Time, data io.Reader) error {
	buf, err := io.ReadAll(data)
	if err != nil {
		return fmt.Errorf("reading screenshot data: %w", err)
	}

	format, ext, err := imageFormat(buf)
	if err != nil {
		return err
	}

	runDir, err := s.ensureRunDir(capturedAt)
	if err != nil {
		return err
	}

	name := strconv.Itoa(n) + ext
	file := filepath.Join(runDir, name)
	if err := writeNewFile(file, buf); err != nil {
		return err
	}

	line, err := json.Marshal(spoolManifestEntry{
		N:          n,
		File:       name,
		Path:       path,
		CapturedAt: capturedAt.UTC(),
		Size:       len(buf),
		Format:     format,
	})
	if err != nil {
		_ = os.Remove(file) //nolint:forbidigo
		return fmt.Errorf("encoding manifest entry: %w", err)
	}
	if err := appendLine(filepath.Join(runDir, spoolManifestName), line); err != nil {
		// An unlisted file is ignored by readers of the manifest, but
		// don't leave it behind.
		_ = os.Remove(file) //nolint:forbidigo
		return err
	}

	return nil
}

// ensureRunDir creates the folder for this run on the first call. The name
// starts with the time so that folders sort in the order runs started.
func (s *SpoolFilePersister) ensureRunDir(now time.Time) (string, error) {
	if s.runDir != "" {
		return s.runDir, nil
	}

	if err := os.MkdirAll(s.dir, 0o755); err != nil { //nolint:forbidigo,gosec
		return "", err
	}
	runDir, err := os.MkdirTemp(s.dir, now.UTC().Format("20060102T150405Z")+"-") //nolint:forbidigo
	if err != nil {
		return "", err
	}
	s.runDir = runDir
	s.logger.Debugf("saving screenshots to %s", runDir)

	return runDir, nil
}

func writeNewFile(name string, data []byte) (err error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:forbidigo,gosec
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	_, err = f.Write(data)
	return err
}

func appendLine(name string, line []byte) (err error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:forbidigo,gosec
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	// One write per line, so a reader never sees two entries interleaved.
	_, err = f.Write(append(line, '\n'))
	return err
}

const (
	pngSignature  = "\x89PNG\r\n\x1a\n"
	jpegSignature = "\xff\xd8\xff"
)

// imageFormat returns the format and file extension of a screenshot.
func imageFormat(data []byte) (format, ext string, err error) {
	switch {
	case bytes.HasPrefix(data, []byte(pngSignature)):
		return "png", ".png", nil
	case bytes.HasPrefix(data, []byte(jpegSignature)):
		return "jpeg", ".jpg", nil
	default:
		return "", "", errors.New("unrecognised image format")
	}
}

// logFailure logs why a screenshot wasn't saved. Problems the user can fix are
// logged as warnings that say how to fix them; anything else is an internal
// error.
func (s *SpoolFilePersister) logFailure(err error) {
	const prefix = "screenshot not saved: "

	switch {
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		s.logger.Warnf(prefix+"%v; check that %s is writable", err, env.ScreenshotsDir)
	case errors.Is(err, syscall.ENOSPC):
		s.logger.Warnf(prefix+"%v; free some disk space or point %s to another disk", err, env.ScreenshotsDir)
	case errors.Is(err, syscall.ENOTDIR):
		s.logger.Warnf(prefix+"%v; %s is not a directory, set it to a directory", err, env.ScreenshotsDir)
	default:
		s.logger.Errorf("internal error saving screenshot: %v (please report this)", err)
	}
}
