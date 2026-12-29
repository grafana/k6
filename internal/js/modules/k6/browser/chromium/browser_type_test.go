package chromium

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"path/filepath"
	"sort"
	"sync"
	"testing"

	"github.com/sirupsen/logrus"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/env"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/k6ext/k6test"

	k6lib "go.k6.io/k6/v2/lib"
	k6types "go.k6.io/k6/v2/lib/types"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBrowserTypeInitParsesEnvWithoutScenario locks in the connectOverCDP use
// case: a plain script has no options.browser, so init must parse browser
// options from the environment using only the fixed chromium type that
// ConnectOverCDP passes, without requiring scenario options.
func TestBrowserTypeInitParsesEnvWithoutScenario(t *testing.T) {
	t.Parallel()

	vu := k6test.NewVU(t)
	bt := NewBrowserType(vu)
	vu.ActivateVU()

	_, opts, _, err := bt.init(context.Background(), true, map[string]any{"type": "chromium"})
	require.NoError(t, err)
	require.NotNil(t, opts)
}

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestBrowserTypeInitIsolatesK6Logger verifies that K6_BROWSER_LOG,
// K6_BROWSER_DEBUG, and K6_BROWSER_LOG_CALLER only configure the browser
// logger and never mutate k6's shared VU logger (used by console.* and k6).
func TestBrowserTypeInitIsolatesK6Logger(t *testing.T) {
	t.Parallel()

	t.Run("K6_BROWSER_LOG=error preserves k6 info logging", func(t *testing.T) {
		t.Parallel()

		var out syncLogBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		parent.SetLevel(logrus.InfoLevel)

		vu := k6test.NewVU(t, env.ConstLookup(env.LogLevel, "error"))
		bt := NewBrowserType(vu)
		vu.ActivateVU()
		vu.StateField.Logger = parent

		_, _, logger, err := bt.init(context.Background(), true, map[string]any{"type": "chromium"})
		require.NoError(t, err)

		assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
		assert.Equal(t, logrus.ErrorLevel, logger.GetLevel())

		parent.WithField("source", "console").Info("Hello, World!")
		logger.Infof("Browser", "hidden browser info")
		logger.Errorf("Browser", "shown browser error")

		logged := out.String()
		assert.Contains(t, logged, "Hello, World!")
		assert.NotContains(t, logged, "hidden browser info")
		assert.Contains(t, logged, "shown browser error")
	})

	t.Run("K6_BROWSER_LOG=debug keeps k6 at info level", func(t *testing.T) {
		t.Parallel()

		var out syncLogBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		parent.SetLevel(logrus.InfoLevel)

		vu := k6test.NewVU(t, env.ConstLookup(env.LogLevel, "debug"))
		bt := NewBrowserType(vu)
		vu.ActivateVU()
		vu.StateField.Logger = parent

		_, _, logger, err := bt.init(context.Background(), true, map[string]any{"type": "chromium"})
		require.NoError(t, err)

		assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
		assert.True(t, logger.DebugMode())

		parent.WithField("source", "console").Debug("hidden console debug")
		logger.Debugf("Browser", "shown browser debug")

		logged := out.String()
		assert.NotContains(t, logged, "hidden console debug")
		assert.Contains(t, logged, "shown browser debug")
	})

	t.Run("K6_BROWSER_DEBUG=true keeps k6 at info level", func(t *testing.T) {
		t.Parallel()

		var out syncLogBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		parent.SetLevel(logrus.InfoLevel)

		vu := k6test.NewVU(t, env.ConstLookup(env.BrowserEnableDebugging, "true"))
		bt := NewBrowserType(vu)
		vu.ActivateVU()
		vu.StateField.Logger = parent

		_, _, logger, err := bt.init(context.Background(), false, map[string]any{"type": "chromium"})
		require.NoError(t, err)

		assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
		assert.True(t, logger.DebugMode())
	})

	t.Run("K6_BROWSER_LOG_CALLER preserves k6 formatter and ReportCaller", func(t *testing.T) {
		t.Parallel()

		var out syncLogBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		jsonFmt := &logrus.JSONFormatter{}
		parent.SetFormatter(jsonFmt)
		parent.SetReportCaller(false)

		vu := k6test.NewVU(t, env.ConstLookup(env.LogCaller, "true"))
		bt := NewBrowserType(vu)
		vu.ActivateVU()
		vu.StateField.Logger = parent

		_, _, logger, err := bt.init(context.Background(), true, map[string]any{"type": "chromium"})
		require.NoError(t, err)

		assert.Same(t, jsonFmt, parent.Formatter)
		assert.False(t, parent.ReportCaller)
		assert.True(t, logger.Logger.ReportCaller)
		assert.IsType(t, &logrus.TextFormatter{}, logger.Formatter)
	})

	t.Run("two init calls with different levels stay isolated", func(t *testing.T) {
		t.Parallel()

		var out syncLogBuffer
		parent := logrus.New()
		parent.SetOutput(&out)
		parent.SetLevel(logrus.InfoLevel)

		vuErr := k6test.NewVU(t, env.ConstLookup(env.LogLevel, "error"))
		btErr := NewBrowserType(vuErr)
		vuErr.ActivateVU()
		vuErr.StateField.Logger = parent

		vuDbg := k6test.NewVU(t, env.ConstLookup(env.LogLevel, "debug"))
		btDbg := NewBrowserType(vuDbg)
		vuDbg.ActivateVU()
		vuDbg.StateField.Logger = parent

		_, _, errLogger, err := btErr.init(context.Background(), true, map[string]any{"type": "chromium"})
		require.NoError(t, err)
		_, _, dbgLogger, err := btDbg.init(context.Background(), true, map[string]any{"type": "chromium"})
		require.NoError(t, err)

		assert.Equal(t, logrus.InfoLevel, parent.GetLevel())
		assert.Equal(t, logrus.ErrorLevel, errLogger.GetLevel())
		assert.Equal(t, logrus.DebugLevel, dbgLogger.GetLevel())
	})
}

// TestValidateWSEndpoint pins the fast-fail validation for connectOverCDP
// endpoints.
func TestValidateWSEndpoint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		endpoint string
		wantErr  string // substring; empty means the endpoint must be accepted
	}{
		{"valid ws", "ws://localhost:9222", ""},
		{"valid wss with path", "wss://example.com/devtools/browser/abc", ""},
		{"empty", "", "cannot be empty"},
		{"blank", "   ", "cannot be empty"},
		{"wrong scheme", "http://localhost:9222", "scheme must be ws or wss"},
		{"missing scheme", "localhost:9222", "scheme must be ws or wss"},
		{"no host with path", "ws:///devtools/browser/id", "host is missing"},
		{"opaque no host", "ws:localhost:9222", "host is missing"},
		{"port only no host", "ws://:9222", "host is missing"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateWSEndpoint(tc.endpoint)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestBrowserTypePrepareFlags(t *testing.T) {
	t.Parallel()

	// to be used by the tests below
	host, err := k6types.NewHost(net.ParseIP("127.0.0.1"), "8000")
	require.NoError(t, err, "failed to set up test host")
	hosts, err := k6types.NewHosts(map[string]k6types.Host{
		"test.k6.io":         *host,
		"httpbin.test.k6.io": *host,
	})
	require.NoError(t, err, "failed to set up test hosts")

	testCases := []struct {
		flag                      string
		changeOpts                *common.BrowserOptions
		changeK6Opts              *k6lib.Options
		expInitVal, expChangedVal any
		post                      func(t *testing.T, flags map[string]any)
	}{
		{
			flag:       "hide-scrollbars",
			changeOpts: &common.BrowserOptions{IgnoreDefaultArgs: []string{"hide-scrollbars"}, Headless: true},
		},
		{
			flag:          "hide-scrollbars",
			changeOpts:    &common.BrowserOptions{Headless: true},
			expChangedVal: true,
		},
		{
			flag:          "browser-arg",
			expInitVal:    nil,
			changeOpts:    &common.BrowserOptions{Args: []string{"browser-arg=value"}},
			expChangedVal: "value",
		},
		{
			flag:          "browser-arg-flag",
			expInitVal:    nil,
			changeOpts:    &common.BrowserOptions{Args: []string{"browser-arg-flag"}},
			expChangedVal: "",
		},
		{
			flag:       "browser-arg-trim-double-quote",
			expInitVal: nil,
			changeOpts: &common.BrowserOptions{Args: []string{
				`   browser-arg-trim-double-quote =  "value  "  `,
			}},
			expChangedVal: "value  ",
		},
		{
			flag:       "browser-arg-trim-single-quote",
			expInitVal: nil,
			changeOpts: &common.BrowserOptions{Args: []string{
				`   browser-arg-trim-single-quote=' value '`,
			}},
			expChangedVal: " value ",
		},
		{
			flag:       "browser-args",
			expInitVal: nil,
			changeOpts: &common.BrowserOptions{Args: []string{
				"browser-arg1='value1", "browser-arg2=''value2''", "browser-flag",
			}},
			post: func(t *testing.T, flags map[string]any) {
				t.Helper()

				assert.Equal(t, "'value1", flags["browser-arg1"])
				assert.Equal(t, "'value2'", flags["browser-arg2"])
				assert.Equal(t, "", flags["browser-flag"])
			},
		},
		{
			flag:       "host-resolver-rules",
			expInitVal: nil,
			changeOpts: &common.BrowserOptions{Args: []string{
				`host-resolver-rules="MAP * www.example.com, EXCLUDE *.youtube.*"`,
			}},
			changeK6Opts: &k6lib.Options{
				Hosts: k6types.NullHosts{Trie: hosts, Valid: true},
			},
			expChangedVal: "MAP * www.example.com, EXCLUDE *.youtube.*," +
				"MAP httpbin.test.k6.io 127.0.0.1:8000,MAP test.k6.io 127.0.0.1:8000",
		},
		{
			flag:          "host-resolver-rules",
			expInitVal:    nil,
			changeOpts:    &common.BrowserOptions{},
			changeK6Opts:  &k6lib.Options{},
			expChangedVal: nil,
		},
		{
			flag:          "headless",
			expInitVal:    false,
			changeOpts:    &common.BrowserOptions{Headless: true},
			expChangedVal: true,
			post: func(t *testing.T, flags map[string]any) {
				t.Helper()

				extraFlags := []string{"hide-scrollbars", "mute-audio", "blink-settings"}
				for _, f := range extraFlags {
					assert.Contains(t, flags, f)
				}
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.flag, func(t *testing.T) {
			t.Parallel()

			flags, err := prepareFlags(&common.BrowserOptions{}, nil)
			require.NoError(t, err, "failed to prepare flags")

			if tc.expInitVal != nil {
				require.Contains(t, flags, tc.flag)
				assert.Equal(t, tc.expInitVal, flags[tc.flag])
			} else {
				require.NotContains(t, flags, tc.flag)
			}

			if tc.changeOpts != nil || tc.changeK6Opts != nil {
				flags, err = prepareFlags(tc.changeOpts, tc.changeK6Opts)
				require.NoError(t, err, "failed to prepare flags")
				if tc.expChangedVal != nil {
					assert.Equal(t, tc.expChangedVal, flags[tc.flag])
				} else {
					assert.NotContains(t, flags, tc.flag)
				}
			}

			if tc.post != nil {
				tc.post(t, flags)
			}
		})
	}
}

func TestExecutablePath(t *testing.T) {
	t.Parallel()

	// we pick a random file name to look for in our tests
	// this doesn't matter as long as it's in the paths we look for
	// in ExecutablePath function.
	const chromiumExecutable = "google-chrome"

	userProvidedPath := filepath.Join("path", "to", "chromium")

	fileNotExists := func(file string) (string, error) {
		return "", fs.ErrNotExist
	}

	tests := map[string]struct {
		userProvidedPath string                            // user provided path
		lookPath         func(file string) (string, error) // determines if a file exists
		userProfile      env.LookupFunc                    // user profile folder lookup

		wantPath string
		wantErr  error
	}{
		"without_chromium": {
			userProvidedPath: "",
			lookPath:         fileNotExists,
			userProfile:      env.EmptyLookup,
			wantPath:         "",
			wantErr:          ErrChromeNotInstalled,
		},
		"with_chromium": {
			userProvidedPath: "",
			lookPath: func(file string) (string, error) {
				if file == chromiumExecutable {
					return "", nil
				}
				return "", fs.ErrNotExist
			},
			userProfile: env.EmptyLookup,
			wantPath:    chromiumExecutable,
			wantErr:     nil,
		},
		"without_chromium_in_user_path": {
			userProvidedPath: userProvidedPath,
			lookPath:         fileNotExists,
			userProfile:      env.EmptyLookup,
			wantPath:         "",
			wantErr:          ErrChromeNotFoundAtPath,
		},
		"with_chromium_in_user_path": {
			userProvidedPath: userProvidedPath,
			lookPath: func(file string) (string, error) {
				if file == userProvidedPath {
					return "", nil
				}
				return "", fs.ErrNotExist
			},
			userProfile: env.EmptyLookup,
			wantPath:    userProvidedPath,
			wantErr:     nil,
		},
		"without_chromium_in_user_profile": {
			userProvidedPath: "",
			lookPath:         fileNotExists,
			userProfile:      env.ConstLookup("USERPROFILE", `home`),
			wantPath:         "",
			wantErr:          ErrChromeNotInstalled,
		},
		"with_chromium_in_user_profile": {
			userProvidedPath: "",
			lookPath: func(file string) (string, error) { // we look chrome.exe in the user profile
				if file == filepath.Join("home", `AppData\Local\Google\Chrome\Application\chrome.exe`) {
					return "", nil
				}
				return "", fs.ErrNotExist
			},
			userProfile: env.ConstLookup("USERPROFILE", `home`),
			wantPath:    filepath.Join("home", `AppData\Local\Google\Chrome\Application\chrome.exe`),
			wantErr:     nil,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			path, err := executablePath(tt.userProvidedPath, tt.userProfile, tt.lookPath)

			assert.Equal(t, tt.wantPath, path)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestParseArgs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		flags map[string]any
		want  []string
	}{
		{
			name: "string_flag_with_value",
			flags: map[string]any{
				"flag1": "value1",
				"flag2": "value2",
			},
			want: []string{
				"--flag1=value1",
				"--flag2=value2",
				"--remote-debugging-port=0",
			},
		},
		{
			name: "string_flag_with_empty_value",
			flags: map[string]any{
				"flag1": "",
				"flag2": "value2",
			},
			want: []string{
				"--flag1",
				"--flag2=value2",
				"--remote-debugging-port=0",
			},
		},
		{
			name: "bool_flag_true",
			flags: map[string]any{
				"flag1": true,
				"flag2": true,
			},
			want: []string{
				"--flag1",
				"--flag2",
				"--remote-debugging-port=0",
			},
		},
		{
			name: "bool_flag_false",
			flags: map[string]any{
				"flag1": false,
				"flag2": true,
			},
			want: []string{
				"--flag2",
				"--remote-debugging-port=0",
			},
		},
		{
			name: "invalid_flag_type",
			flags: map[string]any{
				"flag1": 123,
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseArgs(tt.flags)

			if tt.want == nil {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			sort.StringSlice(tt.want).Sort()
			sort.StringSlice(got).Sort()
			assert.Equal(t, tt.want, got)
		})
	}
}
