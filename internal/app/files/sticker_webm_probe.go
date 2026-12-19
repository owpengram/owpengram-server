package files

import (
	"encoding/binary"
	"math"
)

// Bot API wave 3 "stickers": video stickers are WebM files. webmProbe reads
// the EBML header and the segment's Info and Tracks elements to check what
// Telegram checks: a WebM file, VP9 video, no audio track, the frame size and
// the duration.

type webmInfo struct {
	docType  string
	width    int
	height   int
	duration float64 // seconds; 0 when the file does not say
	codec    string
	hasAudio bool
	hasVideo bool
}

const (
	ebmlIDHeader        = 0x1A45DFA3
	ebmlIDDocType       = 0x4282
	ebmlIDSegment       = 0x18538067
	ebmlIDInfo          = 0x1549A966
	ebmlIDTimecodeScale = 0x2AD7B1
	ebmlIDDuration      = 0x4489
	ebmlIDTracks        = 0x1654AE6B
	ebmlIDTrackEntry    = 0xAE
	ebmlIDTrackType     = 0x83
	ebmlIDCodecID       = 0x86
	ebmlIDVideo         = 0xE0
	ebmlIDPixelWidth    = 0xB0
	ebmlIDPixelHeight   = 0xBA
	ebmlIDCluster       = 0x1F43B675
)

// ebmlVint reads an EBML variable-size integer. keepMarker keeps the length
// marker bit (element ids); unknown reports an all-ones size.
func ebmlVint(data []byte, keepMarker bool) (value uint64, n int, unknown bool, ok bool) {
	if len(data) == 0 || data[0] == 0 {
		return 0, 0, false, false
	}
	first := data[0]
	n = 1
	for mask := byte(0x80); first&mask == 0; mask >>= 1 {
		n++
	}
	if n > 8 || len(data) < n {
		return 0, 0, false, false
	}
	if keepMarker {
		value = uint64(first)
	} else {
		value = uint64(first & (0xFF >> uint(n)))
	}
	allOnes := value == uint64(0xFF>>uint(n))
	for i := 1; i < n; i++ {
		value = value<<8 | uint64(data[i])
		if data[i] != 0xFF {
			allOnes = false
		}
	}
	return value, n, !keepMarker && allOnes, true
}

// ebmlElements calls visit for each element in data; visit returns false to
// stop. An unknown-size element extends to the end of data.
func ebmlElements(data []byte, visit func(id uint64, body []byte) bool) bool {
	for len(data) > 0 {
		id, idLen, _, ok := ebmlVint(data, true)
		if !ok {
			return false
		}
		size, sizeLen, unknown, ok := ebmlVint(data[idLen:], false)
		if !ok {
			return false
		}
		start := idLen + sizeLen
		end := len(data)
		if !unknown {
			if size > uint64(len(data)-start) {
				// A truncated element (the last cluster of a cut file):
				// visit what is there.
				end = len(data)
			} else {
				end = start + int(size)
			}
		}
		if !visit(id, data[start:end]) {
			return true
		}
		data = data[end:]
	}
	return true
}

func ebmlUint(body []byte) uint64 {
	var v uint64
	for _, b := range body {
		v = v<<8 | uint64(b)
	}
	return v
}

func ebmlFloat(body []byte) float64 {
	switch len(body) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(body)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(body))
	}
	return 0
}

func probeWebM(data []byte) (webmInfo, bool) {
	var info webmInfo
	headerSeen := false
	timecodeScale := uint64(1000000)
	var rawDuration float64
	ok := ebmlElements(data, func(id uint64, body []byte) bool {
		switch id {
		case ebmlIDHeader:
			headerSeen = true
			ebmlElements(body, func(id uint64, body []byte) bool {
				if id == ebmlIDDocType {
					info.docType = string(body)
				}
				return true
			})
		case ebmlIDSegment:
			ebmlElements(body, func(id uint64, body []byte) bool {
				switch id {
				case ebmlIDInfo:
					ebmlElements(body, func(id uint64, body []byte) bool {
						switch id {
						case ebmlIDTimecodeScale:
							if v := ebmlUint(body); v > 0 {
								timecodeScale = v
							}
						case ebmlIDDuration:
							rawDuration = ebmlFloat(body)
						}
						return true
					})
				case ebmlIDTracks:
					ebmlElements(body, func(id uint64, body []byte) bool {
						if id != ebmlIDTrackEntry {
							return true
						}
						var trackType uint64
						var codec string
						var w, h int
						ebmlElements(body, func(id uint64, body []byte) bool {
							switch id {
							case ebmlIDTrackType:
								trackType = ebmlUint(body)
							case ebmlIDCodecID:
								codec = string(body)
							case ebmlIDVideo:
								ebmlElements(body, func(id uint64, body []byte) bool {
									switch id {
									case ebmlIDPixelWidth:
										w = int(ebmlUint(body))
									case ebmlIDPixelHeight:
										h = int(ebmlUint(body))
									}
									return true
								})
							}
							return true
						})
						switch trackType {
						case 1:
							if !info.hasVideo {
								info.hasVideo = true
								info.codec, info.width, info.height = codec, w, h
							}
						case 2:
							info.hasAudio = true
						}
						return true
					})
				case ebmlIDCluster:
					return false // media data: everything needed comes before it
				}
				return true
			})
			return false
		}
		return true
	})
	if !ok || !headerSeen {
		return webmInfo{}, false
	}
	if rawDuration > 0 && !math.IsInf(rawDuration, 0) && !math.IsNaN(rawDuration) {
		info.duration = rawDuration * float64(timecodeScale) / 1e9
	}
	return info, true
}
