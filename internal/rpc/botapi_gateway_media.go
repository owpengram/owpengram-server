package rpc

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif"  // image.DecodeConfig of sticker uploads
	_ "image/jpeg" // image.DecodeConfig of sticker uploads
	_ "image/png"  // image.DecodeConfig of sticker uploads
	"math"
	"mime"
	"net/http"
	"path"
	"strings"

	_ "golang.org/x/image/webp" // image.DecodeConfig of .webp stickers

	"telesrv/internal/domain"
)

// botAPIDefaultStickerSide is the side of a Telegram sticker canvas; it is
// used when an uploaded sticker's size cannot be read (.tgs, .webm).
const botAPIDefaultStickerSide = 512

// botAPIProbeUpload fills in what a Bot API multipart upload usually leaves
// out and Telegram's own servers detect from the file: the MIME type (most
// HTTP libraries send application/octet-stream), and the width, height and
// duration of videos, voice notes, audio and stickers. Values the bot passed
// explicitly always win. Files that cannot be read keep the caller's values.
func botAPIProbeUpload(kind string, file domain.BotAPIFileInput) domain.BotAPIFileInput {
	if len(file.Bytes) == 0 {
		return file
	}
	file.MimeType = botAPIUploadMimeType(kind, file)
	switch kind {
	case "video", "animation", "video_note":
		if width, height, duration, ok := probeMP4(file.Bytes); ok {
			if file.Width <= 0 {
				file.Width = width
			}
			if file.Height <= 0 {
				file.Height = height
			}
			if file.Duration <= 0 {
				file.Duration = roundedSeconds(duration)
			}
		}
	case "voice", "audio":
		if file.Duration <= 0 {
			if duration, ok := probeOggDuration(file.Bytes); ok {
				file.Duration = roundedSeconds(duration)
			} else if duration, ok := probeMP3Duration(file.Bytes); ok {
				file.Duration = roundedSeconds(duration)
			}
		}
	case "sticker":
		if file.Width <= 0 || file.Height <= 0 {
			width, height := botAPIDefaultStickerSide, botAPIDefaultStickerSide
			if config, _, err := image.DecodeConfig(bytes.NewReader(file.Bytes)); err == nil && config.Width > 0 && config.Height > 0 {
				width, height = config.Width, config.Height
			}
			file.Width, file.Height = width, height
		}
	}
	return file
}

func roundedSeconds(seconds float64) int {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0
	}
	rounded := int(math.Round(seconds))
	if rounded < 1 {
		rounded = 1
	}
	return rounded
}

// botAPIUploadMimeType keeps a specific Content-Type from the multipart part,
// and otherwise derives one from the file name, then from the content, then
// from the send method.
func botAPIUploadMimeType(kind string, file domain.BotAPIFileInput) string {
	if declared := mimeBase(file.MimeType); declared != "" && declared != "application/octet-stream" {
		return file.MimeType
	}
	switch strings.ToLower(path.Ext(file.FileName)) {
	case ".tgs":
		return "application/x-tgsticker"
	case ".oga", ".ogg", ".opus":
		return "audio/ogg"
	case ".webm":
		return "video/webm"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".webp":
		return "image/webp"
	case "":
	default:
		if byExtension := mimeBase(mime.TypeByExtension(path.Ext(file.FileName))); byExtension != "" && byExtension != "application/octet-stream" {
			return byExtension
		}
	}
	switch sniffed := mimeBase(http.DetectContentType(file.Bytes)); {
	case sniffed == "application/ogg":
		return "audio/ogg"
	case sniffed != "" && sniffed != "application/octet-stream" && !strings.HasPrefix(sniffed, "text/"):
		return sniffed
	}
	switch kind {
	case "voice":
		return "audio/ogg"
	case "audio":
		return "audio/mpeg"
	case "video", "animation", "video_note":
		return "video/mp4"
	case "sticker":
		return "image/webp"
	}
	return file.MimeType
}

func mimeBase(value string) string {
	base, _, _ := strings.Cut(value, ";")
	return strings.ToLower(strings.TrimSpace(base))
}

// mp4Boxes calls visit for every box in data (one level), stopping when visit
// returns false or the data is malformed.
func mp4Boxes(data []byte, visit func(kind string, payload []byte) bool) {
	for offset := 0; offset+8 <= len(data); {
		size := uint64(binary.BigEndian.Uint32(data[offset : offset+4]))
		kind := string(data[offset+4 : offset+8])
		header := uint64(8)
		switch size {
		case 1:
			if offset+16 > len(data) {
				return
			}
			size, header = binary.BigEndian.Uint64(data[offset+8:offset+16]), 16
		case 0:
			size = uint64(len(data) - offset)
		}
		if size < header || size > uint64(len(data)-offset) {
			return
		}
		if !visit(kind, data[offset+int(header):offset+int(size)]) {
			return
		}
		offset += int(size)
	}
}

// probeMP4 reads the display size of the first visual track (tkhd) and the
// movie duration (mvhd) of an ISO-BMFF (MP4/MOV) file.
func probeMP4(data []byte) (width, height int, duration float64, ok bool) {
	var moov []byte
	mp4Boxes(data, func(kind string, payload []byte) bool {
		if kind == "moov" {
			moov = payload
			return false
		}
		return true
	})
	if moov == nil {
		return 0, 0, 0, false
	}
	mp4Boxes(moov, func(kind string, payload []byte) bool {
		switch kind {
		case "mvhd":
			duration = mvhdDuration(payload)
		case "trak":
			if width == 0 || height == 0 {
				mp4Boxes(payload, func(kind string, tkhd []byte) bool {
					if kind == "tkhd" {
						width, height = tkhdSize(tkhd)
						return false
					}
					return true
				})
			}
		}
		return true
	})
	return width, height, duration, width > 0 && height > 0 || duration > 0
}

func mvhdDuration(payload []byte) float64 {
	if len(payload) < 4 {
		return 0
	}
	var timescale uint32
	var units uint64
	switch payload[0] {
	case 0:
		if len(payload) < 20 {
			return 0
		}
		timescale = binary.BigEndian.Uint32(payload[12:16])
		units = uint64(binary.BigEndian.Uint32(payload[16:20]))
	case 1:
		if len(payload) < 32 {
			return 0
		}
		timescale = binary.BigEndian.Uint32(payload[20:24])
		units = binary.BigEndian.Uint64(payload[24:32])
	default:
		return 0
	}
	if timescale == 0 || units == math.MaxUint64 || units == math.MaxUint32 {
		return 0
	}
	return float64(units) / float64(timescale)
}

// tkhdSize returns a track header's presentation size, swapped when the
// matrix rotates the track by 90 or 270 degrees.
func tkhdSize(payload []byte) (int, int) {
	matrixOffset := 40 // version 0: 4 flags + 4+4+4+4+4 + 8 + 2+2+2+2
	if len(payload) > 0 && payload[0] == 1 {
		matrixOffset = 52
	}
	if len(payload) < matrixOffset+44 {
		return 0, 0
	}
	matrix := payload[matrixOffset : matrixOffset+36]
	width := int(binary.BigEndian.Uint32(payload[matrixOffset+36:matrixOffset+40]) >> 16)
	height := int(binary.BigEndian.Uint32(payload[matrixOffset+40:matrixOffset+44]) >> 16)
	a := int32(binary.BigEndian.Uint32(matrix[0:4]))
	d := int32(binary.BigEndian.Uint32(matrix[16:20]))
	if a == 0 && d == 0 {
		width, height = height, width
	}
	return width, height
}

// probeOggDuration reads the length of an Ogg Opus or Ogg Vorbis file from
// the granule position of its last page.
func probeOggDuration(data []byte) (float64, bool) {
	if !bytes.HasPrefix(data, []byte("OggS")) {
		return 0, false
	}
	head := data
	if len(head) > 4096 {
		head = head[:4096]
	}
	rate, preSkip := 0.0, 0.0
	if index := bytes.Index(head, []byte("OpusHead")); index >= 0 && index+12 <= len(head) {
		rate = 48000
		preSkip = float64(binary.LittleEndian.Uint16(head[index+10 : index+12]))
	} else if index := bytes.Index(head, []byte("\x01vorbis")); index >= 0 && index+16 <= len(head) {
		rate = float64(binary.LittleEndian.Uint32(head[index+12 : index+16]))
	}
	if rate <= 0 {
		return 0, false
	}
	for end := len(data); end > 0; {
		index := bytes.LastIndex(data[:end], []byte("OggS"))
		if index < 0 {
			return 0, false
		}
		if index+14 <= len(data) && data[index+4] == 0 {
			granule := int64(binary.LittleEndian.Uint64(data[index+6 : index+14]))
			if granule > 0 {
				return (float64(granule) - preSkip) / rate, true
			}
		}
		end = index
	}
	return 0, false
}

var (
	mp3BitratesV1 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitratesV2 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mp3Rates      = [4][3]int{{11025, 12000, 8000}, {}, {22050, 24000, 16000}, {44100, 48000, 32000}}
)

// probeMP3Duration estimates the length of an MPEG-1/2/2.5 Layer III file:
// exactly from a Xing/Info or VBRI frame count, otherwise from the first
// frame's bitrate (constant bitrate files).
func probeMP3Duration(data []byte) (float64, bool) {
	offset := 0
	if len(data) >= 10 && bytes.HasPrefix(data, []byte("ID3")) {
		size := int(data[6]&0x7f)<<21 | int(data[7]&0x7f)<<14 | int(data[8]&0x7f)<<7 | int(data[9]&0x7f)
		offset = 10 + size
		if data[5]&0x10 != 0 {
			offset += 10
		}
	}
	limit := offset + 64<<10
	if limit > len(data)-4 {
		limit = len(data) - 4
	}
	for ; offset < limit; offset++ {
		if data[offset] != 0xff || data[offset+1]&0xe0 != 0xe0 {
			continue
		}
		version := int(data[offset+1]>>3) & 3
		layer := int(data[offset+1]>>1) & 3
		bitrateIndex := int(data[offset+2] >> 4)
		rateIndex := int(data[offset+2]>>2) & 3
		if version == 1 || layer != 1 || bitrateIndex == 0 || bitrateIndex == 15 || rateIndex == 3 {
			continue
		}
		rate := mp3Rates[version][rateIndex]
		bitrate := mp3BitratesV2[bitrateIndex]
		samplesPerFrame, sideInfo := 576, 17
		mono := data[offset+3]>>6 == 3
		if version == 3 {
			bitrate, samplesPerFrame, sideInfo = mp3BitratesV1[bitrateIndex], 1152, 32
			if mono {
				sideInfo = 17
			}
		} else if mono {
			sideInfo = 9
		}
		if frames, ok := mp3FrameCount(data, offset, sideInfo); ok {
			return float64(frames) * float64(samplesPerFrame) / float64(rate), true
		}
		return float64(len(data)-offset) * 8 / float64(bitrate*1000), true
	}
	return 0, false
}

func mp3FrameCount(data []byte, frame, sideInfo int) (uint32, bool) {
	xing := frame + 4 + sideInfo
	if xing+12 <= len(data) && (bytes.Equal(data[xing:xing+4], []byte("Xing")) || bytes.Equal(data[xing:xing+4], []byte("Info"))) {
		if binary.BigEndian.Uint32(data[xing+4:xing+8])&1 != 0 {
			frames := binary.BigEndian.Uint32(data[xing+8 : xing+12])
			return frames, frames > 0
		}
	}
	vbri := frame + 4 + 32
	if vbri+18 <= len(data) && bytes.Equal(data[vbri:vbri+4], []byte("VBRI")) {
		frames := binary.BigEndian.Uint32(data[vbri+14 : vbri+18])
		return frames, frames > 0
	}
	return 0, false
}
