package common

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/k6ext/k6test"
	"go.k6.io/k6/v2/internal/js/modules/k6/browser/log"
)

func TestRequest(t *testing.T) {
	t.Parallel()

	ts := cdp.MonotonicTime(float64(time.Now().UnixNano()) / 1e9)
	wt := cdp.TimeSinceEpoch(float64(time.Now().UnixNano()) / 1e9)
	headers := map[string]any{"key": "value"}
	evt := &network.EventRequestWillBeSent{
		RequestID: network.RequestID("1234"),
		Request: &network.Request{
			URL:             "https://test/post",
			Method:          "POST",
			Headers:         network.Headers(headers),
			PostDataEntries: []*network.PostDataEntry{{Bytes: []byte("hello")}},
		},
		Timestamp: ts,
		WallTime:  wt,
	}
	vu := k6test.NewVU(t)
	req, err := NewRequest(vu.Context(), log.NewNullLogger(), NewRequestParams{
		event:          evt,
		interceptionID: "intercept",
	})
	require.NoError(t, err)

	t.Run("error_parse_url", func(t *testing.T) {
		t.Parallel()

		evt := &network.EventRequestWillBeSent{
			RequestID: network.RequestID("1234"),
			Request: &network.Request{
				URL:             ":",
				Method:          "POST",
				Headers:         network.Headers(headers),
				PostDataEntries: []*network.PostDataEntry{{Bytes: []byte("hello")}},
			},
			Timestamp: ts,
			WallTime:  wt,
		}
		vu := k6test.NewVU(t)
		req, err := NewRequest(vu.Context(), log.NewNullLogger(), NewRequestParams{
			event:          evt,
			interceptionID: "intercept",
		})
		require.EqualError(t, err, `parsing URL ":": missing protocol scheme`)
		require.Nil(t, req)
	})

	t.Run("Headers()", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, map[string]string{"key": "value"}, req.Headers())
	})

	t.Run("HeadersArray()", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, []HTTPHeader{
			{Name: "key", Value: "value"},
		}, req.HeadersArray())
	})

	t.Run("HeaderValue()_key", func(t *testing.T) {
		t.Parallel()
		got, ok := req.HeaderValue("key")
		assert.True(t, ok)
		assert.Equal(t, "value", got)
	})

	t.Run("HeaderValue()_KEY", func(t *testing.T) {
		t.Parallel()
		got, ok := req.HeaderValue("KEY")
		assert.True(t, ok)
		assert.Equal(t, "value", got)
	})

	t.Run("Size()", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t,
			HTTPMessageSize{Headers: int64(33), Body: int64(5)},
			req.Size())
	})
}

func newTestRequest(t *testing.T, ctx context.Context) *Request {
	t.Helper()

	ts := cdp.MonotonicTime(float64(time.Now().UnixNano()) / 1e9)
	wt := cdp.TimeSinceEpoch(float64(time.Now().UnixNano()) / 1e9)
	req, err := NewRequest(ctx, log.NewNullLogger(), NewRequestParams{
		event: &network.EventRequestWillBeSent{
			RequestID: network.RequestID("1234"),
			Request: &network.Request{
				URL:    "https://test/get",
				Method: "GET",
			},
			Timestamp: ts,
			WallTime:  wt,
		},
	})
	require.NoError(t, err)
	return req
}

func TestRequestWaitForResponse(t *testing.T) {
	t.Parallel()

	t.Run("waits_until_response_arrives", func(t *testing.T) {
		t.Parallel()

		vu := k6test.NewVU(t)
		vu.ActivateVU()
		req := newTestRequest(t, vu.Context())
		resp := NewHTTPResponse(vu.Context(), req, &network.Response{
			URL:    "https://test/get",
			Status: 200,
		}, cdp.MonotonicTime(float64(time.Now().UnixNano())/1e9))

		got := make(chan *Response, 1)
		go func() {
			req.WaitForResponse()
			got <- req.Response()
		}()

		select {
		case r := <-got:
			t.Fatalf("WaitForResponse returned before the response arrived: %v", r)
		case <-time.After(50 * time.Millisecond):
		}

		req.setResponse(resp)

		select {
		case r := <-got:
			require.Same(t, resp, r)
		case <-time.After(time.Second):
			t.Fatal("WaitForResponse did not return after the response arrived")
		}
	})

	t.Run("returns_nil_when_request_fails_without_response", func(t *testing.T) {
		t.Parallel()

		vu := k6test.NewVU(t)
		vu.ActivateVU()
		req := newTestRequest(t, vu.Context())

		got := make(chan *Response, 1)
		go func() {
			req.WaitForResponse()
			got <- req.Response()
		}()

		req.setErrorText("net::ERR_FAILED")
		req.markResponseSettled()

		select {
		case r := <-got:
			assert.Nil(t, r)
		case <-time.After(time.Second):
			t.Fatal("WaitForResponse did not return after the request failed")
		}
	})

	t.Run("returns_immediately_when_response_already_present", func(t *testing.T) {
		t.Parallel()

		vu := k6test.NewVU(t)
		vu.ActivateVU()
		req := newTestRequest(t, vu.Context())
		resp := NewHTTPResponse(vu.Context(), req, &network.Response{
			URL:    "https://test/get",
			Status: 200,
		}, cdp.MonotonicTime(float64(time.Now().UnixNano())/1e9))
		req.setResponse(resp)

		done := make(chan struct{})
		go func() {
			req.WaitForResponse()
			close(done)
		}()

		select {
		case <-done:
			assert.Same(t, resp, req.Response())
		case <-time.After(time.Second):
			t.Fatal("WaitForResponse blocked even though the response was already present")
		}
	})

	t.Run("unblocks_when_request_context_is_cancelled", func(t *testing.T) {
		t.Parallel()

		vu := k6test.NewVU(t)
		vu.ActivateVU()
		ctx, cancel := context.WithCancel(vu.Context())
		req := newTestRequest(t, ctx)

		done := make(chan struct{})
		go func() {
			req.WaitForResponse()
			close(done)
		}()

		cancel()

		select {
		case <-done:
			assert.Nil(t, req.Response())
		case <-time.After(time.Second):
			t.Fatal("WaitForResponse did not return after context cancellation")
		}
	})
}

func TestResponse(t *testing.T) {
	t.Parallel()

	ts := cdp.MonotonicTime(float64(time.Now().UnixNano()) / 1e9)
	headers := map[string]any{"key": "value"}
	vu := k6test.NewVU(t)
	vu.ActivateVU()
	req := &Request{
		offset: 0,
	}
	res := NewHTTPResponse(vu.Context(), req, &network.Response{
		URL:     "https://test/post",
		Headers: network.Headers(headers),
	}, ts)

	t.Run("HeaderValue()_key", func(t *testing.T) {
		t.Parallel()

		got, ok := res.HeaderValue("key")
		assert.True(t, ok)
		assert.Equal(t, "value", got)
	})

	t.Run("HeaderValue()_KEY", func(t *testing.T) {
		t.Parallel()

		got, ok := res.HeaderValue("KEY")
		assert.True(t, ok)
		assert.Equal(t, "value", got)
	})
}

func TestResponseHeaderValuesExtraInfo(t *testing.T) {
	t.Parallel()

	ts := cdp.MonotonicTime(float64(time.Now().UnixNano()) / 1e9)
	vu := k6test.NewVU(t)
	vu.ActivateVU()
	req := &Request{
		offset: 0,
	}
	res := NewHTTPResponse(vu.Context(), req, &network.Response{
		URL:     "https://test/post",
		Headers: network.Headers(map[string]any{"content-type": "text/plain"}),
	}, ts)

	// Simulate the raw wire headers arriving via responseReceivedExtraInfo,
	// where a multi-valued header (Set-Cookie) is carried as separate values.
	res.addExtraHeaders(map[string][]string{
		"Set-Cookie": {"a=1; Path=/", "b=2; Path=/"},
	})

	t.Run("AllHeaders()_joins_multivalue_with_newline", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "a=1; Path=/\nb=2; Path=/", res.AllHeaders()["set-cookie"])
	})

	t.Run("HeaderValues()_splits_multivalue", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, []string{"a=1; Path=/", "b=2; Path=/"}, res.HeaderValues("set-cookie"))
	})

	t.Run("HeaderValues()_is_case_insensitive", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, []string{"a=1; Path=/", "b=2; Path=/"}, res.HeaderValues("Set-Cookie"))
	})

	t.Run("HeadersArray()_keeps_values_separate", func(t *testing.T) {
		t.Parallel()
		var cookies []string
		for _, h := range res.HeadersArray() {
			if strings.EqualFold(h.Name, "Set-Cookie") {
				cookies = append(cookies, h.Value)
			}
		}
		assert.ElementsMatch(t, []string{"a=1; Path=/", "b=2; Path=/"}, cookies)
	})
}

func TestValidateResourceType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: ResourceTypeDocument, input: network.ResourceTypeDocument.String(), want: ResourceTypeDocument},
		{name: ResourceTypeStylesheet, input: network.ResourceTypeStylesheet.String(), want: ResourceTypeStylesheet},
		{name: ResourceTypeImage, input: network.ResourceTypeImage.String(), want: ResourceTypeImage},
		{name: ResourceTypeMedia, input: network.ResourceTypeMedia.String(), want: ResourceTypeMedia},
		{name: ResourceTypeFont, input: network.ResourceTypeFont.String(), want: ResourceTypeFont},
		{name: ResourceTypeScript, input: network.ResourceTypeScript.String(), want: ResourceTypeScript},
		{name: ResourceTypeTextTrack, input: network.ResourceTypeTextTrack.String(), want: ResourceTypeTextTrack},
		{name: ResourceTypeXHR, input: network.ResourceTypeXHR.String(), want: ResourceTypeXHR},
		{name: ResourceTypeFetch, input: network.ResourceTypeFetch.String(), want: ResourceTypeFetch},
		{name: ResourceTypePrefetch, input: network.ResourceTypePrefetch.String(), want: ResourceTypePrefetch},
		{name: ResourceTypeEventSource, input: network.ResourceTypeEventSource.String(), want: ResourceTypeEventSource},
		{name: ResourceTypeWebSocket, input: network.ResourceTypeWebSocket.String(), want: ResourceTypeWebSocket},
		{name: ResourceTypeManifest, input: network.ResourceTypeManifest.String(), want: ResourceTypeManifest},
		{name: ResourceTypeSignedExchange, input: network.ResourceTypeSignedExchange.String(), want: ResourceTypeSignedExchange},
		{name: ResourceTypePing, input: network.ResourceTypePing.String(), want: ResourceTypePing},
		{name: ResourceTypeCSPViolationReport, input: network.ResourceTypeCSPViolationReport.String(), want: ResourceTypeCSPViolationReport},
		{name: ResourceTypePreflight, input: network.ResourceTypePreflight.String(), want: ResourceTypePreflight},
		{name: ResourceTypeOther, input: network.ResourceTypeOther.String(), want: ResourceTypeOther},
		{name: "fake", input: "fake", want: ResourceTypeUnknown},
		{name: "amended_existing", input: strings.ToLower(network.ResourceTypeOther.String()), want: ResourceTypeUnknown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := validateResourceType(log.NewNullLogger(), tt.input)
			assert.Equal(t, tt.want, got)
		})
	}
}
