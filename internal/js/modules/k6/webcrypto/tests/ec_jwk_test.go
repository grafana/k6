package tests

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// An EC public key whose x coordinate starts with a zero byte must keep it when exported as
// a JWK: RFC 7518 requires x and y to be the full length of the curve's coordinates.
func TestECJWKExportKeepsLeadingZeroBytes(t *testing.T) {
	t.Parallel()

	got := runAsync(t, `
		const jwk = {
			kty: "EC",
			crv: "P-256",
			x: "AHNYgwmZJ6LG4xWizxPK2JfeSW4wJGZhUGwmkLBRFC8",
			y: "O-0z0O5lEgeaOdyy2Z-WQyG3PtKinxmAs1FIMI1X_0E",
		};
		const results = [];
		for (const name of ["ECDSA", "ECDH"]) {
			const usages = name === "ECDSA" ? ["verify"] : [];
			const key = await crypto.subtle.importKey("jwk", jwk, { name, namedCurve: "P-256" }, true, usages);
			const exported = await crypto.subtle.exportKey("jwk", key);
			results.push(exported.x === jwk.x && exported.y === jwk.y);
		}
		return results.join(" ");
	`)

	assert.Equal(t, "true true", got)
}
