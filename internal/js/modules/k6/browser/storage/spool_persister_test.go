package storage

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testPNG  = "\x89PNG\r\n\x1a\nimage-data"
	testJPEG = "\xff\xd8\xff\xe0image-data"
)

func TestSpoolFilePersister(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	logger, hook := newTestLogger()
	capturedAt := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)

	p := NewSpoolFilePersister(dir, logger)
	p.now = func() time.Time { return capturedAt }

	// Same path twice: each call must still get its own file and number.
	require.NoError(t, p.Persist(context.Background(), "shots/login.png", strings.NewReader(testPNG)))
	require.NoError(t, p.Persist(context.Background(), "shots/login.png", strings.NewReader(testJPEG)))

	runDir := onlyRunDir(t, dir)

	got1, err := os.ReadFile(filepath.Join(runDir, "1.png")) //nolint:forbidigo
	require.NoError(t, err)
	assert.Equal(t, testPNG, string(got1))
	got2, err := os.ReadFile(filepath.Join(runDir, "2.jpg")) //nolint:forbidigo
	require.NoError(t, err)
	assert.Equal(t, testJPEG, string(got2))

	assert.NoFileExists(t, filepath.Join(dir, "shots", "login.png"), "the script's path must not be written to")

	assert.Equal(t, []spoolManifestEntry{
		{N: 1, File: "1.png", Path: "shots/login.png", CapturedAt: capturedAt, Size: len(testPNG), Format: "png"},
		{N: 2, File: "2.jpg", Path: "shots/login.png", CapturedAt: capturedAt, Size: len(testJPEG), Format: "jpeg"},
	}, readManifest(t, runDir))

	assert.Equal(t, []string{"screenshot:1", "screenshot:2"}, messagesAt(hook, logrus.InfoLevel))
}

func TestSpoolFilePersister_NoScreenshots(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "screenshots")
	logger, _ := newTestLogger()

	_ = NewSpoolFilePersister(dir, logger)

	assert.NoDirExists(t, dir, "no folder is created until a screenshot is taken")
}

func TestSpoolFilePersister_SeparateRunFolders(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for range 2 {
		logger, _ := newTestLogger()
		p := NewSpoolFilePersister(dir, logger)
		require.NoError(t, p.Persist(context.Background(), "a.png", strings.NewReader(testPNG)))
	}

	entries, err := os.ReadDir(dir) //nolint:forbidigo
	require.NoError(t, err)
	require.Len(t, entries, 2)
	for _, e := range entries {
		assert.True(t, e.IsDir())
		assert.Len(t, readManifest(t, filepath.Join(dir, e.Name())), 1)
	}
}

func TestSpoolFilePersister_ConcurrentPersist(t *testing.T) {
	t.Parallel()

	const calls = 20

	dir := t.TempDir()
	logger, hook := newTestLogger()
	p := NewSpoolFilePersister(dir, logger)

	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			assert.NoError(t, p.Persist(
				context.Background(), fmt.Sprintf("%d.png", i), strings.NewReader(testPNG),
			))
		})
	}
	wg.Wait()

	runDir := onlyRunDir(t, dir)
	entries := readManifest(t, runDir)
	require.Len(t, entries, calls)

	seen := make(map[int]bool, calls)
	for _, e := range entries {
		seen[e.N] = true
		assert.FileExists(t, filepath.Join(runDir, e.File))
	}
	for n := 1; n <= calls; n++ {
		assert.True(t, seen[n], "missing number %d", n)
	}
	assert.Len(t, messagesAt(hook, logrus.InfoLevel), calls)
}

func TestSpoolFilePersister_SaveFails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		dirIsFile bool
		data      string
		wantLevel logrus.Level
		wantMsgs  []string
	}{
		{
			name:      "dir_is_a_file",
			dirIsFile: true,
			data:      testPNG,
			wantLevel: logrus.WarnLevel,
			wantMsgs:  []string{"K6_BROWSER_SCREENSHOTS_DIR", "set it to a directory"},
		},
		{
			name:      "unknown_format",
			data:      "not an image",
			wantLevel: logrus.ErrorLevel,
			wantMsgs:  []string{"internal error saving screenshot", "please report this"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := filepath.Join(t.TempDir(), "screenshots")
			if tt.dirIsFile {
				require.NoError(t, os.WriteFile(dir, nil, 0o600)) //nolint:forbidigo
			}

			logger, hook := newTestLogger()
			p := NewSpoolFilePersister(dir, logger)

			err := p.Persist(context.Background(), "a.png", strings.NewReader(tt.data))
			require.NoError(t, err, "a failed save must not fail the screenshot")

			for _, level := range []logrus.Level{logrus.InfoLevel, logrus.WarnLevel, logrus.ErrorLevel} {
				msgs := messagesAt(hook, level)
				if level != tt.wantLevel {
					assert.Empty(t, msgs, "unexpected %s logs; no marker is logged for a screenshot that wasn't saved", level)
					continue
				}
				require.Len(t, msgs, 1)
				for _, want := range tt.wantMsgs {
					assert.Contains(t, msgs[0], want)
				}
			}

			if !tt.dirIsFile {
				assert.NoDirExists(t, dir, "nothing is written for a screenshot that wasn't saved")
			}
		})
	}
}

func TestSpoolFilePersister_GapAfterFailedSave(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	logger, hook := newTestLogger()
	p := NewSpoolFilePersister(dir, logger)

	require.NoError(t, p.Persist(context.Background(), "a.png", strings.NewReader("not an image")))
	require.NoError(t, p.Persist(context.Background(), "b.png", strings.NewReader(testPNG)))

	entries := readManifest(t, onlyRunDir(t, dir))
	require.Len(t, entries, 1)
	assert.Equal(t, 2, entries[0].N, "a failed save still uses up its number")
	assert.Equal(t, "2.png", entries[0].File)
	assert.Equal(t, []string{"screenshot:2"}, messagesAt(hook, logrus.InfoLevel))
}

func TestSpoolFilePersister_RunFolderNotRetried(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "screenshots")
	require.NoError(t, os.WriteFile(dir, nil, 0o600)) //nolint:forbidigo
	logger, hook := newTestLogger()
	p := NewSpoolFilePersister(dir, logger)

	require.NoError(t, p.Persist(context.Background(), "a.png", strings.NewReader(testPNG)))
	require.NoError(t, os.Remove(dir)) //nolint:forbidigo
	require.NoError(t, p.Persist(context.Background(), "b.png", strings.NewReader(testPNG)))

	assert.NoFileExists(t, dir)
	assert.NoDirExists(t, dir)
	assert.Len(t, messagesAt(hook, logrus.WarnLevel), 2)
	assert.Empty(t, messagesAt(hook, logrus.InfoLevel))
}

func TestSpoolFilePersister_PartialWrite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		failOn string
	}{
		{name: "image", failOn: "1.png"},
		{name: "manifest", failOn: spoolManifestName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			logger, hook := newTestLogger()
			p := NewSpoolFilePersister(dir, logger)
			p.openFile = failFirstWriteTo(tt.failOn)

			require.NoError(t, p.Persist(context.Background(), "a.png", strings.NewReader(testPNG)))
			require.NoError(t, p.Persist(context.Background(), "b.png", strings.NewReader(testPNG)))

			runDir := onlyRunDir(t, dir)
			assert.ElementsMatch(t, []string{"2.png", spoolManifestName}, fileNames(t, runDir))
			entries := readManifest(t, runDir)
			require.Len(t, entries, 1)
			assert.Equal(t, 2, entries[0].N)
			assert.Len(t, messagesAt(hook, logrus.WarnLevel), 1)
		})
	}
}

// failFirstWriteTo opens files like os.OpenFile, but the first write to a
// file named base writes half of the data and then fails as if the disk
// were full.
func failFirstWriteTo(base string) func(string, int, fs.FileMode) (spoolFile, error) {
	var failed atomic.Bool
	return func(name string, flag int, perm fs.FileMode) (spoolFile, error) {
		f, err := os.OpenFile(name, flag, perm) //nolint:forbidigo
		if err != nil {
			return nil, err
		}
		if filepath.Base(name) != base || !failed.CompareAndSwap(false, true) {
			return f, nil
		}
		return &partialWriteFile{spoolFile: f}, nil
	}
}

type partialWriteFile struct {
	spoolFile
}

func (f *partialWriteFile) Write(p []byte) (int, error) {
	n, err := f.spoolFile.Write(p[:len(p)/2])
	if err != nil {
		return n, err
	}
	return n, syscall.ENOSPC
}

func fileNames(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir) //nolint:forbidigo
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func newTestLogger() (logrus.FieldLogger, *logtest.Hook) {
	return logtest.NewNullLogger()
}

func messagesAt(hook *logtest.Hook, level logrus.Level) []string {
	var msgs []string
	for _, e := range hook.AllEntries() {
		if e.Level == level {
			msgs = append(msgs, e.Message)
		}
	}
	return msgs
}

func onlyRunDir(t *testing.T, dir string) string {
	t.Helper()

	entries, err := os.ReadDir(dir) //nolint:forbidigo
	require.NoError(t, err)
	require.Len(t, entries, 1, "expected exactly one run folder")
	require.True(t, entries[0].IsDir())

	return filepath.Join(dir, entries[0].Name())
}

func readManifest(t *testing.T, runDir string) []spoolManifestEntry {
	t.Helper()

	f, err := os.Open(filepath.Join(runDir, spoolManifestName)) //nolint:forbidigo
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	defer f.Close() //nolint:errcheck

	var entries []spoolManifestEntry
	s := bufio.NewScanner(f)
	for s.Scan() {
		var e spoolManifestEntry
		require.NoError(t, json.Unmarshal(s.Bytes(), &e))
		entries = append(entries, e)
	}
	require.NoError(t, s.Err())

	return entries
}
