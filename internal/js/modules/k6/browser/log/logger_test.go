package log

import (
	"bytes"
	"sync"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingHook struct {
	mu      sync.Mutex
	levels  []logrus.Level
	entries []logrus.Entry
}

func (h *recordingHook) Levels() []logrus.Level {
	return h.levels
}

func (h *recordingHook) Fire(e *logrus.Entry) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, *e)
	return nil
}

func (h *recordingHook) snapshot() []logrus.Entry {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]logrus.Entry, len(h.entries))
	copy(out, h.entries)
	return out
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestLoggerSetLevelDoesNotMutateParent(t *testing.T) {
	t.Parallel()

	t.Run("error level suppresses browser info but preserves parent info", func(t *testing.T) {
		t.Parallel()

		var out syncBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		parent.SetLevel(logrus.InfoLevel)

		browserLog := New(parent, "iter-1")
		require.NoError(t, browserLog.SetLevel("error"))

		assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
		assert.Equal(t, logrus.ErrorLevel, browserLog.GetLevel())
		assert.False(t, browserLog.DebugMode())

		parent.WithField("source", "console").Info("from console")
		browserLog.Infof("Browser", "suppressed info")
		browserLog.Warnf("Browser", "suppressed warn")
		browserLog.Errorf("Browser", "visible error")

		logged := out.String()
		assert.Contains(t, logged, "from console")
		assert.NotContains(t, logged, "suppressed info")
		assert.NotContains(t, logged, "suppressed warn")
		assert.Contains(t, logged, "visible error")
	})

	t.Run("debug level enables browser debug without enabling parent debug", func(t *testing.T) {
		t.Parallel()

		var out syncBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		parent.SetLevel(logrus.InfoLevel)

		browserLog := New(parent, "iter-2")
		require.NoError(t, browserLog.SetLevel("debug"))

		assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
		assert.Equal(t, logrus.DebugLevel, browserLog.GetLevel())
		assert.True(t, browserLog.DebugMode())

		parent.WithField("source", "console").Debug("suppressed console debug")
		browserLog.Debugf("Browser", "visible browser debug")

		logged := out.String()
		assert.NotContains(t, logged, "suppressed console debug")
		assert.Contains(t, logged, "visible browser debug")
		assert.Contains(t, logged, "iteration_id=iter-2")
	})

	t.Run("error level omits iteration_id even when parent is debug", func(t *testing.T) {
		t.Parallel()

		hook := &recordingHook{levels: logrus.AllLevels}
		parent := logrus.New()
		var out syncBuffer
		parent.SetOutput(&out)
		parent.SetLevel(logrus.DebugLevel)
		parent.AddHook(hook)

		browserLog := New(parent, "iter-3")
		require.NoError(t, browserLog.SetLevel("error"))

		assert.Equal(t, logrus.DebugLevel, parent.GetLevel())
		assert.False(t, browserLog.DebugMode())

		browserLog.Errorf("Browser", "boom")

		entries := hook.snapshot()
		require.Len(t, entries, 1)
		assert.NotContains(t, entries[0].Data, "iteration_id")
	})

	t.Run("invalid level returns error and leaves both levels unchanged", func(t *testing.T) {
		t.Parallel()

		parent := logrus.New()
		parent.SetLevel(logrus.WarnLevel)

		browserLog := New(parent, "")
		err := browserLog.SetLevel("not-a-level")
		require.Error(t, err)
		assert.Equal(t, logrus.WarnLevel, parent.GetLevel())
		assert.Equal(t, logrus.WarnLevel, browserLog.GetLevel())
	})
}

func TestLoggerReportCallerDoesNotMutateParent(t *testing.T) {
	t.Parallel()

	var out syncBuffer
	parent := logrus.New()
	parent.SetOutput(&out)
	jsonFmt := &logrus.JSONFormatter{}
	parent.SetFormatter(jsonFmt)
	parent.SetReportCaller(false)

	browserLog := New(parent, "")
	browserLog.ReportCaller()

	assert.Same(t, jsonFmt, parent.Formatter)
	assert.False(t, parent.ReportCaller)
	assert.True(t, browserLog.Logger.ReportCaller)
	assert.IsType(t, &logrus.TextFormatter{}, browserLog.Formatter)
}

func TestLoggerHooksAreIsolatedAfterNew(t *testing.T) {
	t.Parallel()

	var out syncBuffer
	preHook := &recordingHook{levels: logrus.AllLevels}
	parent := logrus.New()
	parent.SetOutput(&out)
	parent.SetLevel(logrus.InfoLevel)
	parent.AddHook(preHook)

	browserLog := New(parent, "")
	postParentHook := &recordingHook{levels: logrus.AllLevels}
	parent.AddHook(postParentHook)

	browserOnlyHook := &recordingHook{levels: logrus.AllLevels}
	browserLog.AddHook(browserOnlyHook)

	browserLog.Infof("Browser", "hello browser")
	parent.Info("hello parent")

	assert.Len(t, preHook.snapshot(), 2)
	assert.Len(t, postParentHook.snapshot(), 1)
	assert.Equal(t, "hello parent", postParentHook.snapshot()[0].Message)
	assert.Len(t, browserOnlyHook.snapshot(), 1)
	assert.Equal(t, "hello browser", browserOnlyHook.snapshot()[0].Message)
}

func TestLoggerFallbackOnNilOrInvalidParent(t *testing.T) {
	t.Parallel()

	t.Run("nil parent", func(t *testing.T) {
		t.Parallel()

		l := New(nil, "")
		require.NotNil(t, l)
		require.NoError(t, l.SetLevel("debug"))
		assert.Equal(t, logrus.DebugLevel, l.GetLevel())
	})

	t.Run("non-logger FieldLogger parent", func(t *testing.T) {
		t.Parallel()

		var out syncBuffer
		base := logrus.New()
		base.SetOutput(&out)
		entry := base.WithField("k", "v")

		l := New(entry, "")
		require.NotNil(t, l)
		require.NoError(t, l.SetLevel("error"))
		assert.Equal(t, logrus.InfoLevel, base.GetLevel())
		assert.Equal(t, logrus.ErrorLevel, l.GetLevel())
	})
}

func TestLoggerConcurrentIndependentConfigs(t *testing.T) {
	t.Parallel()

	var out syncBuffer
	parent := logrus.New()
	parent.SetOutput(&out)
	parent.SetLevel(logrus.InfoLevel)
	parent.SetFormatter(&logrus.JSONFormatter{})

	var wg sync.WaitGroup
	for _, lvl := range []string{"error", "warn", "info", "debug", "trace"} {
		wg.Go(func() {
			bl := New(parent, lvl)
			require.NoError(t, bl.SetLevel(lvl))
			require.NoError(t, bl.SetCategoryFilter("Browser|Page"))
			bl.ReportCaller()
			for range 20 {
				bl.Debugf("Browser", "d-%s", lvl)
				bl.Infof("Page", "i-%s", lvl)
				bl.Errorf("Browser", "e-%s", lvl)
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			parent.WithField("source", "console").Info("console msg")
		}
	})
	wg.Wait()

	assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
	assert.False(t, parent.ReportCaller)
	assert.IsType(t, &logrus.JSONFormatter{}, parent.Formatter)
}
