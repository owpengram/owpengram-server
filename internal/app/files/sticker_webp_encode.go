package files

import (
	"container/heap"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
)

// Bot API wave 3 "stickers": a static sticker may be uploaded as PNG, and
// Telegram stores it as WebP. Go has a WebP decoder (golang.org/x/image/webp)
// but no encoder, so this is a small lossless (VP8L) encoder: the subtract
// green transform, greedy LZ77 backward references and one set of prefix
// codes for the whole image. Stickers are at most 512x512, so speed matters
// less than staying simple; the output is checked by decoding it in tests.

const (
	vp8lMaxSide          = 1 << 14
	vp8lNumLiteralCodes  = 256
	vp8lNumLengthCodes   = 24
	vp8lNumDistanceCodes = 40
	vp8lMaxLength        = 4096
	vp8lMinMatch         = 3
	vp8lHashBits         = 16
	vp8lMaxChain         = 24
	vp8lMaxDistance      = (1 << 20) - 120
	vp8lMaxCodeLength    = 15
	vp8lMaxCLCodeLength  = 7
)

var vp8lCodeLengthOrder = [19]int{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// encodeLosslessWebP encodes img as a lossless WebP file.
func encodeLosslessWebP(img image.Image) ([]byte, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > vp8lMaxSide || h > vp8lMaxSide {
		return nil, errors.New("webp: bad image size")
	}
	nrgba, ok := img.(*image.NRGBA)
	if !ok || nrgba.Rect.Min != (image.Point{}) {
		nrgba = image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(nrgba, nrgba.Rect, img, b.Min, draw.Src)
	}
	argb := make([]uint32, w*h)
	alphaUsed := false
	for y := 0; y < h; y++ {
		row := nrgba.Pix[y*nrgba.Stride : y*nrgba.Stride+w*4]
		for x := 0; x < w; x++ {
			r, g, bl, a := uint32(row[x*4]), uint32(row[x*4+1]), uint32(row[x*4+2]), uint32(row[x*4+3])
			if a != 0xff {
				alphaUsed = true
			}
			// Subtract green transform.
			r = (r - g) & 0xff
			bl = (bl - g) & 0xff
			argb[y*w+x] = a<<24 | r<<16 | g<<8 | bl
		}
	}

	var bw vp8lBitWriter
	bw.write(0x2f, 8)
	bw.write(uint32(w-1), 14)
	bw.write(uint32(h-1), 14)
	if alphaUsed {
		bw.write(1, 1)
	} else {
		bw.write(0, 1)
	}
	bw.write(0, 3) // version
	// Transform: subtract green (type 2), then no more transforms.
	bw.write(1, 1)
	bw.write(2, 2)
	bw.write(0, 1)
	bw.write(0, 1) // no color cache
	bw.write(0, 1) // no meta prefix codes

	tokens := vp8lBackwardRefs(argb, w)
	var green [vp8lNumLiteralCodes + vp8lNumLengthCodes]int
	var red, blue, alpha [vp8lNumLiteralCodes]int
	var dist [vp8lNumDistanceCodes]int
	for _, t := range tokens {
		if t.length == 0 {
			green[(t.pixel>>8)&0xff]++
			red[(t.pixel>>16)&0xff]++
			blue[t.pixel&0xff]++
			alpha[t.pixel>>24]++
			continue
		}
		lc, _, _ := vp8lPrefixEncode(t.length)
		green[vp8lNumLiteralCodes+lc]++
		dc, _, _ := vp8lPrefixEncode(t.distCode)
		dist[dc]++
	}
	codes := [5]vp8lPrefixCode{
		vp8lWritePrefixCode(&bw, green[:]),
		vp8lWritePrefixCode(&bw, red[:]),
		vp8lWritePrefixCode(&bw, blue[:]),
		vp8lWritePrefixCode(&bw, alpha[:]),
		vp8lWritePrefixCode(&bw, dist[:]),
	}
	for _, t := range tokens {
		if t.length == 0 {
			codes[0].put(&bw, int((t.pixel>>8)&0xff))
			codes[1].put(&bw, int((t.pixel>>16)&0xff))
			codes[2].put(&bw, int(t.pixel&0xff))
			codes[3].put(&bw, int(t.pixel>>24))
			continue
		}
		lc, lbits, lvalue := vp8lPrefixEncode(t.length)
		codes[0].put(&bw, vp8lNumLiteralCodes+lc)
		bw.write(lvalue, lbits)
		dc, dbits, dvalue := vp8lPrefixEncode(t.distCode)
		codes[4].put(&bw, dc)
		bw.write(dvalue, dbits)
	}
	payload := bw.bytes()

	chunkLen := len(payload)
	padded := chunkLen + chunkLen&1
	out := make([]byte, 0, 20+padded)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+8+padded))
	out = append(out, "WEBPVP8L"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(chunkLen))
	out = append(out, payload...)
	if chunkLen&1 == 1 {
		out = append(out, 0)
	}
	return out, nil
}

type vp8lToken struct {
	pixel    uint32 // literal ARGB when length == 0
	length   int
	distCode int
}

// vp8lBackwardRefs turns the pixels into literals and (length, distance)
// copies with a greedy hash-chain matcher. Distances to the pixel on the left
// and the one above use the short plane codes 2 and 1.
func vp8lBackwardRefs(argb []uint32, width int) []vp8lToken {
	n := len(argb)
	head := make([]int32, 1<<vp8lHashBits)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int32, n)
	hashAt := func(i int) uint32 {
		v := argb[i]*0x9E3779B1 ^ argb[i+1]*0x85EBCA77
		return v >> (32 - vp8lHashBits)
	}
	insert := func(i int) {
		if i+1 >= n {
			return
		}
		h := hashAt(i)
		prev[i] = head[h]
		head[h] = int32(i)
	}
	matchLen := func(a, b int) int {
		limit := n - b
		if limit > vp8lMaxLength {
			limit = vp8lMaxLength
		}
		l := 0
		for l < limit && argb[a+l] == argb[b+l] {
			l++
		}
		return l
	}
	tokens := make([]vp8lToken, 0, n/2)
	for i := 0; i < n; {
		bestLen, bestDist := 0, 0
		try := func(d int) {
			if d <= 0 || d > i || d > vp8lMaxDistance {
				return
			}
			if l := matchLen(i-d, i); l > bestLen {
				bestLen, bestDist = l, d
			}
		}
		try(1)
		try(width)
		if i+1 < n && bestLen < vp8lMaxLength {
			cand := head[hashAt(i)]
			for chain := 0; cand >= 0 && chain < vp8lMaxChain; chain++ {
				try(i - int(cand))
				cand = prev[cand]
			}
		}
		if bestLen >= vp8lMinMatch {
			code := bestDist + 120
			switch bestDist {
			case width:
				code = 1
			case 1:
				code = 2
			}
			tokens = append(tokens, vp8lToken{length: bestLen, distCode: code})
			for k := 0; k < bestLen; k++ {
				insert(i + k)
			}
			i += bestLen
			continue
		}
		tokens = append(tokens, vp8lToken{pixel: argb[i]})
		insert(i)
		i++
	}
	return tokens
}

// vp8lPrefixEncode splits a length or distance code (>= 1) into its prefix
// symbol and extra bits.
func vp8lPrefixEncode(v int) (symbol, extraBits int, extraValue uint32) {
	d := v - 1
	if d < 4 {
		return d, 0, 0
	}
	hb := 31
	for d>>uint(hb) == 0 {
		hb--
	}
	second := (d >> uint(hb-1)) & 1
	extraBits = hb - 1
	extraValue = uint32(d & ((1 << uint(extraBits)) - 1))
	return 2*hb + second, extraBits, extraValue
}

type vp8lBitWriter struct {
	buf   []byte
	acc   uint64
	nbits uint
}

func (b *vp8lBitWriter) write(value uint32, n int) {
	if n == 0 {
		return
	}
	b.acc |= uint64(value&(1<<uint(n)-1)) << b.nbits
	b.nbits += uint(n)
	for b.nbits >= 8 {
		b.buf = append(b.buf, byte(b.acc))
		b.acc >>= 8
		b.nbits -= 8
	}
}

func (b *vp8lBitWriter) bytes() []byte {
	if b.nbits > 0 {
		b.buf = append(b.buf, byte(b.acc))
		b.acc, b.nbits = 0, 0
	}
	return b.buf
}

// vp8lPrefixCode holds the bit-reversed canonical codes of one alphabet.
type vp8lPrefixCode struct {
	codes   []uint32
	lengths []int
}

func (c vp8lPrefixCode) put(b *vp8lBitWriter, symbol int) {
	b.write(c.codes[symbol], c.lengths[symbol])
}

// vp8lWritePrefixCode writes the prefix code for a histogram and returns it.
// One or two used symbols below 256 use the "simple" form; everything else
// the normal form with code lengths at most 15.
func vp8lWritePrefixCode(b *vp8lBitWriter, counts []int) vp8lPrefixCode {
	used := make([]int, 0, 2)
	for s, c := range counts {
		if c > 0 {
			used = append(used, s)
			if len(used) > 2 {
				break
			}
		}
	}
	lengths := make([]int, len(counts))
	if len(used) <= 2 && (len(used) == 0 || used[len(used)-1] < 256) {
		b.write(1, 1) // simple code
		switch len(used) {
		case 0, 1:
			s := 0
			if len(used) == 1 {
				s = used[0]
			}
			b.write(0, 1) // one symbol
			if s < 2 {
				b.write(0, 1)
				b.write(uint32(s), 1)
			} else {
				b.write(1, 1)
				b.write(uint32(s), 8)
			}
			// A single symbol is coded with zero bits.
		case 2:
			b.write(1, 1) // two symbols
			if used[0] < 2 {
				b.write(0, 1)
				b.write(uint32(used[0]), 1)
			} else {
				b.write(1, 1)
				b.write(uint32(used[0]), 8)
			}
			b.write(uint32(used[1]), 8)
			lengths[used[0]], lengths[used[1]] = 1, 1
		}
		return vp8lCanonicalCodes(lengths)
	}
	if len(used) == 1 {
		// Normal codes need two symbols to be complete.
		other := 0
		if used[0] == 0 {
			other = 1
		}
		counts = append([]int(nil), counts...)
		counts[other] = 1
	}
	lengths = vp8lHuffmanLengths(counts, vp8lMaxCodeLength)
	b.write(0, 1) // normal code

	// Code lengths: literals 0-15 and zero runs (17: 3-10, 18: 11-138).
	type clToken struct{ symbol, extraBits, extra int }
	var clTokens []clToken
	for i := 0; i < len(lengths); {
		if lengths[i] != 0 {
			clTokens = append(clTokens, clToken{symbol: lengths[i]})
			i++
			continue
		}
		run := 0
		for i+run < len(lengths) && lengths[i+run] == 0 {
			run++
		}
		i += run
		for run > 0 {
			switch {
			case run >= 11:
				r := run
				if r > 138 {
					r = 138
				}
				clTokens = append(clTokens, clToken{symbol: 18, extraBits: 7, extra: r - 11})
				run -= r
			case run >= 3:
				clTokens = append(clTokens, clToken{symbol: 17, extraBits: 3, extra: run - 3})
				run = 0
			default:
				clTokens = append(clTokens, clToken{symbol: 0})
				run--
			}
		}
	}
	clCounts := make([]int, 19)
	for _, t := range clTokens {
		clCounts[t.symbol]++
	}
	clUsed := 0
	for _, c := range clCounts {
		if c > 0 {
			clUsed++
		}
	}
	if clUsed == 1 {
		for s := range clCounts {
			if clCounts[s] == 0 {
				clCounts[s] = 1
				break
			}
		}
	}
	clLengths := vp8lHuffmanLengths(clCounts, vp8lMaxCLCodeLength)
	numCodes := 19
	for numCodes > 4 && clLengths[vp8lCodeLengthOrder[numCodes-1]] == 0 {
		numCodes--
	}
	b.write(uint32(numCodes-4), 4)
	for i := 0; i < numCodes; i++ {
		b.write(uint32(clLengths[vp8lCodeLengthOrder[i]]), 3)
	}
	b.write(0, 1) // max_symbol: the whole alphabet
	clCode := vp8lCanonicalCodes(clLengths)
	for _, t := range clTokens {
		clCode.put(b, t.symbol)
		b.write(uint32(t.extra), t.extraBits)
	}
	return vp8lCanonicalCodes(lengths)
}

// vp8lCanonicalCodes assigns canonical (DEFLATE-style) codes, bit-reversed
// because the stream is written least significant bit first.
func vp8lCanonicalCodes(lengths []int) vp8lPrefixCode {
	maxLen := 0
	for _, l := range lengths {
		if l > maxLen {
			maxLen = l
		}
	}
	blCount := make([]int, maxLen+1)
	for _, l := range lengths {
		if l > 0 {
			blCount[l]++
		}
	}
	next := make([]uint32, maxLen+2)
	code := uint32(0)
	for bits := 1; bits <= maxLen; bits++ {
		code = (code + uint32(blCount[bits-1])) << 1
		if bits == 1 {
			code = 0
		}
		next[bits] = code
	}
	codes := make([]uint32, len(lengths))
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		c := next[l]
		next[l]++
		var rev uint32
		for i := 0; i < l; i++ {
			rev = rev<<1 | (c>>uint(i))&1
		}
		codes[s] = rev
	}
	return vp8lPrefixCode{codes: codes, lengths: lengths}
}

type vp8lNode struct {
	count       int
	symbol      int
	left, right *vp8lNode
}

type vp8lNodeHeap []*vp8lNode

func (h vp8lNodeHeap) Len() int { return len(h) }
func (h vp8lNodeHeap) Less(i, j int) bool {
	if h[i].count != h[j].count {
		return h[i].count < h[j].count
	}
	return h[i].symbol < h[j].symbol
}
func (h vp8lNodeHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *vp8lNodeHeap) Push(x any)   { *h = append(*h, x.(*vp8lNode)) }
func (h *vp8lNodeHeap) Pop() any {
	old := *h
	n := old[len(old)-1]
	*h = old[:len(old)-1]
	return n
}

// vp8lHuffmanLengths builds Huffman code lengths no longer than maxLen. When
// the tree is too deep the counts are flattened and the tree rebuilt.
func vp8lHuffmanLengths(counts []int, maxLen int) []int {
	work := append([]int(nil), counts...)
	for {
		lengths := make([]int, len(work))
		h := vp8lNodeHeap{}
		for s, c := range work {
			if c > 0 {
				h = append(h, &vp8lNode{count: c, symbol: s})
			}
		}
		if len(h) == 0 {
			return lengths
		}
		if len(h) == 1 {
			lengths[h[0].symbol] = 1
			return lengths
		}
		heap.Init(&h)
		order := len(work)
		for h.Len() > 1 {
			a := heap.Pop(&h).(*vp8lNode)
			b := heap.Pop(&h).(*vp8lNode)
			heap.Push(&h, &vp8lNode{count: a.count + b.count, symbol: order, left: a, right: b})
			order++
		}
		deepest := 0
		var walk func(n *vp8lNode, depth int)
		walk = func(n *vp8lNode, depth int) {
			if n.left == nil {
				lengths[n.symbol] = depth
				if depth > deepest {
					deepest = depth
				}
				return
			}
			walk(n.left, depth+1)
			walk(n.right, depth+1)
		}
		walk(h[0], 0)
		if deepest <= maxLen {
			return lengths
		}
		for s, c := range work {
			if c > 0 {
				work[s] = (c + 1) / 2
			}
		}
	}
}
