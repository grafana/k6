package tests

import (
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"

	k6metrics "go.k6.io/k6/v2/metrics"
)

// TestWebVitalMetric is asserting that web vital metrics
// are being emitted when navigating and interacting with
// a web page.
func TestWebVitalMetric(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("timeouts on windows")
	}
	var (
		samples  = make(chan k6metrics.SampleContainer, 1000)
		browser  = newTestBrowser(t, withFileServer(), withSamples(samples))
		page     = browser.NewPage(nil)
		expected = map[string]bool{
			"browser_web_vital_ttfb": false,
			"browser_web_vital_fcp":  false,
			"browser_web_vital_lcp":  false,
			"browser_web_vital_cls":  false,
		}
	)

	opts := &common.FrameGotoOptions{
		Timeout: common.DefaultTimeout,
	}
	resp, err := page.Goto(
		browser.staticURL("/web_vitals.html"),
		opts,
	)
	require.NoError(t, err)
	require.NotNil(t, resp)

	// A click action helps measure INP (Interaction to Next Paint).
	// The click action also refreshes the page, which
	// also helps the web vital library to measure CLS.
	err = browser.run(
		browser.context(),
		func() error { return page.Click("#clickMe", common.NewFrameClickOptions(page.Timeout())) },
		func() error {
			_, err := page.WaitForNavigation(
				common.NewFrameWaitForNavigationOptions(page.Timeout()), nil)
			return err
		},
	)
	require.NoError(t, err)

	require.NoError(t, page.Close())
	close(samples)
	markExpectedWebVitalsFromSamples(samples, expected)

	for k, v := range expected {
		assert.True(t, v, "expected %s to have been measured and emitted", k)
	}
}

func TestWebVitalMetricNoInteraction(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("timeouts on windows")
	}
	var (
		samples  = make(chan k6metrics.SampleContainer, 1000)
		browser  = newTestBrowser(t, withFileServer(), withSamples(samples))
		expected = map[string]bool{
			"browser_web_vital_ttfb": false,
			"browser_web_vital_fcp":  false,
			"browser_web_vital_lcp":  false,
			"browser_web_vital_cls":  false,
		}
	)

	page := browser.NewPage(nil)
	opts := &common.FrameGotoOptions{
		// Wait for both load and network idle events
		WaitUntil: common.LifecycleEventNetworkIdle,
		Timeout:   common.DefaultTimeout,
	}
	resp, err := page.Goto(
		browser.staticURL("web_vitals.html"),
		opts,
	)
	require.NoError(t, err)
	require.NotNil(t, resp)

	require.NoError(t, page.Close())
	close(samples)
	markExpectedWebVitalsFromSamples(samples, expected)

	for k, v := range expected {
		assert.True(t, v, "expected %s to have been measured and emitted", k)
	}
}

// TestWebVitalMetricPerPage asserts that web vitals are recorded for every
// page in a single-tab navigation flow, not just the last one. It navigates
// one page across two distinct URLs and, without interacting with the first
// page, checks that the now-intermediate page still reports its LCP (as well
// as FCP and TTFB), with exactly one sample per (url, metric).
func TestWebVitalMetricPerPage(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("timeouts on windows")
	}

	var (
		samples = make(chan k6metrics.SampleContainer, 1000)
		browser = newTestBrowser(t, withFileServer(), withSamples(samples))
		page    = browser.NewPage(nil)
	)

	opts := &common.FrameGotoOptions{
		Timeout: common.DefaultTimeout,
	}

	// Navigate to the first page and dwell so its web vitals settle and are
	// reported before navigating away. The page is not interacted with, so
	// without continuous reporting its LCP is never finalized.
	resp, err := page.Goto(browser.staticURL("/web_vitals.html"), opts)
	require.NoError(t, err)
	require.NotNil(t, resp)

	page.WaitForTimeout(1000)

	// Navigate to a second, distinct page. This makes web_vitals.html an
	// intermediate page whose web vitals would be lost without continuous
	// reporting.
	resp, err = page.Goto(browser.staticURL("/usual.html"), opts)
	require.NoError(t, err)
	require.NotNil(t, resp)

	require.NoError(t, page.Close())
	close(samples)

	// Count web vital samples per (url, metric).
	type urlMetric struct{ url, metric string }
	counts := make(map[urlMetric]int)
	for sc := range samples {
		for _, s := range sc.GetSamples() {
			if !strings.HasPrefix(s.Metric.Name, "browser_web_vital_") {
				continue
			}
			url, ok := s.Tags.Get("url")
			require.Truef(t, ok, "web vital sample %s is missing a url tag", s.Metric.Name)
			counts[urlMetric{url: url, metric: s.Metric.Name}]++
		}
	}

	// The intermediate page must have recorded LCP, the key differentiator:
	// without continuous reporting it finalizes only on visibilitychange,
	// which does not fire on a hard navigation. FCP and TTFB are asserted as
	// a sanity check (they finalize early during load).
	intermediateHas := func(metric string) bool {
		for k := range counts {
			if k.metric == metric && strings.Contains(k.url, "web_vitals.html") {
				return true
			}
		}
		return false
	}
	assert.True(t, intermediateHas("browser_web_vital_lcp"),
		"expected intermediate page web_vitals.html to record LCP")
	assert.True(t, intermediateHas("browser_web_vital_fcp"),
		"expected intermediate page web_vitals.html to record FCP")
	assert.True(t, intermediateHas("browser_web_vital_ttfb"),
		"expected intermediate page web_vitals.html to record TTFB")

	// Continuous reporting must not duplicate samples: each (url, metric)
	// pair must be emitted exactly once.
	for k, n := range counts {
		assert.Equalf(t, 1, n,
			"expected exactly one %s sample for %s, got %d", k.metric, k.url, n)
	}
}

// TestWebVitalMetricIgnoresFriendlyIframe asserts that a src-less ("friendly")
// iframe written with document.open()/write() does not overwrite the parent
// page's FCP/LCP web vital metrics with its own late-origin paint timings.
func TestWebVitalMetricIgnoresFriendlyIframe(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("timeouts on windows")
	}

	var (
		samples = make(chan k6metrics.SampleContainer, 1000)
		browser = newTestBrowser(t, withFileServer(), withSamples(samples))
		page    = browser.NewPage(nil)
	)

	opts := &common.FrameGotoOptions{
		Timeout: common.DefaultTimeout,
	}
	targetURL := browser.staticURL("/web_vitals_friendly_iframe.html")
	resp, err := page.Goto(targetURL, opts)
	require.NoError(t, err)
	require.NotNil(t, resp)

	// Wait past both the delayed main-frame paint (300ms) and the friendly
	// iframe write (600ms), then measure the browser's main-frame FCP before
	// navigating away to flush buffered web vitals.
	page.WaitForTimeout(1000)
	mainFCPVal, err := page.Evaluate(`() => {
		const entry = performance.getEntriesByName("first-contentful-paint")[0];
		return entry ? entry.startTime : -1;
	}`, nil)
	require.NoError(t, err)
	mainFCP, ok := mainFCPVal.(float64)
	require.True(t, ok, "expected float64 FCP value, got %T (%v)", mainFCPVal, mainFCPVal)
	require.Greater(t, mainFCP, 0.0, "expected main-frame first-contentful-paint entry")

	resp, err = page.Goto(browser.staticURL("/usual.html"), opts)
	require.NoError(t, err)
	require.NotNil(t, resp)

	require.NoError(t, page.Close())
	close(samples)

	got := make(map[string]float64)
	for sc := range samples {
		for _, s := range sc.GetSamples() {
			url, ok := s.Tags.Get("url")
			if !ok || !strings.Contains(url, "web_vitals_friendly_iframe.html") {
				continue
			}
			got[s.Metric.Name] = s.Value
		}
	}

	fcp, hasFCP := got["browser_web_vital_fcp"]
	lcp, hasLCP := got["browser_web_vital_lcp"]
	ttfb, hasTTFB := got["browser_web_vital_ttfb"]
	require.True(t, hasTTFB, "expected browser_web_vital_ttfb sample")
	require.True(t, hasFCP, "expected browser_web_vital_fcp sample")
	require.True(t, hasLCP, "expected browser_web_vital_lcp sample")

	// If the friendly iframe's web vitals leaked through, FCP/LCP would be ~0-50ms,
	// well below the delayed main-frame FCP.
	assert.GreaterOrEqual(t, fcp, mainFCP-1.0,
		"FCP (%v) should reflect the main frame (%v), not the friendly iframe", fcp, mainFCP)
	assert.GreaterOrEqual(t, lcp, fcp-1.0,
		"LCP (%v) should not drop below main-frame FCP (%v)", lcp, fcp)
	assert.GreaterOrEqual(t, lcp, ttfb,
		"LCP (%v) should not drop below TTFB (%v)", lcp, ttfb)
}

func markExpectedWebVitalsFromSamples(samples <-chan k6metrics.SampleContainer, expected map[string]bool) {
	for metric := range samples {
		for _, s := range metric.GetSamples() {
			if _, ok := expected[s.Metric.Name]; ok {
				expected[s.Metric.Name] = true
			}
		}
	}
}
