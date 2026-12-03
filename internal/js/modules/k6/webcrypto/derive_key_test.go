package webcrypto_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.k6.io/k6/v2/js/modulestest"
)

// deriveKeyScript calls deriveKey with PBKDF2 and the base key built by the %s expression,
// and stores the error it rejects with on globalThis.
const deriveKeyScript = `
	(async function () {
		try {
			const baseKey = await (async () => %s)();
			const params = { name: "PBKDF2", hash: "SHA-256", salt: new Uint8Array(16), iterations: 1000 };
			await crypto.subtle.deriveKey(params, baseKey, { name: "AES-GCM", length: 256 }, true, ["encrypt"]);
			globalThis.result = "derived";
		} catch (e) {
			globalThis.error = e.name;
			globalThis.message = e.message;
		}
	})();
`

// TestDeriveKeyInvalidBaseKey asserts that deriveKey rejects an invalid base key with the
// error the specification asks for, instead of panicking in the background and crashing k6.
//
// See https://github.com/grafana/k6/issues/6523
func TestDeriveKeyInvalidBaseKey(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		baseKey     string
		wantName    string
		wantMessage string
	}{
		{
			name:        "undefined",
			baseKey:     "undefined",
			wantName:    "TypeError",
			wantMessage: "null or undefined",
		},
		{
			name:        "null",
			baseKey:     "null",
			wantName:    "TypeError",
			wantMessage: "null or undefined",
		},
		{
			name: "algorithm mismatch",
			baseKey: `crypto.subtle.generateKey(
				{ name: "ECDH", namedCurve: "P-256" }, true, ["deriveKey"]).then(kp => kp.privateKey)`,
			wantName:    "InvalidAccessError",
			wantMessage: "algorithm name does not match baseKey algorithm name",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rt := modulestest.NewRuntime(t)
			_, err := rt.RunOnEventLoop(fmt.Sprintf(deriveKeyScript, tc.baseKey))
			require.NoError(t, err)

			vm := rt.VU.Runtime()
			require.Nil(t, vm.Get("result"), "deriveKey was expected to fail")
			require.NotNil(t, vm.Get("error"), "deriveKey was expected to fail")
			assert.Equal(t, tc.wantName, vm.Get("error").String())
			assert.Contains(t, vm.Get("message").String(), tc.wantMessage)
		})
	}
}
