package tests

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// AES-CTR only increments the rightmost `length` bits of the counter block, wrapping them
// around to zero, and leaves the nonce bits unchanged. The expected outputs match Node.js.
func TestAESCTRCounterLength(t *testing.T) {
	t.Parallel()

	const script = `
		const key = await crypto.subtle.importKey(
			"raw", new Uint8Array(16).fill(1), "AES-CTR", false, ["encrypt", "decrypt"]);
		const params = { name: "AES-CTR", counter: new Uint8Array(16).fill(0xff), length: LENGTH };
		const plaintext = new Uint8Array(32).fill(0x41);
		const ciphertext = await crypto.subtle.encrypt(params, key, plaintext);
		const decrypted = new Uint8Array(await crypto.subtle.decrypt(params, key, ciphertext));
		const roundTrip = decrypted.every((b, i) => b === plaintext[i]);
		const hex = Array.from(new Uint8Array(ciphertext), (b) => b.toString(16).padStart(2, "0")).join("");
		return hex + " " + roundTrip;
	`

	testCases := []struct {
		length string
		want   string
	}{
		{
			// The low 8 bits wrap from 0xff to 0x00 for the second block.
			length: "8",
			want:   "2b963d9bf8ecf2feac60aed5604f535fcdf7a7ad7cf1783b4f803270b9683d30 true",
		},
		{
			// The low 4 bits wrap from 0xf to 0x0, so the second block's counter is ...ff f0.
			length: "4",
			want:   "2b963d9bf8ecf2feac60aed5604f535f53e808c3292d51467dc54aa40895098f true",
		},
		{
			// The whole block is the counter, so it wraps to all zeros.
			length: "128",
			want:   "2b963d9bf8ecf2feac60aed5604f535ff7efeebb346c81ca1022d670375bac41 true",
		},
	}

	for _, tc := range testCases {
		t.Run("length "+tc.length, func(t *testing.T) {
			t.Parallel()

			got := runAsync(t, strings.ReplaceAll(script, "LENGTH", tc.length))
			assert.Equal(t, tc.want, got)
		})
	}
}
