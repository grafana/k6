// Copyright 2016 The Snappy-Go Authors. All rights reserved.
// Copyright (c) 2019 Klaus Post. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package s2

import "math/bits"

// The small Snappy matcher retains the original hash keys in a compact local table.
// Larger blocks keep their direct stack arrays.
const betterSnappySmallBlockSize = 128

// Each indexed position writes at most two distinct keys, keeping this table
// below half full. Short hashes set bit 16 to distinguish them from long hashes.
// Positions are at most len(src)-inputMargin and fit in 8 bits.
type betterSmallTable [1024]uint32

// put records a position and returns the previous position for this hash.
func (t *betterSmallTable) put(hash uint32, pos uint16) int {
	for i := hash & uint32(len(t)-1); ; i = (i + 1) & uint32(len(t)-1) {
		entry := t[i]
		if entry == 0 || entry>>8 == hash {
			t[i] = hash<<8 | uint32(pos)
			return int(entry & 255)
		}
	}
}

func encodeBlockBetterSnappyGoSmall(dst, src []byte) (d int) {
	// Leave room for an 8-byte load at the scan limit.
	sLimit := len(src) - inputMargin
	if len(src) < minNonLiteralBlockSize {
		return 0
	}

	const (
		lTableBits = 15
		sTableBits = 13
	)
	var table betterSmallTable

	// Bail if we can't compress to at least this.
	dstLimit := len(src) - len(src)>>5 - 6

	// nextEmit is where in src the next emitLiteral should start from.
	nextEmit := 0

	// The encoded form must start with a literal, as there are no previous
	// bytes to copy, so we start looking for hash matches at s == 1.
	s := 1
	cv := load64(src, s)

	const maxSkip = 100

	for {
		candidateL := 0
		nextS := 0
		for {
			// Next src position to check
			nextS = min(s+(s-nextEmit)>>6+1, s+maxSkip)

			if nextS > sLimit {
				goto emitRemainder
			}
			hashL := hash7(cv, lTableBits)
			hashS := hash4(cv, sTableBits)
			candidateL = table.put(hashL, uint16(s))
			candidateS := table.put(1<<16|hashS, uint16(s))

			if uint32(cv) == load32(src, candidateL) {
				break
			}

			// Check our short candidate
			if uint32(cv) == load32(src, candidateS) {
				// Try a long candidate at s+1
				hashL = hash7(cv>>8, lTableBits)
				candidateL = table.put(hashL, uint16(s+1))
				if uint32(cv>>8) == load32(src, candidateL) {
					s++
					break
				}
				// Use our short candidate.
				candidateL = candidateS
				break
			}

			cv = load64(src, nextS)
			s = nextS
		}

		// Extend backwards
		for candidateL > 0 && s > nextEmit && src[candidateL-1] == src[s-1] {
			candidateL--
			s--
		}

		// Bail if we exceed the maximum size.
		if d+(s-nextEmit) > dstLimit {
			return 0
		}

		base := s
		offset := base - candidateL

		// Extend the 4-byte match as long as possible.
		s += 4
		candidateL += 4
		for s < len(src) {
			if len(src)-s < 8 {
				if src[s] == src[candidateL] {
					s++
					candidateL++
					continue
				}
				break
			}
			if diff := load64(src, s) ^ load64(src, candidateL); diff != 0 {
				s += bits.TrailingZeros64(diff) >> 3
				break
			}
			s += 8
			candidateL += 8
		}

		d += emitLiteral(dst[d:], src[nextEmit:base])
		d += emitCopyNoRepeat(dst[d:], offset, s-base)

		nextEmit = s
		if s >= sLimit {
			goto emitRemainder
		}

		if d > dstLimit {
			// Do we have space for more, if not bail.
			return 0
		}

		// Index short & long
		index0 := base + 1
		index1 := s - 2

		cv0 := load64(src, index0)
		cv1 := load64(src, index1)
		table.put(hash7(cv0, lTableBits), uint16(index0))
		table.put(1<<16|hash4(cv0>>8, sTableBits), uint16(index0+1))

		table.put(hash7(cv1, lTableBits), uint16(index1))
		table.put(1<<16|hash4(cv1>>8, sTableBits), uint16(index1+1))
		index0 += 1
		index1 -= 1
		cv = load64(src, s)

		// Index large values sparsely in between.
		// We do two starting from different offsets for speed.
		index2 := (index0 + index1 + 1) >> 1
		for index2 < index1 {
			table.put(hash7(load64(src, index0), lTableBits), uint16(index0))
			table.put(hash7(load64(src, index2), lTableBits), uint16(index2))
			index0 += 2
			index2 += 2
		}
	}

emitRemainder:
	if nextEmit < len(src) {
		// Bail if we exceed the maximum size.
		if d+len(src)-nextEmit > dstLimit {
			return 0
		}
		d += emitLiteral(dst[d:], src[nextEmit:])
	}
	return d
}
