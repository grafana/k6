package common

import (
	"context"
	"io"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockCommand struct {
	*command
	cancelFn context.CancelFunc
}

type mockReader struct {
	lines []string
	hook  func()
	err   error
}

func (r *mockReader) Read(p []byte) (n int, err error) {
	if r.hook != nil {
		// Allow some time for the read to be processed
		time.AfterFunc(100*time.Millisecond, r.hook)
		r.hook = nil // Ensure the hook only runs once
	}
	if len(r.lines) == 0 {
		return 0, io.EOF
	}
	n = copy(p, []byte(r.lines[0]+"\n"))
	r.lines = r.lines[1:]

	return n, r.err
}

func TestParseDevToolsURL(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name     string
		stderr   []string
		readErr  error
		readHook func(c *mockCommand)
		assert   func(t *testing.T, wsURL string, err error)
	}{
		{
			name: "ok/no_error",
			stderr: []string{
				`DevTools listening on ws://127.0.0.1:41315/devtools/browser/d1d3f8eb-b362-4f12-9370-bd25778d0da7`,
			},
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Equal(t, "ws://127.0.0.1:41315/devtools/browser/d1d3f8eb-b362-4f12-9370-bd25778d0da7", wsURL)
			},
		},
		{
			name: "ok/non-fatal_error",
			stderr: []string{
				`[23400:23418:1028/115455.877614:ERROR:bus.cc(399)] Failed to ` +
					`connect to the bus: Could not parse server address: ` +
					`Unknown address type (examples of valid types are "tcp" ` +
					`and on UNIX "unix")`,
				"",
				`DevTools listening on ws://127.0.0.1:41315/devtools/browser/d1d3f8eb-b362-4f12-9370-bd25778d0da7`,
			},
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Equal(t, "ws://127.0.0.1:41315/devtools/browser/d1d3f8eb-b362-4f12-9370-bd25778d0da7", wsURL)
			},
		},
		{
			name: "err/fatal-eof",
			stderr: []string{
				`[6497:6497:1013/103521.932979:ERROR:ozone_platform_x11` +
					`.cc(247)] Missing X server or $DISPLAY` + "\n",
			},
			readErr: io.ErrUnexpectedEOF,
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.Empty(t, wsURL)
				assert.EqualError(t, err, "Missing X server or $DISPLAY")
			},
		},
		{
			name:    "err/fatal-eof-no_stderr",
			stderr:  []string{""},
			readErr: io.ErrUnexpectedEOF,
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.Empty(t, wsURL)
				assert.EqualError(t, err, "unexpected EOF")
			},
		},
		{
			// Ensure any error found on stderr is returned first.
			name: "err/fatal-premature_cmd_done-stderr",
			stderr: []string{
				`[6497:6497:1013/103521.932979:ERROR:ozone_platform_x11` +
					`.cc(247)] Missing X server or $DISPLAY` + "\n",
			},
			readHook: func(c *mockCommand) { close(c.done) },
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.Empty(t, wsURL)
				assert.EqualError(t, err, "Missing X server or $DISPLAY")
			},
		},
		{
			// If there's no error on stderr, return a generic error.
			name:     "err/fatal-premature_cmd_done-no_stderr",
			stderr:   []string{""},
			readHook: func(c *mockCommand) { close(c.done) },
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.Empty(t, wsURL)
				assert.EqualError(t, err, "browser process ended unexpectedly")
			},
		},
		{
			name: "err/fatal-premature_ctx_cancel-stderr",
			stderr: []string{
				`[6497:6497:1013/103521.932979:ERROR:ozone_platform_x11` +
					`.cc(247)] Missing X server or $DISPLAY` + "\n",
			},
			readHook: func(c *mockCommand) { c.cancelFn() },
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.Empty(t, wsURL)
				assert.EqualError(t, err, "Missing X server or $DISPLAY")
			},
		},
		{
			name:     "err/fatal-premature_ctx_cancel-no_stderr",
			stderr:   []string{""},
			readHook: func(c *mockCommand) { c.cancelFn() },
			assert: func(t *testing.T, wsURL string, err error) {
				t.Helper()
				require.Empty(t, wsURL)
				assert.EqualError(t, err, "context canceled")
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)

			var cmd *mockCommand
			mr := mockReader{lines: tc.stderr, err: tc.readErr}
			if tc.readHook != nil {
				mr.hook = func() { tc.readHook(cmd) }
			}
			cmd = &mockCommand{&command{done: make(chan struct{}), stderr: &mr}, cancel}

			timeout := time.Second
			timer := time.NewTimer(timeout)
			t.Cleanup(func() { _ = timer.Stop() })

			var (
				done  = make(chan struct{})
				wsURL string
				err   error
			)

			go func() {
				wsURL, err = parseDevToolsURL(ctx, *cmd.command)
				close(done)
			}()

			select {
			case <-done:
				tc.assert(t, wsURL, err)
			case <-timer.C:
				t.Errorf("test timed out after %s", timeout)
			}
		})
	}
}

func TestPrepareBrowserEnv(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	defaultConfig := filepath.Join(dataDir, ".config")
	defaultCache := filepath.Join(dataDir, ".cache")

	relDir := "relative-browser-data"
	absRelDir, err := filepath.Abs(relDir)
	require.NoError(t, err)
	absRelConfig := filepath.Join(absRelDir, ".config")
	absRelCache := filepath.Join(absRelDir, ".cache")

	testCases := []struct {
		name     string
		baseEnv  []string
		dataDir  string
		wantEnv  []string
		wantDirs []string
	}{
		{
			name:    "unset_both",
			baseEnv: []string{"PATH=/usr/bin", "HOME=/home/k6"},
			dataDir: dataDir,
			wantEnv: []string{
				"PATH=/usr/bin",
				"HOME=/home/k6",
				xdgConfigHomeEnv + "=" + defaultConfig,
				xdgCacheHomeEnv + "=" + defaultCache,
			},
			wantDirs: []string{defaultConfig, defaultCache},
		},
		{
			name:    "preserves_existing_values",
			baseEnv: []string{"XDG_CONFIG_HOME=/custom/config", "XDG_CACHE_HOME=/custom/cache"},
			dataDir: dataDir,
			wantEnv: []string{"XDG_CONFIG_HOME=/custom/config", "XDG_CACHE_HOME=/custom/cache"},
		},
		{
			name:    "preserves_config_defaults_cache",
			baseEnv: []string{"XDG_CONFIG_HOME=/custom/config"},
			dataDir: dataDir,
			wantEnv: []string{
				"XDG_CONFIG_HOME=/custom/config",
				xdgCacheHomeEnv + "=" + defaultCache,
			},
			wantDirs: []string{defaultCache},
		},
		{
			name:    "preserves_cache_defaults_config",
			baseEnv: []string{"XDG_CACHE_HOME=/custom/cache"},
			dataDir: dataDir,
			wantEnv: []string{
				"XDG_CACHE_HOME=/custom/cache",
				xdgConfigHomeEnv + "=" + defaultConfig,
			},
			wantDirs: []string{defaultConfig},
		},
		{
			name:    "replaces_empty_values",
			baseEnv: []string{"XDG_CONFIG_HOME=", "XDG_CACHE_HOME="},
			dataDir: dataDir,
			wantEnv: []string{
				xdgConfigHomeEnv + "=" + defaultConfig,
				xdgCacheHomeEnv + "=" + defaultCache,
			},
			wantDirs: []string{defaultConfig, defaultCache},
		},
		{
			name: "duplicate_entries_last_wins",
			baseEnv: []string{
				"XDG_CONFIG_HOME=",
				"XDG_CONFIG_HOME=/custom/config",
				"XDG_CACHE_HOME=/old",
				"XDG_CACHE_HOME=",
			},
			dataDir: dataDir,
			wantEnv: []string{
				"XDG_CONFIG_HOME=",
				"XDG_CONFIG_HOME=/custom/config",
				"XDG_CACHE_HOME=/old",
				xdgCacheHomeEnv + "=" + defaultCache,
			},
			wantDirs: []string{defaultCache},
		},
		{
			name:    "empty_data_dir_noop",
			baseEnv: []string{"HOME=/home/k6"},
			dataDir: "",
			wantEnv: []string{"HOME=/home/k6"},
		},
		{
			name:    "relative_data_dir_resolved_to_abs",
			baseEnv: []string{"HOME=/home/k6"},
			dataDir: relDir,
			wantEnv: []string{
				"HOME=/home/k6",
				xdgConfigHomeEnv + "=" + absRelConfig,
				xdgCacheHomeEnv + "=" + absRelCache,
			},
			wantDirs: []string{absRelConfig, absRelCache},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			origBase := slices.Clone(tc.baseEnv)
			gotEnv, gotDirs := prepareBrowserEnv(tc.baseEnv, tc.dataDir)

			assert.Equal(t, tc.wantEnv, gotEnv)
			if len(tc.wantDirs) == 0 {
				assert.Empty(t, gotDirs)
			} else {
				assert.Equal(t, tc.wantDirs, gotDirs)
			}
			assert.Equal(t, origBase, tc.baseEnv, "baseEnv must not be mutated")
		})
	}
}
