package browser

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/grafana/sobek"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"

	k6common "go.k6.io/k6/v2/js/common"
	k6modulestest "go.k6.io/k6/v2/js/modulestest"
	k6lib "go.k6.io/k6/v2/lib"
	k6metrics "go.k6.io/k6/v2/metrics"
)

// customMappings is a list of custom mappings for our module API.
// Some of them are wildcards, such as query to $ mapping; and
// others are for publicly accessible fields, such as mapping
// of page.keyboard to Page.getKeyboard.
func customMappings() map[string]string {
	return map[string]string{
		// wildcards
		"pageAPI.query":             "$",
		"pageAPI.queryAll":          "$$",
		"frameAPI.query":            "$",
		"frameAPI.queryAll":         "$$",
		"elementHandleAPI.query":    "$",
		"elementHandleAPI.queryAll": "$$",
		// getters
		"pageAPI.getKeyboard":    "keyboard",
		"pageAPI.getMouse":       "mouse",
		"pageAPI.getTouchscreen": "touchscreen",
		// internal methods
		"elementHandleAPI.objectID":    "",
		"frameAPI.id":                  "",
		"frameAPI.loaderID":            "",
		"JSHandleAPI.objectID":         "",
		"browserAPI.close":             "",
		"frameAPI.evaluateWithContext": "",
		// TODO: browser.on method is unexposed until more event
		// types other than 'disconnect' are supported.
		// See: https://go.k6.io/k6/v2/js/modules/k6/browser/issues/913
		"browserAPI.on": "",
	}
}

func TestAroundMappingCallsIncludesAllNestedMappings(t *testing.T) {
	t.Parallel()

	var calls []string
	vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: sobek.New()}}
	m := aroundMappingCalls(vu, mapping{
		"top": networkCall(func(value string) string {
			calls = append(calls, "top:"+value)
			return value
		}),
		"skipped": networkCall(func() {
			calls = append(calls, "skipped")
		}),
		"nested": mapping{
			"call": networkCall(func(value int) int {
				calls = append(calls, "nested")
				return value
			}),
		},
	}, func() (func(), func()) {
		calls = append(calls, "begin")
		return func() { calls = append(calls, "finish and retain") },
			func() { calls = append(calls, "abort and discard") }
	})

	require.Equal(t, "value", m["top"].(func(string) string)("value"))
	m["skipped"].(func())()
	nested := m["nested"].(mapping)
	require.Equal(t, 42, nested["call"].(func(int) int)(42))
	require.Equal(t, []string{
		"begin", "top:value", "finish and retain",
		"begin", "skipped", "finish and retain",
		"begin", "nested", "finish and retain",
	}, calls)
}

func TestAroundMappingCallsLeavesPassiveCallsUnwrapped(t *testing.T) {
	t.Parallel()

	started := false
	called := false
	vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: sobek.New()}}
	m := aroundMappingCalls(vu, mapping{
		"call": passiveCall(func() { called = true }),
	}, func() (func(), func()) {
		started = true
		return func() {}, func() {}
	})

	m["call"].(func())()
	assert.True(t, called)
	assert.False(t, started)
}

func TestFinishMappingRequiresExplicitCallClassification(t *testing.T) {
	t.Parallel()

	require.PanicsWithValue(t, `browser mapping call "nested.call" must be classified`, func() {
		finishMapping(mapping{
			"nested": mapping{
				"call": func() {},
			},
		})
	})
}

func TestFinishMappingPreservesReturnedMappings(t *testing.T) {
	t.Parallel()

	rt := sobek.New()
	m := finishMapping(mapping{
		"context": passiveCall(func() mapping {
			return finishMapping(mapping{
				"pages": passiveCall(func() int { return 1 }),
			})
		}),
	})
	require.NoError(t, rt.Set("browser", m))

	value, err := rt.RunString(`browser.context().pages()`)
	require.NoError(t, err)
	require.Equal(t, int64(1), value.ToInteger())
}

func TestAroundMappingCallsAbortsFailedCallBeforeLaunch(t *testing.T) {
	t.Parallel()

	expectedErr := assert.AnError
	abortedAndDiscarded := false
	finishedAndRetained := false
	vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: sobek.New()}}
	m := aroundMappingCalls(vu, mapping{
		"call": networkCall(func() (*sobek.Promise, error) { return nil, expectedErr }),
	}, func() (func(), func()) {
		return func() { finishedAndRetained = true }, func() { abortedAndDiscarded = true }
	})

	promise, err := m["call"].(func() (*sobek.Promise, error))()
	assert.Nil(t, promise)
	assert.ErrorIs(t, err, expectedErr)
	assert.False(t, finishedAndRetained)
	assert.True(t, abortedAndDiscarded)
}

func TestAroundMappingCallsKeepsOperationUntilPromiseSettles(t *testing.T) {
	t.Parallel()

	rt := sobek.New()
	vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: rt}}
	promise, resolve, _ := rt.NewPromise()
	active := false
	m := aroundMappingCalls(vu, mapping{
		"call": networkCall(func() *sobek.Promise { return promise }),
	}, func() (func(), func()) {
		active = true
		return func() { active = false }, func() { active = false }
	})

	wrapped := m["call"].(func() *sobek.Promise)()
	assert.True(t, active)
	require.NoError(t, resolve("result"))
	_, err := rt.RunString(`0`)
	require.NoError(t, err)
	assert.False(t, active)
	assert.Equal(t, sobek.PromiseStateFulfilled, wrapped.State())
	assert.Equal(t, "result", wrapped.Result().String())
}

func TestAroundMappingCallsRetainsOperationWhenPromiseRejects(t *testing.T) {
	t.Parallel()

	rt := sobek.New()
	vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: rt}}
	promise, _, reject := rt.NewPromise()
	abortedAndDiscarded := false
	finishedAndRetained := false
	m := aroundMappingCalls(vu, mapping{
		"call": networkCall(func() *sobek.Promise { return promise }),
	}, func() (func(), func()) {
		return func() { finishedAndRetained = true }, func() { abortedAndDiscarded = true }
	})

	wrapped := m["call"].(func() *sobek.Promise)()
	require.NoError(t, reject("failure"))
	_, err := rt.RunString(`0`)
	require.NoError(t, err)
	assert.True(t, finishedAndRetained)
	assert.False(t, abortedAndDiscarded)
	assert.Equal(t, sobek.PromiseStateRejected, wrapped.State())
	assert.Equal(t, "failure", wrapped.Result().String())
}

func BenchmarkAroundMappingCalls(b *testing.B) {
	for name, mapped := range map[string]bool{
		"direct":  false,
		"wrapped": true,
	} {
		b.Run(name, func(b *testing.B) {
			rt := sobek.New()
			vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: rt}}
			fn := func(value int64) int64 { return value }
			if mapped {
				fn = aroundMappingCalls(vu, mapping{"call": networkCall(fn)}, func() (func(), func()) {
					return func() {}, func() {}
				})["call"].(func(int64) int64)
			}
			require.NoError(b, rt.Set("call", fn))
			call, err := rt.RunString(`() => call(42)`)
			require.NoError(b, err)
			invoke, ok := sobek.AssertFunction(call)
			require.True(b, ok)

			b.ReportAllocs()
			for b.Loop() {
				_, err = invoke(sobek.Undefined())
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkAroundMappingPromiseCalls(b *testing.B) {
	for name, mapped := range map[string]bool{
		"direct":  false,
		"wrapped": true,
	} {
		b.Run(name, func(b *testing.B) {
			rt := sobek.New()
			vu := moduleVU{VU: &k6modulestest.VU{RuntimeField: rt}}
			fn := func() *sobek.Promise {
				promise, resolve, _ := rt.NewPromise()
				if err := resolve(42); err != nil {
					b.Fatal(err)
				}
				return promise
			}
			if mapped {
				fn = aroundMappingCalls(vu, mapping{"call": networkCall(fn)}, func() (func(), func()) {
					return func() {}, func() {}
				})["call"].(func() *sobek.Promise)
			}
			require.NoError(b, rt.Set("call", fn))
			call, err := rt.RunString(`() => call()`)
			require.NoError(b, err)
			invoke, ok := sobek.AssertFunction(call)
			require.True(b, ok)
			drain, err := sobek.Compile("drain.js", "0", false)
			require.NoError(b, err)

			b.ReportAllocs()
			for b.Loop() {
				if _, err = invoke(sobek.Undefined()); err != nil {
					b.Fatal(err)
				}
				if _, err = rt.RunProgram(drain); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestMappings tests that all the methods of the API (api/) are
// to the module. This is to ensure that we don't forget to map
// a new method to the module.
func TestMappings(t *testing.T) {
	t.Parallel()

	type test struct {
		apiInterface any
		mapp         func() mapping
	}

	var (
		vu = &k6modulestest.VU{
			RuntimeField: sobek.New(),
			InitEnvField: &k6common.InitEnvironment{
				TestPreInitState: &k6lib.TestPreInitState{
					Registry: k6metrics.NewRegistry(),
				},
			},
		}
		customMappings = customMappings()
	)

	// testMapping tests that all the methods of an API are mapped
	// to the module. And wildcards are mapped correctly and their
	// methods are not mapped.
	testMapping := func(t *testing.T, tt test) {
		t.Helper()

		var (
			typ    = reflect.TypeOf(tt.apiInterface).Elem()
			mapped = tt.mapp()
			tested = make(map[string]bool)
		)
		for method := range typ.Methods() {
			require.NotNil(t, method)

			// sobek uses methods that starts with lowercase.
			// so we need to convert the first letter to lowercase.
			m := toFirstLetterLower(method.Name)

			cm, cmok := isCustomMapping(customMappings, typ.Name(), m)
			// if the method is a custom mapping, it should not be
			// mapped to the module. so we should not find it in
			// the mapped methods.
			if _, ok := mapped[m]; cmok && ok {
				t.Errorf("method %q should not be mapped", m)
			}
			// a custom mapping with an empty string means that
			// the method should not exist on the API.
			if cmok && cm == "" {
				continue
			}
			// change the method name if it is mapped to a custom
			// method. these custom methods are not exist on our
			// API. so we need to use the mapped method instead.
			if cmok {
				m = cm
			}
			if _, ok := mapped[m]; !ok {
				t.Errorf("method %q not found", m)
			}
			// to detect if a method is redundantly mapped.
			tested[m] = true
		}
		// detect redundant mappings.
		for m := range mapped {
			// __locator holds the underlying Go locator for or()
			if m == "__locator" {
				continue
			}
			if !tested[m] {
				t.Errorf("method %q is redundant", m)
			}
		}
	}

	for name, tt := range map[string]test{
		"browser": {
			apiInterface: (*browserAPI)(nil),
			mapp: func() mapping {
				mvu := moduleVU{VU: vu}
				return mapBrowser(mvu, mvu.browser)
			},
		},
		"browserContext": {
			apiInterface: (*browserContextAPI)(nil),
			mapp: func() mapping {
				return mapBrowserContext(moduleVU{VU: vu}, &common.BrowserContext{})
			},
		},
		"page": {
			apiInterface: (*pageAPI)(nil),
			mapp: func() mapping {
				return mapPage(moduleVU{VU: vu}, &common.Page{
					Keyboard:    &common.Keyboard{},
					Mouse:       &common.Mouse{},
					Touchscreen: &common.Touchscreen{},
				})
			},
		},
		"elementHandle": {
			apiInterface: (*elementHandleAPI)(nil),
			mapp: func() mapping {
				return mapElementHandle(moduleVU{VU: vu}, &common.ElementHandle{})
			},
		},
		"frameLocator": {
			apiInterface: (*frameLocatorAPI)(nil),
			mapp: func() mapping {
				return mapFrameLocator(moduleVU{VU: vu}, &common.FrameLocator{})
			},
		},
		"jsHandle": {
			apiInterface: (*common.JSHandleAPI)(nil),
			mapp: func() mapping {
				return mapJSHandle(moduleVU{VU: vu}, &common.BaseJSHandle{})
			},
		},
		"frame": {
			apiInterface: (*frameAPI)(nil),
			mapp: func() mapping {
				return mapFrame(moduleVU{VU: vu}, &common.Frame{})
			},
		},
		"mapRequest": {
			apiInterface: (*requestAPI)(nil),
			mapp: func() mapping {
				return mapRequest(moduleVU{VU: vu}, &common.Request{})
			},
		},
		"mapResponse": {
			apiInterface: (*responseAPI)(nil),
			mapp: func() mapping {
				return mapResponse(moduleVU{VU: vu}, &common.Response{})
			},
		},
		"mapWorker": {
			apiInterface: (*workerAPI)(nil),
			mapp: func() mapping {
				return mapWorker(moduleVU{VU: vu}, &common.Worker{})
			},
		},
		"mapLocator": {
			apiInterface: (*locatorAPI)(nil),
			mapp: func() mapping {
				return mapLocator(moduleVU{VU: vu}, &common.Locator{})
			},
		},
		"mapConsoleMessage": {
			apiInterface: (*consoleMessageAPI)(nil),
			mapp: func() mapping {
				return mapConsoleMessage(moduleVU{VU: vu}, common.PageEvent{
					ConsoleMessage: &common.ConsoleMessage{},
				})
			},
		},
		"mapMetricEvent": {
			apiInterface: (*metricEventAPI)(nil),
			mapp: func() mapping {
				return mapMetricEvent(moduleVU{VU: vu}, common.PageEvent{
					Metric: &common.MetricEvent{},
				})
			},
		},
		"dialog": {
			apiInterface: (*dialogAPI)(nil),
			mapp: func() mapping {
				// &common.Dialog{} is a zero-value dialog (nil ctx/session).
				// testMapping only checks that the mapping keys exist; it does not
				// invoke the functions, so nil fields are safe here.
				return mapDialog(moduleVU{VU: vu}, common.PageEvent{
					Dialog: &common.Dialog{},
				})
			},
		},
		"mapTouchscreen": {
			apiInterface: (*touchscreenAPI)(nil),
			mapp: func() mapping {
				return mapTouchscreen(moduleVU{VU: vu}, &common.Touchscreen{})
			},
		},
		"mapKeyboard": {
			apiInterface: (*keyboardAPI)(nil),
			mapp: func() mapping {
				return mapKeyboard(moduleVU{VU: vu}, &common.Keyboard{})
			},
		},
		"mapMouse": {
			apiInterface: (*mouseAPI)(nil),
			mapp: func() mapping {
				return mapMouse(moduleVU{VU: vu}, &common.Mouse{})
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testMapping(t, tt)
		})
	}
}

// toFirstLetterLower converts the first letter of the string to lower case.
func toFirstLetterLower(s string) string {
	// Special cases.
	// Instead of loading up an acronyms list, just do this.
	// Good enough for our purposes.
	special := map[string]string{
		"ID":        "id",
		"JSON":      "json",
		"JSONValue": "jsonValue",
		"URL":       "url",
	}
	if v, ok := special[s]; ok {
		return v
	}
	if s == "" {
		return ""
	}

	return strings.ToLower(s[:1]) + s[1:]
}

// isCustomMapping returns true if the method is a custom mapping
// and returns the name of the method to be called instead of the
// original one.
func isCustomMapping(customMappings map[string]string, typ, method string) (string, bool) {
	name := typ + "." + method

	if s, ok := customMappings[name]; ok {
		return s, ok
	}

	return "", false
}

// ----------------------------------------------------------------------------
// JavaScript API definitions.
// ----------------------------------------------------------------------------

// browserAPI is the public interface of a CDP browser.
type browserAPI interface {
	Close()
	Context() *common.BrowserContext
	CloseContext()
	IsConnected() bool
	NewContext(opts *common.BrowserContextOptions) (*common.BrowserContext, error)
	NewPage(opts *common.BrowserContextOptions) (*common.Page, error)
	On(string) (bool, error)
	UserAgent() string
	Version() string
}

// browserContextAPI is the public interface of a CDP browser context.
type browserContextAPI interface { //nolint:interfacebloat
	AddCookies(cookies []*common.Cookie) error
	AddInitScript(script sobek.Value, arg sobek.Value) error
	Browser() *common.Browser
	ClearCookies() error
	ClearPermissions() error
	Close() error
	Cookies(urls ...string) ([]*common.Cookie, error)
	GrantPermissions(permissions []string, opts sobek.Value) error
	NewPage() (*common.Page, error)
	Pages() []*common.Page
	SetDefaultNavigationTimeout(timeout int64)
	SetDefaultTimeout(timeout int64)
	SetGeolocation(geolocation *common.Geolocation) error
	SetHTTPCredentials(httpCredentials common.Credentials) error
	SetOffline(offline bool) error
	WaitForEvent(event common.PageEventName, optsOrPredicate sobek.Value) (any, error)
}

// pageAPI is the interface of a single browser tab.
type pageAPI interface { //nolint:interfacebloat
	BringToFront() error
	Check(selector string, opts sobek.Value) error
	Click(selector string, opts sobek.Value) error
	Close(opts sobek.Value) error
	Content() (string, error)
	Context() *common.BrowserContext
	Dblclick(selector string, opts sobek.Value) error
	DispatchEvent(selector string, typ string, eventInit sobek.Value, opts sobek.Value)
	EmulateMedia(opts sobek.Value) error
	EmulateVisionDeficiency(typ string) error
	Evaluate(pageFunc sobek.Value, arg ...sobek.Value) (any, error)
	EvaluateHandle(pageFunc sobek.Value, arg ...sobek.Value) (common.JSHandleAPI, error)
	Fill(selector string, value string, opts sobek.Value) error
	Focus(selector string, opts sobek.Value) error
	Frames() []*common.Frame
	GetAttribute(selector string, name string, opts sobek.Value) (string, bool, error)
	GetByRole(role string, opts *common.GetByRoleOptions) *common.Locator
	GetByAltText(alt string, opts *common.GetByBaseOptions) *common.Locator
	GetByLabel(label string, opts *common.GetByBaseOptions) *common.Locator
	GetByPlaceholder(placeholder string, opts *common.GetByBaseOptions) *common.Locator
	GetByTitle(title string, opts *common.GetByBaseOptions) *common.Locator
	GetByTestId(testID string) *common.Locator
	GetByText(text string, opts *common.GetByBaseOptions) *common.Locator
	GetKeyboard() *common.Keyboard
	GetMouse() *common.Mouse
	GetTouchscreen() *common.Touchscreen
	Goto(url string, opts sobek.Value) (*common.Response, error)
	GoBack(opts sobek.Value) (*common.Response, error)
	GoForward(opts sobek.Value) (*common.Response, error)
	Hover(selector string, opts sobek.Value) error
	InnerHTML(selector string, opts sobek.Value) (string, error)
	InnerText(selector string, opts sobek.Value) (string, error)
	InputValue(selector string, opts sobek.Value) (string, error)
	IsChecked(selector string, opts sobek.Value) (bool, error)
	IsClosed() bool
	IsDisabled(selector string, opts sobek.Value) (bool, error)
	IsEditable(selector string, opts sobek.Value) (bool, error)
	IsEnabled(selector string, opts sobek.Value) (bool, error)
	IsHidden(selector string, opts sobek.Value) (bool, error)
	IsVisible(selector string, opts sobek.Value) (bool, error)
	Locator(selector string, opts sobek.Value) *common.Locator
	FrameLocator(selector string) *common.FrameLocator
	MainFrame() *common.Frame
	On(event common.PageEventName, handler func(common.PageEvent) error) error
	Opener() pageAPI
	Press(selector string, key string, opts sobek.Value) error
	Query(selector string) (*common.ElementHandle, error)
	QueryAll(selector string) ([]*common.ElementHandle, error)
	Reload(opts sobek.Value) *common.Response
	Route(path string, handler sobek.Callable)
	Screenshot(opts sobek.Value) ([]byte, error)
	SelectOption(selector string, values sobek.Value, opts sobek.Value) ([]string, error)
	SetChecked(selector string, checked bool, opts sobek.Value) error
	SetContent(html string, opts sobek.Value) error
	SetDefaultNavigationTimeout(timeout int64)
	SetDefaultTimeout(timeout int64)
	SetExtraHTTPHeaders(headers map[string]string) error
	SetInputFiles(selector string, files sobek.Value, opts sobek.Value) error
	SetViewportSize(viewportSize sobek.Value) error
	Tap(selector string, opts sobek.Value) error
	TextContent(selector string, opts sobek.Value) (string, bool, error)
	ThrottleCPU(common.CPUProfile) error
	ThrottleNetwork(common.NetworkProfile) error
	Title() (string, error)
	Type(selector string, text string, opts sobek.Value) error
	Uncheck(selector string, opts sobek.Value) error
	Unroute(url string) error
	UnrouteAll() error
	URL() (string, error)
	ViewportSize() map[string]float64
	WaitForFunction(fn, opts sobek.Value, args ...sobek.Value) (any, error)
	WaitForLoadState(state string, opts sobek.Value) error
	WaitForNavigation(opts sobek.Value) (*common.Response, error)
	WaitForSelector(selector string, opts sobek.Value) (*common.ElementHandle, error)
	WaitForTimeout(timeout int64)
	WaitForURL(url string, opts sobek.Value) (*sobek.Promise, error)
	WaitForEvent(event common.PageEventName, opts sobek.Value) (*sobek.Promise, error)
	WaitForResponse(url string, opts sobek.Value) (*sobek.Promise, error)
	WaitForRequest(url string, opts sobek.Value) (*sobek.Promise, error)
	Workers() []*common.Worker
}

// consoleMessageAPI is the interface of a console message.
type consoleMessageAPI interface {
	Args() []common.JSHandleAPI
	Page() *common.Page
	Text() string
	Type() string
}

// metricEventAPI is the interface of a metric event.
type metricEventAPI interface {
	Tag(rm common.RegExMatcher, patterns common.TagMatches) error
}

// frameAPI is the interface of a CDP target frame.
type frameAPI interface { //nolint:interfacebloat
	Check(selector string, opts sobek.Value) error
	ChildFrames() []*common.Frame
	Click(selector string, opts sobek.Value) error
	Content() (string, error)
	Dblclick(selector string, opts sobek.Value) error
	DispatchEvent(selector string, typ string, eventInit sobek.Value, opts sobek.Value) error
	// EvaluateWithContext for internal use only
	EvaluateWithContext(ctx context.Context, pageFunc sobek.Value, args ...sobek.Value) (any, error)
	Evaluate(pageFunc sobek.Value, args ...sobek.Value) (any, error)
	EvaluateHandle(pageFunc sobek.Value, args ...sobek.Value) (common.JSHandleAPI, error)
	Fill(selector string, value string, opts sobek.Value) error
	Focus(selector string, opts sobek.Value) error
	FrameElement() (*common.ElementHandle, error)
	GetAttribute(selector string, name string, opts sobek.Value) (string, bool, error)
	GetByAltText(alt string, opts *common.GetByBaseOptions) *common.Locator
	GetByLabel(label string, opts *common.GetByBaseOptions) *common.Locator
	GetByPlaceholder(placeholder string, opts *common.GetByBaseOptions) *common.Locator
	GetByRole(role string, opts *common.GetByRoleOptions) *common.Locator
	GetByTestId(testID string) *common.Locator
	GetByText(text string, opts *common.GetByBaseOptions) *common.Locator
	GetByTitle(title string, opts *common.GetByBaseOptions) *common.Locator
	Goto(url string, opts sobek.Value) (*common.Response, error)
	Hover(selector string, opts sobek.Value) error
	InnerHTML(selector string, opts sobek.Value) (string, error)
	InnerText(selector string, opts sobek.Value) (string, error)
	InputValue(selector string, opts sobek.Value) (string, error)
	IsChecked(selector string, opts sobek.Value) (bool, error)
	IsDetached() bool
	IsDisabled(selector string, opts sobek.Value) (bool, error)
	IsEditable(selector string, opts sobek.Value) (bool, error)
	IsEnabled(selector string, opts sobek.Value) (bool, error)
	IsHidden(selector string, opts sobek.Value) (bool, error)
	IsVisible(selector string, opts sobek.Value) (bool, error)
	ID() string
	LoaderID() string
	Locator(selector string, opts sobek.Value) *common.Locator
	FrameLocator(selector string) *common.FrameLocator
	Name() string
	Query(selector string) (*common.ElementHandle, error)
	QueryAll(selector string) ([]*common.ElementHandle, error)
	Page() *common.Page
	ParentFrame() *common.Frame
	Press(selector string, key string, opts sobek.Value) error
	SelectOption(selector string, values sobek.Value, opts sobek.Value) ([]string, error)
	SetChecked(selector string, checked bool, opts sobek.Value) error
	SetContent(html string, opts sobek.Value) error
	SetInputFiles(selector string, files sobek.Value, opts sobek.Value)
	Tap(selector string, opts sobek.Value) error
	TextContent(selector string, opts sobek.Value) (string, bool, error)
	Title() string
	Type(selector string, text string, opts sobek.Value) error
	Uncheck(selector string, opts sobek.Value) error
	URL() string
	WaitForFunction(pageFunc, opts sobek.Value, args ...sobek.Value) (any, error)
	WaitForLoadState(state string, opts sobek.Value) error
	WaitForNavigation(opts sobek.Value) (*common.Response, error)
	WaitForSelector(selector string, opts sobek.Value) (*common.ElementHandle, error)
	WaitForTimeout(timeout int64)
	WaitForURL(url string, opts sobek.Value) (*sobek.Promise, error)
}

// elementHandleAPI is the interface of an in-page DOM element.
type elementHandleAPI interface { //nolint:interfacebloat
	common.JSHandleAPI

	BoundingBox() (*common.Rect, error)
	Check(opts sobek.Value) error
	Click(opts sobek.Value) error
	ContentFrame() (*common.Frame, error)
	Dblclick(opts sobek.Value) error
	DispatchEvent(typ string, props sobek.Value) error
	Fill(value string, opts sobek.Value) error
	Focus() error
	GetAttribute(name string) (string, bool, error)
	Hover(opts sobek.Value) error
	InnerHTML() (string, error)
	InnerText() (string, error)
	InputValue(opts sobek.Value) (string, error)
	IsChecked() (bool, error)
	IsDisabled() (bool, error)
	IsEditable() (bool, error)
	IsEnabled() (bool, error)
	IsHidden() (bool, error)
	IsVisible() (bool, error)
	OwnerFrame() (*common.Frame, error)
	Press(key string, opts sobek.Value) error
	Query(selector string) (*common.ElementHandle, error)
	QueryAll(selector string) ([]*common.ElementHandle, error)
	Screenshot(opts sobek.Value) (sobek.ArrayBuffer, error)
	ScrollIntoViewIfNeeded(opts sobek.Value) error
	SelectOption(values sobek.Value, opts sobek.Value) ([]string, error)
	SelectText(opts sobek.Value) error
	SetChecked(checked bool, opts sobek.Value) error
	SetInputFiles(files sobek.Value, opts sobek.Value) error
	Tap(opts sobek.Value) error
	TextContent() (string, bool, error)
	Type(text string, opts sobek.Value) error
	Uncheck(opts sobek.Value) error
	WaitForElementState(state string, opts sobek.Value) error
	WaitForSelector(selector string, opts sobek.Value) (*common.ElementHandle, error)
}

type frameLocatorAPI interface {
	GetByAltText(alt string, opts *common.GetByBaseOptions) *common.Locator
	GetByLabel(label string, opts *common.GetByBaseOptions) *common.Locator
	GetByPlaceholder(placeholder string, opts *common.GetByBaseOptions) *common.Locator
	GetByRole(role string, opts *common.GetByRoleOptions) *common.Locator
	GetByTestId(testID string) *common.Locator
	GetByText(text string, opts *common.GetByBaseOptions) *common.Locator
	GetByTitle(title string, opts *common.GetByBaseOptions) *common.Locator
	Locator(selector string) *common.Locator
	FrameLocator(selector string) *common.FrameLocator
}

// requestAPI is the interface of an HTTP request.
type requestAPI interface { //nolint:interfacebloat
	AllHeaders() map[string]string
	Failure() *common.RequestFailure
	Frame() *common.Frame
	HeaderValue(string) sobek.Value
	Headers() map[string]string
	HeadersArray() []common.HTTPHeader
	IsNavigationRequest() bool
	Method() string
	PostData() string
	PostDataBuffer() sobek.ArrayBuffer
	ResourceType() string
	Response() *common.Response
	Size() common.HTTPMessageSize
	Timing() sobek.Value
	URL() string
}

// responseAPI is the interface of an HTTP response.
type responseAPI interface { //nolint:interfacebloat
	AllHeaders() map[string]string
	Body() ([]byte, error)
	Frame() *common.Frame
	HeaderValue(string) (string, bool)
	HeaderValues(string) []string
	Headers() map[string]string
	HeadersArray() []common.HTTPHeader
	JSON() (any, error)
	Ok() bool
	Request() *common.Request
	SecurityDetails() *common.SecurityDetails
	ServerAddr() *common.RemoteAddress
	Size() common.HTTPMessageSize
	Status() int64
	StatusText() string
	URL() string
	Text() (string, error)
}

// locatorAPI represents a way to find element(s) on a page at any moment.
type locatorAPI interface { //nolint:interfacebloat
	All() ([]*common.Locator, error)
	BoundingBox(opts *common.FrameBaseOptions) (*common.Rect, error)
	Clear(opts *common.FrameFillOptions) error
	Click(opts sobek.Value) error
	ContentFrame() *common.FrameLocator
	Count() (int, error)
	Dblclick(opts sobek.Value) error
	Evaluate(pageFunc sobek.Value, arg ...sobek.Value) (any, error)
	EvaluateHandle(pageFunc sobek.Value, arg ...sobek.Value) (common.JSHandleAPI, error)
	SetChecked(checked bool, opts sobek.Value) error
	Check(opts sobek.Value) error
	Uncheck(opts sobek.Value) error
	IsChecked(opts sobek.Value) (bool, error)
	IsEditable(opts sobek.Value) (bool, error)
	IsEnabled(opts sobek.Value) (bool, error)
	IsDisabled(opts sobek.Value) (bool, error)
	IsVisible(opts sobek.Value) (bool, error)
	IsHidden(opts sobek.Value) (bool, error)
	IsInViewport(opts sobek.Value) (bool, error)
	Fill(value string, opts sobek.Value) error
	Filter(opts *common.LocatorFilterOptions) *common.Locator
	First() *common.Locator
	Focus(opts sobek.Value) error
	GetAttribute(name string, opts sobek.Value) (string, bool, error)
	GetByRole(role string, opts *common.GetByRoleOptions) *common.Locator
	GetByAltText(alt string, opts *common.GetByBaseOptions) *common.Locator
	GetByLabel(label string, opts *common.GetByBaseOptions) *common.Locator
	GetByPlaceholder(placeholder string, opts *common.GetByBaseOptions) *common.Locator
	GetByTitle(title string, opts *common.GetByBaseOptions) *common.Locator
	GetByTestId(testID string) *common.Locator
	GetByText(text string, opts *common.GetByBaseOptions) *common.Locator
	InnerHTML(opts sobek.Value) (string, error)
	InnerText(opts sobek.Value) (string, error)
	TextContent(opts sobek.Value) (string, bool, error)
	InputValue(opts sobek.Value) (string, error)
	Locator(selector string) *common.Locator
	FrameLocator(selector string) *common.FrameLocator
	Last() *common.Locator
	Nth(nth int) *common.Locator
	SelectOption(values sobek.Value, opts sobek.Value) ([]string, error)
	SetInputFiles(files sobek.Value, opts sobek.Value) error
	Or(locator *common.Locator) (*common.Locator, error)
	Press(key string, opts sobek.Value) error
	PressSequentially(text string, opts sobek.Value) error
	Type(text string, opts sobek.Value) error
	Hover(opts sobek.Value) error
	Tap(opts sobek.Value) error
	DispatchEvent(typ string, eventInit, opts sobek.Value)
	WaitFor(opts sobek.Value) error
}

// keyboardAPI is the interface of a keyboard input device.
type keyboardAPI interface {
	Down(key string) error
	Up(key string) error
	InsertText(char string) error
	Press(key string, opts sobek.Value) error
	Type(text string, opts sobek.Value) error
}

// touchscreenAPI is the interface of a touchscreen.
type touchscreenAPI interface {
	Tap(x float64, y float64) error
}

// mouseAPI is the interface of a mouse input device.
type mouseAPI interface {
	Click(x float64, y float64, opts sobek.Value) error
	DblClick(x float64, y float64, opts sobek.Value) error
	Down(opts sobek.Value) error
	Up(opts sobek.Value) error
	Move(x float64, y float64, opts sobek.Value) error
}

// workerAPI is the interface of a web worker.
type workerAPI interface {
	URL() string
}

type dialogAPI interface {
	Accept(promptText ...string) *sobek.Promise
	Dismiss() *sobek.Promise
	Type() string
	Message() string
	DefaultValue() string
	Page() mapping
}
