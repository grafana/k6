package http

import (
	"fmt"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.k6.io/k6/v2/internal/lib/testutils"
	"go.k6.io/k6/v2/metrics"
)

const invalidURLerr = `invalid URL: parse "https:// invalidurl.com": invalid character " " in host name`

func TestBatchError(t *testing.T) {
	t.Parallel()
	testCases := []struct {
		name, code, expErr string
		throw              bool
	}{
		{
			name: "no arg", code: ``,
			expErr: `no argument was provided to http.batch()`, throw: true,
		},
		{
			name: "invalid null arg", code: `null`,
			expErr: `invalid http.batch() argument type <nil>`, throw: true,
		},
		{
			name: "invalid undefined arg", code: `undefined`,
			expErr: `invalid http.batch() argument type <nil>`, throw: true,
		},
		{
			name: "invalid string arg", code: `"https://somevalidurl.com"`,
			expErr: `invalid http.batch() argument type string`, throw: true,
		},
		{
			name: "invalid URL short", code: `["https:// invalidurl.com"]`,
			expErr: invalidURLerr, throw: true,
		},
		{
			name: "invalid URL short no throw", code: `["https:// invalidurl.com"]`,
			expErr: invalidURLerr, throw: false,
		},
		{
			name: "invalid URL array", code: `[ ["GET", "https:// invalidurl.com"] ]`,
			expErr: invalidURLerr, throw: true,
		},
		{
			name: "invalid URL array no throw", code: `[ ["GET", "https:// invalidurl.com"] ]`,
			expErr: invalidURLerr, throw: false,
		},
		{
			name: "invalid URL object", code: `[ {method: "GET", url: "https:// invalidurl.com"} ]`,
			expErr: invalidURLerr, throw: true,
		},
		{
			name: "invalid object no throw", code: `[ {method: "GET", url: "https:// invalidurl.com"} ]`,
			expErr: invalidURLerr, throw: false,
		},
		{
			name: "object no url key", code: `[ {method: "GET"} ]`,
			expErr: `batch request 0 doesn't have a url key`, throw: true,
		},
		{
			name: "multiple arguments", code: `["GET", "https://test.k6.io"],["GET", "https://test.k6.io"]`,
			expErr: `http.batch() accepts only an array or an object of requests`, throw: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestCase(t)
			state := ts.runtime.VU.State()
			rt := ts.runtime.VU.Runtime()
			oldThrow := state.Options.Throw.Bool
			state.Options.Throw.Bool = tc.throw
			defer func() { state.Options.Throw.Bool = oldThrow }()

			ret, err := rt.RunString(fmt.Sprintf(`
						(function(){
							var r = http.batch(%s);
							if (r.length !== 1) throw new Error('unexpected responses length: '+r.length);
							return {error: r[0].error, error_code: r[0].error_code};
						})()`, tc.code))
			if tc.throw {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.expErr)
				require.Nil(t, ret)
			} else {
				require.NoError(t, err)
				require.NotNil(t, ret)
				var retobj map[string]any
				var ok bool
				if retobj, ok = ret.Export().(map[string]any); !ok {
					require.Fail(t, "got wrong return object: %#+v", retobj)
				}
				require.Equal(t, int64(1020), retobj["error_code"])
				require.Equal(t, invalidURLerr, retobj["error"])

				logEntry := ts.hook.LastEntry()
				require.NotNil(t, logEntry)
				assert.Equal(t, logrus.WarnLevel, logEntry.Level)
				e, ok := logEntry.Data["error"].(error)
				require.True(t, ok)
				assert.ErrorContains(t, e, tc.expErr)
				assert.Equal(t, "A batch request failed", logEntry.Message)
			}
		})
	}
}

func TestBatchErrorNoPanic(t *testing.T) {
	t.Parallel()
	testCases := []struct{ name, code string }{
		{
			name: "array", code: `[
						["GET", "https:// invalidurl.com"],
						["GET", "HTTPBIN_URL/get"],
					]`,
		},
		{
			name: "object", code: `[
						{method: "GET", url: "https:// invalidurl.com"},
						{method: "GET", url: "HTTPBIN_URL/get"},
					]`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestCase(t)
			tb := ts.tb
			state := ts.runtime.VU.State()
			rt := ts.runtime.VU.Runtime()
			sr := tb.Replacer.Replace
			oldThrow := state.Options.Throw.Bool
			state.Options.Throw.Bool = false
			defer func() { state.Options.Throw.Bool = oldThrow }()

			ret, err := rt.RunString(sr(fmt.Sprintf(`
						(function(){
							var r = http.batch(%s);
							if (r.length !== 2) throw new Error('unexpected responses length: '+r.length);
							if (r[1] === null) throw new Error('expected response at index 1 to be non-null');
							if (r[1].status !== 200) throw new Error('expected successful response, got '+r[1].status);
							r[0].html();
							r[0].json();
	            		    return r[0].error_code; // not reached because of json()
						})()
					`, tc.code)))
			require.Error(t, err)
			assert.Nil(t, ret)
			assert.Contains(t, err.Error(), "unexpected end of JSON input")
			warnEntries := testutils.FilterEntries(ts.hook.Drain(), logrus.WarnLevel, "A batch request failed")
			require.NotEmpty(t, warnEntries)
			e, ok := warnEntries[0].Data["error"].(error)
			require.True(t, ok)
			assert.ErrorContains(t, e, invalidURLerr)
		})
	}
}

func TestBatchContinuesAfterParseError(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		code       string
		metricURLs []string
		warnCount  int
	}{
		{
			name: "array of arrays",
			code: `
				var res = http.batch([
					["GET", "HTTPBIN_URL/get?r=first"],
					["GET", "https:// invalidurl.com"],
					["GET", "HTTPBIN_URL/get?r=second"],
				]);
				if (res.length !== 3) throw new Error("unexpected responses length: " + res.length);
				if (res[0].status != 200) throw new Error("expected first request to succeed, got " + res[0].status);
				if (res[0].json().args.r != "first") throw new Error("wrong first response: " + res[0].body);
				if (res[1].error_code != 1020) throw new Error("expected parse error, got " + res[1].error_code);
				if (res[1].error.indexOf("invalid URL") === -1) throw new Error("unexpected error: " + res[1].error);
				if (res[1].status != 0) throw new Error("expected failed parse to keep status 0, got " + res[1].status);
				if (res[2].status != 200) throw new Error("expected second request to succeed, got " + res[2].status);
				if (res[2].json().args.r != "second") throw new Error("wrong second response: " + res[2].body);
			`,
			metricURLs: []string{"HTTPBIN_URL/get?r=first", "HTTPBIN_URL/get?r=second"},
			warnCount:  1,
		},
		{
			name: "array of objects",
			code: `
				var res = http.batch([
					{method: "GET", url: "HTTPBIN_URL/get?r=obj1"},
					{method: "GET", url: "https:// invalidurl.com"},
					{method: "GET", url: "HTTPBIN_URL/get?r=obj2"},
				]);
				if (res.length !== 3) throw new Error("unexpected responses length: " + res.length);
				if (res[0].status != 200) throw new Error("expected first request to succeed, got " + res[0].status);
				if (res[1].error_code != 1020) throw new Error("expected parse error, got " + res[1].error_code);
				if (res[2].status != 200) throw new Error("expected third request to succeed, got " + res[2].status);
			`,
			metricURLs: []string{"HTTPBIN_URL/get?r=obj1", "HTTPBIN_URL/get?r=obj2"},
			warnCount:  1,
		},
		{
			name: "array of URL strings",
			code: `
				var res = http.batch([
					"HTTPBIN_URL/get?r=short1",
					"https:// invalidurl.com",
					"HTTPBIN_URL/get?r=short2",
				]);
				if (res.length !== 3) throw new Error("unexpected responses length: " + res.length);
				if (res[0].status != 200) throw new Error("expected first request to succeed, got " + res[0].status);
				if (res[1].error_code != 1020) throw new Error("expected parse error, got " + res[1].error_code);
				if (res[2].status != 200) throw new Error("expected third request to succeed, got " + res[2].status);
			`,
			metricURLs: []string{"HTTPBIN_URL/get?r=short1", "HTTPBIN_URL/get?r=short2"},
			warnCount:  1,
		},
		{
			name: "named object",
			code: `
				var res = http.batch({
					good: ["GET", "HTTPBIN_URL/get?r=good"],
					bad: ["GET", "https:// invalidurl.com"],
					alsogood: "HTTPBIN_URL/get?r=alsogood",
					missing: {method: "GET"},
				});
				if (Object.keys(res).length !== 4) throw new Error("unexpected response keys: " + Object.keys(res));
				if (res.good.status != 200) throw new Error("expected good request to succeed, got " + res.good.status);
				if (res.good.json().args.r != "good") throw new Error("wrong good response: " + res.good.body);
				if (res.alsogood.status != 200) throw new Error("expected alsogood request to succeed, got " + res.alsogood.status);
				if (res.bad.error_code != 1020) throw new Error("expected parse error, got " + res.bad.error_code);
				if (res.missing.error.indexOf("doesn't have a url key") === -1) {
					throw new Error("expected missing url error, got " + res.missing.error);
				}
			`,
			metricURLs: []string{"HTTPBIN_URL/get?r=good", "HTTPBIN_URL/get?r=alsogood"},
			warnCount:  2,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestCase(t)
			tb := ts.tb
			samples := ts.samples
			rt := ts.runtime.VU.Runtime()
			state := ts.runtime.VU.State()
			sr := tb.Replacer.Replace

			oldThrow := state.Options.Throw.Bool
			state.Options.Throw.Bool = false
			defer func() { state.Options.Throw.Bool = oldThrow }()

			_, err := rt.RunString(sr(tc.code))
			require.NoError(t, err)

			warnEntries := testutils.FilterEntries(ts.hook.Drain(), logrus.WarnLevel, "A batch request failed")
			require.Len(t, warnEntries, tc.warnCount)

			bufSamples := metrics.GetBufferedSamples(samples)
			for _, metricURL := range tc.metricURLs {
				assertRequestMetricsEmitted(t, bufSamples, "GET", sr(metricURL), 200, "")
			}
		})
	}
}

func TestBatchThrowAfterParseError(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		code      string
		metricURL string
		expErr    string
	}{
		{
			name: "array",
			code: `http.batch([
				["GET", "HTTPBIN_URL/get?r=throw-array"],
				["GET", "https:// invalidurl.com"],
			]);`,
			metricURL: "HTTPBIN_URL/get?r=throw-array",
			expErr:    invalidURLerr,
		},
		{
			name: "named object",
			code: `http.batch({
				good: ["GET", "HTTPBIN_URL/get?r=throw-object"],
				bad: ["GET", "https:// invalidurl.com"],
			});`,
			metricURL: "HTTPBIN_URL/get?r=throw-object",
			expErr:    invalidURLerr,
		},
		{
			name: "named object first sorted key",
			code: `http.batch({
				zeta: ["GET", "https:// invalidurl.com"],
				good: ["GET", "HTTPBIN_URL/get?r=throw-object-sorted"],
				alpha: {method: "GET"},
			});`,
			metricURL: "HTTPBIN_URL/get?r=throw-object-sorted",
			expErr:    "batch request alpha doesn't have a url key",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestCase(t)
			tb := ts.tb
			samples := ts.samples
			rt := ts.runtime.VU.Runtime()
			sr := tb.Replacer.Replace

			_, err := rt.RunString(sr(tc.code))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.expErr)

			bufSamples := metrics.GetBufferedSamples(samples)
			assertRequestMetricsEmitted(t, bufSamples, "GET", sr(tc.metricURL), 200, "")
		})
	}
}

func TestBatchAllEntriesFailToParse(t *testing.T) {
	t.Parallel()
	ts := newTestCase(t)
	rt := ts.runtime.VU.Runtime()
	state := ts.runtime.VU.State()

	oldThrow := state.Options.Throw.Bool
	state.Options.Throw.Bool = false
	defer func() { state.Options.Throw.Bool = oldThrow }()

	ret, err := rt.RunString(`
		(function() {
			var res = http.batch([
				["GET", "https:// invalidurl.com"],
				{method: "GET"},
			]);
			if (res.length !== 2) throw new Error("unexpected responses length: " + res.length);
			return {
				first_code: res[0].error_code,
				first_error: res[0].error,
				second_error: res[1].error,
			};
		})()
	`)
	require.NoError(t, err)
	retobj, ok := ret.Export().(map[string]any)
	require.True(t, ok)
	require.Equal(t, int64(1020), retobj["first_code"])
	require.Equal(t, invalidURLerr, retobj["first_error"])
	require.Contains(t, retobj["second_error"], "doesn't have a url key")

	warnEntries := testutils.FilterEntries(ts.hook.Drain(), logrus.WarnLevel, "A batch request failed")
	require.Len(t, warnEntries, 2)
	assert.Equal(t, 0, warnEntries[0].Data["index"])
	assert.Equal(t, 1, warnEntries[1].Data["index"])
}

func TestBatchLogsEveryParseError(t *testing.T) {
	t.Parallel()

	t.Run("array", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		rt := ts.runtime.VU.Runtime()
		state := ts.runtime.VU.State()
		sr := tb.Replacer.Replace

		oldThrow := state.Options.Throw.Bool
		state.Options.Throw.Bool = false
		defer func() { state.Options.Throw.Bool = oldThrow }()

		_, err := rt.RunString(sr(`
			var res = http.batch([
				["GET", "https:// invalidurl.com"],
				["GET", "HTTPBIN_URL/get?r=log-array"],
				{method: "GET"},
			]);
			if (res.length !== 3) throw new Error("unexpected responses length: " + res.length);
			if (res[1].status != 200) throw new Error("expected valid request to succeed, got " + res[1].status);
		`))
		require.NoError(t, err)

		warnEntries := testutils.FilterEntries(ts.hook.Drain(), logrus.WarnLevel, "A batch request failed")
		require.Len(t, warnEntries, 2)

		require.Equal(t, 0, warnEntries[0].Data["index"])
		e, ok := warnEntries[0].Data["error"].(error)
		require.True(t, ok)
		assert.ErrorContains(t, e, invalidURLerr)

		require.Equal(t, 2, warnEntries[1].Data["index"])
		e, ok = warnEntries[1].Data["error"].(error)
		require.True(t, ok)
		assert.ErrorContains(t, e, "batch request 2 doesn't have a url key")
	})

	t.Run("named object", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		rt := ts.runtime.VU.Runtime()
		state := ts.runtime.VU.State()
		sr := tb.Replacer.Replace

		oldThrow := state.Options.Throw.Bool
		state.Options.Throw.Bool = false
		defer func() { state.Options.Throw.Bool = oldThrow }()

		const iterations = 20
		var firstKeys []string
		for i := range iterations {
			_, err := rt.RunString(sr(`
				var res = http.batch({
					zeta: ["GET", "https:// invalidurl.com"],
					good: ["GET", "HTTPBIN_URL/get?r=log-object"],
					alpha: {method: "GET"},
					mid: ["GET", "https:// alsoinvalid.com"],
				});
				if (Object.keys(res).length !== 4) throw new Error("unexpected response keys: " + Object.keys(res));
				if (res.good.status != 200) throw new Error("expected valid request to succeed, got " + res.good.status);
			`))
			require.NoError(t, err)

			warnEntries := testutils.FilterEntries(ts.hook.Drain(), logrus.WarnLevel, "A batch request failed")
			require.Len(t, warnEntries, 3)

			keys := make([]string, 0, len(warnEntries))
			for _, entry := range warnEntries {
				key, ok := entry.Data["key"].(string)
				require.True(t, ok)
				keys = append(keys, key)
			}
			require.Equal(t, []string{"alpha", "mid", "zeta"}, keys)

			e, ok := warnEntries[0].Data["error"].(error)
			require.True(t, ok)
			assert.ErrorContains(t, e, "batch request alpha doesn't have a url key")
			e, ok = warnEntries[1].Data["error"].(error)
			require.True(t, ok)
			assert.ErrorContains(t, e, "invalid URL")
			e, ok = warnEntries[2].Data["error"].(error)
			require.True(t, ok)
			assert.ErrorContains(t, e, invalidURLerr)

			if i == 0 {
				firstKeys = keys
			} else {
				require.Equal(t, firstKeys, keys)
			}
		}
	})
}

func TestBatchGet(t *testing.T) {
	t.Parallel()

	t.Run("Simple", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		_, err := rt.RunString(sr(`
		{
			let reqs = [
				["GET", "HTTPBIN_URL/"],
				["GET", "HTTPBIN_IP_URL/"],
			];
			let res = http.batch(reqs);
			for (var key in res) {
				if (res[key].status != 200) { throw new Error("wrong status: " + res[key].status); }
				if (res[key].url != reqs[key][1]) { throw new Error("wrong url: " + res[key].url); }
			}
		}`))
		require.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_IP_URL/"), 200, "")
	})

	t.Run("Tagged", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		_, err := rt.RunString(sr(`
			{
				let fragment = "get";
				let reqs = [
					["GET", http.url` + "`" + `HTTPBIN_URL/${fragment}` + "`" + `],
					["GET", http.url` + "`" + `HTTPBIN_IP_URL/` + "`" + `],
				];
				let res = http.batch(reqs);
				for (var key in res) {
					if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
					if (res[key].url != reqs[key][1].url) { throw new Error("wrong url: " + key + ": " + res[key].url + " != " + reqs[key][1].url); }
				}
			}`))
		assert.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/${}"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_IP_URL/"), 200, "")
	})

	t.Run("Shorthand", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		_, err := rt.RunString(sr(`
			{
				let reqs = [
					"HTTPBIN_URL/",
					"HTTPBIN_IP_URL/",
				];
				let res = http.batch(reqs);
				for (var key in res) {
					if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
					if (res[key].url != reqs[key]) { throw new Error("wrong url: " + key + ": " + res[key].url); }
				}
			}`))
		assert.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_IP_URL/"), 200, "")
	})

	t.Run("ShorthandTagged", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		_, err := rt.RunString(sr(`
				{
					let fragment = "get";
					let reqs = [
						http.url` + "`" + `HTTPBIN_URL/${fragment}` + "`" + `,
						http.url` + "`" + `HTTPBIN_IP_URL/` + "`" + `,
					];
					let res = http.batch(reqs);
					for (var key in res) {
						if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
						if (res[key].url != reqs[key].url) { throw new Error("wrong url: " + key + ": " + res[key].url + " != " + reqs[key].url); }
					}
				}`))
		assert.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/${}"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_IP_URL/"), 200, "")
	})

	t.Run("ObjectForm", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		_, err := rt.RunString(sr(`
			{
				let reqs = [
					{ method: "GET", url: "HTTPBIN_URL/" },
					{ url: "HTTPBIN_IP_URL/", method: "GET"},
				];
				let res = http.batch(reqs);
				for (var key in res) {
					if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
					if (res[key].url != reqs[key].url) { throw new Error("wrong url: " + key + ": " + res[key].url + " != " + reqs[key].url); }
				}
			}`))
		assert.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_IP_URL/"), 200, "")
	})

	t.Run("ObjectKeys", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		_, err := rt.RunString(sr(`
				var reqs = {
					shorthand: "HTTPBIN_URL/get?r=shorthand",
					arr: ["GET", "HTTPBIN_URL/get?r=arr", null, {tags: {name: 'arr'}}],
					obj1: { method: "GET", url: "HTTPBIN_URL/get?r=obj1" },
					obj2: { url: "HTTPBIN_URL/get?r=obj2", params: {tags: {name: 'obj2'}}, method: "GET"},
				};
				var res = http.batch(reqs);
				for (var key in res) {
					if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
					if (res[key].json().args.r != key) { throw new Error("wrong request id: " + key); }
				}`))
		assert.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/get?r=shorthand"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", "arr", 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", sr("HTTPBIN_URL/get?r=obj1"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "GET", "obj2", 200, "")
	})

	t.Run("BodyAndParams", func(t *testing.T) {
		t.Parallel()
		ts := newTestCase(t)
		tb := ts.tb
		samples := ts.samples
		rt := ts.runtime.VU.Runtime()
		sr := tb.Replacer.Replace
		testStr := "testbody"
		require.NoError(t, rt.Set("someStrFile", testStr))
		require.NoError(t, rt.Set("someBinFile", []byte(testStr)))

		_, err := rt.RunString(sr(`
					var reqs = [
						["POST", "HTTPBIN_URL/post", "testbody"],
						["POST", "HTTPBIN_URL/post", someStrFile],
						["POST", "HTTPBIN_URL/post", someBinFile],
						{
							method: "POST",
							url: "HTTPBIN_URL/post",
							test: "test1",
							body: "testbody",
						}, {
							body: someBinFile,
							url: "HTTPBIN_IP_URL/post",
							params: { tags: { name: "myname" } },
							method: "POST",
						}, {
							method: "POST",
							url: "HTTPBIN_IP_URL/post",
							body: {
								hello: "world!",
							},
							params: {
								tags: { name: "myname" },
								headers: { "Content-Type": "application/x-www-form-urlencoded" },
							},
						},
					];
					var res = http.batch(reqs);
					for (var key in res) {
						if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
						if (res[key].json().data != "data:application/octet-stream;base64,dGVzdGJvZHk=" && res[key].json().form.hello != "world!") { throw new Error("wrong response for " + key + ": " + res[key].body); }
					}`))
		assert.NoError(t, err)
		bufSamples := metrics.GetBufferedSamples(samples)
		assertRequestMetricsEmitted(t, bufSamples, "POST", sr("HTTPBIN_URL/post"), 200, "")
		assertRequestMetricsEmitted(t, bufSamples, "POST", "myname", 200, "")
	})
}

func TestBatchPost(t *testing.T) {
	t.Parallel()
	ts := newTestCase(t)
	tb := ts.tb
	samples := ts.samples
	rt := ts.runtime.VU.Runtime()
	sr := tb.Replacer.Replace
	_, err := rt.RunString(sr(`
			var res = http.batch([ ["POST", "HTTPBIN_URL/post", { key: "value" }] ]);
			for (var key in res) {
				if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
				if (res[key].json().form.key != "value") { throw new Error("wrong form: " + key + ": " + JSON.stringify(res[key].json().form)); }
			}`))
	assert.NoError(t, err)
	assertRequestMetricsEmitted(t, metrics.GetBufferedSamples(samples), "POST", sr("HTTPBIN_URL/post"), 200, "")
}

func TestBatchPut(t *testing.T) {
	t.Parallel()
	ts := newTestCase(t)
	tb := ts.tb
	samples := ts.samples
	rt := ts.runtime.VU.Runtime()
	sr := tb.Replacer.Replace
	_, err := rt.RunString(sr(`
			var res = http.batch([ ["PUT", "HTTPBIN_URL/put", { key: "value" }] ]);
			for (var key in res) {
				if (res[key].status != 200) { throw new Error("wrong status: " + key + ": " + res[key].status); }
				if (res[key].json().form.key != "value") { throw new Error("wrong form: " + key + ": " + JSON.stringify(res[key].json().form)); }
			}`))
	assert.NoError(t, err)
	assertRequestMetricsEmitted(t, metrics.GetBufferedSamples(samples), "PUT", sr("HTTPBIN_URL/put"), 200, "")
}
