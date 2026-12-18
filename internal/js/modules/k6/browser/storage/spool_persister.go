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
	"sync/atomic"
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
	dir      string
	logger   logrus.FieldLogger
	now      func() time.Time
	openFile func(name string, flag int, perm fs.FileMode) (spoolFile, error)

	// n is the number given to the last screenshot of the run.
	n atomic.Int64

	// runDirOnce creates the run folder on the first screenshot. If that
	// fails, it isn't tried again and no screenshot of the run is saved.
	runDirOnce sync.Once
	runDir     string
	runDirErr  error

	// manifestMu keeps manifest lines whole when screenshots are saved
	// at the same time.
	manifestMu sync.Mutex
}

// spoolFile is the part of *os.File that SpoolFilePersister uses.
type spoolFile interface {
	io.WriteCloser
	Stat() (fs.FileInfo, error)
	Truncate(size int64) error
}

// NewSpoolFilePersister creates a SpoolFilePersister that saves into dir.
// No folder is created until the first screenshot is saved.
func NewSpoolFilePersister(dir string, logger logrus.FieldLogger) *SpoolFilePersister {
	return &SpoolFilePersister{
		dir:    dir,
		logger: logger,
		now:    time.Now,
		openFile: func(name string, flag int, perm fs.FileMode) (spoolFile, error) {
			return os.OpenFile(name, flag, perm) //nolint:forbidigo,gosec
		},
	}
}

// Persist saves data as the next screenshot of the run, lists it in the
// manifest and logs its marker.
//
// Each call gets its own number. Screenshots saved at the same time may be
// listed out of order, and a screenshot that fails to save leaves a gap.
func (s *SpoolFilePersister) Persist(_ context.Context, path string, data io.Reader) error {
	n := int(s.n.Add(1))
	capturedAt := s.now()
	if err := s.save(n, path, capturedAt, data); err != nil {
		s.logFailure(err)
		return nil
	}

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
	if err := s.writeNewFile(file, buf); err != nil {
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
	if err := s.appendManifestLine(runDir, line); err != nil {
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
	s.runDirOnce.Do(func() {
		if err := os.MkdirAll(s.dir, 0o755); err != nil { //nolint:forbidigo,gosec
			s.runDirErr = err
			return
		}
		s.runDir, s.runDirErr = os.MkdirTemp(s.dir, now.UTC().Format("20060102T150405Z")+"-") //nolint:forbidigo
		if s.runDirErr == nil {
			s.logger.Debugf("saving screenshots to %s", s.runDir)
		}
	})

	return s.runDir, s.runDirErr
}

func (s *SpoolFilePersister) writeNewFile(name string, data []byte) (err error) {
	f, err := s.openFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:forbidigo
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
		if err != nil {
			_ = os.Remove(name) //nolint:forbidigo
		}
	}()

	_, err = f.Write(data)
	return err
}

func (s *SpoolFilePersister) appendManifestLine(runDir string, line []byte) (err error) {
	s.manifestMu.Lock()
	defer s.manifestMu.Unlock()

	name := filepath.Join(runDir, spoolManifestName)
	f, err := s.openFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600) //nolint:forbidigo
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	if _, err = f.Write(append(line, '\n')); err != nil {
		// Drop a partly written line, so the next line doesn't join onto it.
		if terr := f.Truncate(info.Size()); terr != nil {
			return errors.Join(err, terr)
		}
		return err
	}

	return nil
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
