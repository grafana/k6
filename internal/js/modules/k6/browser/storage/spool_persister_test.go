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

func TestSpoolFilePersister_DirIsFile(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "screenshots")
	require.NoError(t, os.WriteFile(dir, nil, 0o600)) //nolint:forbidigo

	logger, hook := newTestLogger()
	p := NewSpoolFilePersister(dir, logger)

	err := p.Persist(context.Background(), "a.png", strings.NewReader(testPNG))
	require.NoError(t, err, "a failed save must not fail the screenshot")

	assert.Empty(t, messagesAt(hook, logrus.InfoLevel), "no marker for a screenshot that wasn't saved")
	assert.Empty(t, messagesAt(hook, logrus.ErrorLevel))
	warnings := messagesAt(hook, logrus.WarnLevel)
	require.Len(t, warnings, 1)
	assert.Contains(t, warnings[0], "K6_BROWSER_SCREENSHOTS_DIR")
	assert.Contains(t, warnings[0], "set it to a directory")
}

func TestSpoolFilePersister_UnknownFormat(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	logger, hook := newTestLogger()
	p := NewSpoolFilePersister(dir, logger)

	err := p.Persist(context.Background(), "a.png", strings.NewReader("not an image"))
	require.NoError(t, err, "a failed save must not fail the screenshot")

	assert.Empty(t, messagesAt(hook, logrus.InfoLevel))
	assert.Empty(t, messagesAt(hook, logrus.WarnLevel))
	errs := messagesAt(hook, logrus.ErrorLevel)
	require.Len(t, errs, 1)
	assert.Contains(t, errs[0], "internal error saving screenshot")
	assert.Contains(t, errs[0], "please report this")

	// Nothing is listed for a screenshot that wasn't saved.
	entries, err := os.ReadDir(dir) //nolint:forbidigo
	require.NoError(t, err)
	for _, e := range entries {
		assert.Empty(t, readManifest(t, filepath.Join(dir, e.Name())))
	}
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
