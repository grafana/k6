package tests

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// AES-CBC must accept an empty plaintext: PKCS#7 pads it to one full block, and decrypting
// that block gives back an empty plaintext. The expected ciphertext matches Node.js and browsers.
func TestAESCBCEmptyPlaintext(t *testing.T) {
	t.Parallel()

	got := runAsync(t, `
		const key = await crypto.subtle.importKey(
			"raw", new Uint8Array(16).fill(1), "AES-CBC", false, ["encrypt", "decrypt"]);
		const params = { name: "AES-CBC", iv: new Uint8Array(16).fill(2) };
		const ciphertext = await crypto.subtle.encrypt(params, key, new Uint8Array(0));
		const hex = Array.from(new Uint8Array(ciphertext), (b) => b.toString(16).padStart(2, "0")).join("");
		const plaintext = await crypto.subtle.decrypt(params, key, ciphertext);
		return hex + " " + plaintext.byteLength;
	`)

	assert.Equal(t, "9f32d4376437ba86e0bc148a27cdedb4 0", got)
}
