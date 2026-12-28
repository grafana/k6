package webcrypto_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.k6.io/k6/v2/js/modulestest"
)

// algorithmParamsScript runs the %s body, which mutates a buffer passed in the algorithm
// parameters right after the call, and returns what the pending call produced (mutated)
// and what the same call produces with the original bytes (want).
const algorithmParamsScript = `
	const hex = (b) => Array.from(new Uint8Array(b), (x) => x.toString(16).padStart(2, "0")).join("");

	(async function () {
		try {
			const [mutated, want] = await (async () => { %s })();
			globalThis.mutated = mutated;
			globalThis.want = want;
		} catch (e) {
			globalThis.error = String(e);
		}
	})();
`

// TestAlgorithmParamsAreCopied asserts that the buffers passed in the algorithm parameters
// are copied when the method is called, so changing them while the promise is pending has
// no effect, as the specification requires.
//
// See https://github.com/grafana/k6/issues/6319
func TestAlgorithmParamsAreCopied(t *testing.T) {
	t.Parallel()

	testCases := map[string]string{
		"AES-GCM iv": `
			const key = await crypto.subtle.importKey("raw", new Uint8Array(16), "AES-GCM", false, ["encrypt"]);
			const data = new Uint8Array([1, 2, 3, 4]);
			const iv = new Uint8Array(12);
			const pending = crypto.subtle.encrypt({ name: "AES-GCM", iv }, key, data);
			iv.fill(0xff);
			return [
				hex(await pending),
				hex(await crypto.subtle.encrypt({ name: "AES-GCM", iv: new Uint8Array(12) }, key, data)),
			];
		`,
		"AES-GCM additionalData": `
			const key = await crypto.subtle.importKey("raw", new Uint8Array(16), "AES-GCM", false, ["encrypt"]);
			const data = new Uint8Array([1, 2, 3, 4]);
			const additionalData = new Uint8Array(8);
			const pending = crypto.subtle.encrypt(
				{ name: "AES-GCM", iv: new Uint8Array(12), additionalData }, key, data);
			additionalData.fill(0xff);
			return [
				hex(await pending),
				hex(await crypto.subtle.encrypt(
					{ name: "AES-GCM", iv: new Uint8Array(12), additionalData: new Uint8Array(8) }, key, data)),
			];
		`,
		"AES-CBC iv": `
			const key = await crypto.subtle.importKey("raw", new Uint8Array(16), "AES-CBC", false, ["encrypt"]);
			const data = new Uint8Array([1, 2, 3, 4]);
			const iv = new Uint8Array(16);
			const pending = crypto.subtle.encrypt({ name: "AES-CBC", iv }, key, data);
			iv.fill(0xff);
			return [
				hex(await pending),
				hex(await crypto.subtle.encrypt({ name: "AES-CBC", iv: new Uint8Array(16) }, key, data)),
			];
		`,
		"AES-CTR counter": `
			const key = await crypto.subtle.importKey("raw", new Uint8Array(16), "AES-CTR", false, ["encrypt"]);
			const data = new Uint8Array([1, 2, 3, 4]);
			const counter = new Uint8Array(16);
			const pending = crypto.subtle.encrypt({ name: "AES-CTR", counter, length: 64 }, key, data);
			counter.fill(0xff);
			return [
				hex(await pending),
				hex(await crypto.subtle.encrypt(
					{ name: "AES-CTR", counter: new Uint8Array(16), length: 64 }, key, data)),
			];
		`,
		"RSA-OAEP label": `
			const keyPair = await crypto.subtle.generateKey(
				{ name: "RSA-OAEP", modulusLength: 2048, publicExponent: new Uint8Array([1, 0, 1]), hash: "SHA-256" },
				false, ["encrypt", "decrypt"]);
			const data = new Uint8Array([1, 2, 3, 4]);
			const label = new Uint8Array(8);
			const pending = crypto.subtle.encrypt({ name: "RSA-OAEP", label }, keyPair.publicKey, data);
			label.fill(0xff);
			// RSA-OAEP output is randomized, so check the ciphertext decrypts with the original label.
			const ciphertext = await pending;
			return [
				hex(await crypto.subtle.decrypt(
					{ name: "RSA-OAEP", label: new Uint8Array(8) }, keyPair.privateKey, ciphertext)),
				hex(data),
			];
		`,
		"RSA publicExponent": `
			const publicExponent = new Uint8Array([1, 0, 1]);
			const pending = crypto.subtle.generateKey(
				{ name: "RSA-OAEP", modulusLength: 2048, publicExponent, hash: "SHA-256" },
				false, ["encrypt", "decrypt"]);
			// An exponent of 0 is invalid, so the generation fails if it reads the mutated bytes.
			publicExponent.fill(0);
			const keyPair = await pending;
			return [keyPair.publicKey.type, "public"];
		`,
		"PBKDF2 salt": `
			const key = await crypto.subtle.importKey("raw", new Uint8Array(16), "PBKDF2", false, ["deriveBits"]);
			const salt = new Uint8Array(16);
			const pending = crypto.subtle.deriveBits(
				{ name: "PBKDF2", hash: "SHA-256", iterations: 1000, salt }, key, 256);
			salt.fill(0xff);
			return [
				hex(await pending),
				hex(await crypto.subtle.deriveBits(
					{ name: "PBKDF2", hash: "SHA-256", iterations: 1000, salt: new Uint8Array(16) }, key, 256)),
			];
		`,
	}

	for name, body := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rt := modulestest.NewRuntime(t)
			_, err := rt.RunOnEventLoop(fmt.Sprintf(algorithmParamsScript, body))
			require.NoError(t, err)

			vm := rt.VU.Runtime()
			require.Nil(t, vm.Get("error"), "unexpected error: %v", vm.Get("error"))
			assert.Equal(t, vm.Get("want").String(), vm.Get("mutated").String())
		})
	}
}
