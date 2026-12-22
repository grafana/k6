// Note: this test lives in the webcrypto_test package because js/modulestest
// imports webcrypto, so an in-package test would create an import cycle.
package webcrypto_test

import (
	"fmt"
	"testing"

	"github.com/grafana/sobek"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.k6.io/k6/v2/js/modulestest"
)

// catchScript runs the given statements and reports what the script saw, so the
// assertions can look at the thrown value the way a user's test would, instead
// of at the Go error RunString wraps it in.
const catchScript = `
	(function () {
		try {
			%s
			return { threw: false };
		} catch (e) {
			return { threw: true, isTypeError: e instanceof TypeError, text: String(e) };
		}
	})()
`

// TestGetRandomValuesRejectsBadInput asserts that bad input to
// crypto.getRandomValues() is reported to the script as a catchable error,
// instead of taking the whole k6 process down with a Go panic.
//
// See https://github.com/grafana/k6/issues/6320
func TestGetRandomValuesRejectsBadInput(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name   string
		script string
		// wantTypeError is true when the script should see a genuine ECMAScript
		// TypeError, so that `e instanceof TypeError` holds the way it does in
		// browsers and in Node. The WebCrypto error names are not ECMAScript
		// errors, so they are reported as GoError instead.
		wantTypeError bool
		// wantMessage is a substring of the thrown value's string form.
		wantMessage string
	}{
		{
			// GetRandomValues receives a nil sobek.Value, and IsInstanceOf
			// dereferences it. The WebIDL argument is required, so browsers
			// throw a TypeError here.
			name:          "no argument",
			script:        `crypto.getRandomValues()`,
			wantTypeError: true,
			wantMessage:   "typedArray parameter is required",
		},
		{
			// A nullish argument already threw a TypeError before the check
			// that fixes the case above existed, so it has to keep throwing
			// one, or scripts branching on `e instanceof TypeError` break.
			name:          "null argument",
			script:        `crypto.getRandomValues(null)`,
			wantTypeError: true,
			wantMessage:   "typedArray parameter is required",
		},
		{
			name:          "undefined argument",
			script:        `crypto.getRandomValues(undefined)`,
			wantTypeError: true,
			wantMessage:   "typedArray parameter is required",
		},
		{
			// Not an ArrayBufferView at all. Today k6 reports this as a
			// TypeMismatchError, which the spec reserves for views of the
			// wrong element type (Float32Array, DataView, ...). Left as it is,
			// since it never panicked and changing it is a separate concern.
			name:          "not a TypedArray",
			script:        `crypto.getRandomValues({})`,
			wantTypeError: false,
			wantMessage:   "TypeMismatchError",
		},
		{
			// The array is a real Uint8Array, so the element type is fine,
			// but make([]byte, -1) panics.
			name: "length overridden with a negative value",
			script: `
				const a = new Uint8Array(4);
				Object.defineProperty(a, "length", { value: -1 });
				crypto.getRandomValues(a);
			`,
			wantTypeError: true,
			wantMessage:   "typedArray parameter's length is negative",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// NewRuntime already calls webcrypto.SetupGlobally, so the
			// crypto object is available as a global.
			rt := modulestest.NewRuntime(t)

			var (
				got sobek.Value
				err error
			)
			require.NotPanics(t, func() {
				got, err = rt.VU.Runtime().RunString(fmt.Sprintf(catchScript, tc.script))
			})
			require.NoError(t, err)

			result := got.ToObject(rt.VU.Runtime())
			require.True(t, result.Get("threw").ToBoolean(), "the script was expected to throw")
			assert.Equal(t, tc.wantTypeError, result.Get("isTypeError").ToBoolean())
			assert.Contains(t, result.Get("text").String(), tc.wantMessage)
		})
	}
}

// TestGetRandomValuesFillsEveryBit asserts that each element of a 16- or 32-bit
// array carries as many random bits as it has room for, instead of only the
// eight bits of its lowest byte.
//
// See https://github.com/grafana/k6/issues/6318
func TestGetRandomValuesFillsEveryBit(t *testing.T) {
	t.Parallel()

	// Reading 256 elements makes a pass where every element of a wider type
	// happens to land in [0, 255] impossible in practice: for 16-bit elements
	// that run has a probability of 2**-2048.
	const script = `
		(function () {
			const a = new %s(256);
			crypto.getRandomValues(a);
			return { min: Math.min(...a), max: Math.max(...a) };
		})()
	`

	testCases := []struct {
		arrayType string
		// low and high bound the element type, as a script sees its values.
		low, high float64
		// wantAboveAByte holds for element types with room for more than eight
		// bits, where values confined to [0, 255] mean the rest of each
		// element was left as zero.
		wantAboveAByte bool
		// wantNegative holds for the signed types, which take their share of
		// negative values once every bit is random.
		wantNegative bool
	}{
		{arrayType: "Int8Array", low: -128, high: 127, wantNegative: true},
		{arrayType: "Uint8Array", low: 0, high: 255},
		{arrayType: "Uint8ClampedArray", low: 0, high: 255},
		{arrayType: "Int16Array", low: -32768, high: 32767, wantAboveAByte: true, wantNegative: true},
		{arrayType: "Uint16Array", low: 0, high: 65535, wantAboveAByte: true},
		{arrayType: "Int32Array", low: -2147483648, high: 2147483647, wantAboveAByte: true, wantNegative: true},
		{arrayType: "Uint32Array", low: 0, high: 4294967295, wantAboveAByte: true},
	}

	for _, tc := range testCases {
		t.Run(tc.arrayType, func(t *testing.T) {
			t.Parallel()

			rt := modulestest.NewRuntime(t)

			got, err := rt.VU.Runtime().RunString(fmt.Sprintf(script, tc.arrayType))
			require.NoError(t, err)

			result := got.ToObject(rt.VU.Runtime())
			minimum := result.Get("min").ToFloat()
			maximum := result.Get("max").ToFloat()

			assert.GreaterOrEqual(t, minimum, tc.low, "a value underflowed the element type")
			assert.LessOrEqual(t, maximum, tc.high, "a value overflowed the element type")

			if tc.wantAboveAByte {
				assert.Greater(t, maximum, float64(255), "every element stayed within one byte")
			}
			if tc.wantNegative {
				assert.Less(t, minimum, float64(0), "no element was negative")
			}
		})
	}
}
