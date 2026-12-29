package webcrypto

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/grafana/sobek"
	"go.k6.io/k6/v2/js/common"
	"go.k6.io/k6/v2/js/modules"
)

// Crypto represents the Crypto interface of the Web Crypto API.
type Crypto struct {
	vu modules.VU

	Subtle    *SubtleCrypto `js:"subtle"`
	CryptoKey *CryptoKey    `js:"CryptoKey"`
}

// GetRandomValues lets you get cryptographically strong random values.
// As defined by the Web Crypto API's Crypto.getRandomValues() method
// [specifications].
//
// Do not generate keys using the getRandomValues method. Use the generateKey method instead.
//
// The array given as the parameter is filled with random numbers (random in
// its cryptographic sense, not in its statistical sense).
//
// To guarantee enough performance, this implementation is not using a truly
// random number generator, but is using a pseudo-random number generator
// seeded with a value with enough entropy. We are using the golang
// crypto/rand package, which uses the operating system's random number
// generator.
//
// [specification]: https://www.w3.org/TR/WebCryptoAPI/#Crypto-method-getRandomValues
func (c *Crypto) GetRandomValues(typedArray sobek.Value) sobek.Value {
	// The typedArray parameter is not optional in the specification's WebIDL
	// definition, so reject a missing or nullish one before IsInstanceOf gets
	// to dereference it. This is an ECMAScript TypeError rather than one of the
	// WebCrypto error names, which is what browsers and Node throw here, and
	// what a nullish argument already produced before this check existed.
	if common.IsNullish(typedArray) {
		panic(c.vu.Runtime().NewTypeError("typedArray parameter is required"))
	}

	// 1.
	// The element width also decides how many random bytes each element needs,
	// so look it up here rather than only checking that the type is accepted.
	elementSize, accepted := randomValuesElementSize(c.vu.Runtime(), typedArray)
	if !accepted {
		common.Throw(c.vu.Runtime(), NewError(TypeMismatchError, "typedArray parameter isn't a TypedArray instance"))
	}

	// 2.
	// Obtain the length of the typed array, and throw a QuotaExceededError if
	// it's too big, as specified in the [spec's] 10.2.1.2 paragraph.
	// [spec]: https://www.w3.org/TR/WebCryptoAPI/#Crypto-method-getRandomValues
	obj := typedArray.ToObject(c.vu.Runtime())
	objLength, ok := obj.Get("length").ToNumber().Export().(int64)
	if !ok {
		common.Throw(c.vu.Runtime(), NewError(TypeMismatchError, "typedArray parameter isn't a TypedArray instance"))
	}

	// The length property is script-controlled and can be overridden with a
	// negative value, which would make the make() call below panic.
	if objLength < 0 {
		panic(c.vu.Runtime().NewTypeError("typedArray parameter's length is negative"))
	}

	if objLength > maxRandomValuesLength {
		common.Throw(
			c.vu.Runtime(),
			NewError(
				QuotaExceededError,
				fmt.Sprintf("typedArray parameter is too big; maximum length is %d", maxRandomValuesLength),
			),
		)
	}

	// 3.
	// Create a buffer of a matching size and fill
	// it with random values.
	//
	// The specification overwrites the array's whole underlying buffer, so the
	// buffer holds one element's worth of bytes per element, not one byte.
	//
	// We use crypto/rand.Read() here as it will use /dev/urandom or
	// an equivalent on Unix-like systems, and CryptGenRandom()
	// on Windows. This is the recommended way to generate random
	// by the specification.
	randomValues := make([]byte, objLength*elementSize)
	_, err := rand.Read(randomValues)
	if err != nil {
		common.Throw(c.vu.Runtime(), err)
	}

	for i := range objLength {
		element := randomValues[i*elementSize : (i+1)*elementSize]

		// Assembling the element from its bytes keeps all of its bits random.
		// Assigning a value that doesn't fit the array's element type wraps it
		// the way an assignment in a script would, so the signed arrays get
		// their share of negative values.
		var value uint32
		switch elementSize {
		case 1:
			value = uint32(element[0])
		case 2:
			value = uint32(binary.LittleEndian.Uint16(element))
		default:
			value = binary.LittleEndian.Uint32(element)
		}

		err := obj.Set(strconv.FormatInt(i, 10), value)
		if err != nil {
			common.Throw(c.vu.Runtime(), err)
		}
	}

	// Although the input array has been modified in place,
	// the specification stipulates it should also be returned.
	return typedArray
}

// MaxRandomValues is the maximum number of random values that can be generated
const maxRandomValuesLength = 65536

// randomValuesElementSize returns the size in bytes of one element of the given
// typed array, and whether getRandomValues() accepts that array at all. The
// specification accepts the integer typed arrays only.
func randomValuesElementSize(rt *sobek.Runtime, v sobek.Value) (int64, bool) {
	switch {
	case IsInstanceOf(rt, v, Int8ArrayConstructor, Uint8ArrayConstructor, Uint8ClampedArrayConstructor):
		return 1, true
	case IsInstanceOf(rt, v, Int16ArrayConstructor, Uint16ArrayConstructor):
		return 2, true
	case IsInstanceOf(rt, v, Int32ArrayConstructor, Uint32ArrayConstructor):
		return 4, true
	default:
		return 0, false
	}
}

// RandomUUID returns a [RFC4122] compliant v4 UUID string.
//
// It implements the Web Crypto API's Crypto.randomUUID() method, as
// specified in [Web Crypto API's specification] Level 10, section 10.1.2.
// The UUID is generated using a cryptographically secure random number generator.
//
// [RFC4122]: https://tools.ietf.org/html/rfc4122
// [Web Crypto API's specification]: https://w3c.github.io/webcrypto/#Crypto-method-randomUUID
func (c *Crypto) RandomUUID() string {
	return uuid.New().String()
}
