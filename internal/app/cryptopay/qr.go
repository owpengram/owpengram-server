package cryptopay

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"

	"rsc.io/qr"
)

// QRCodeJPEG renders text (a payment URI) as a QR code image with a quiet
// zone, about 640 px wide, as a JPEG photo every client displays.
func QRCodeJPEG(text string) ([]byte, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	const quiet = 4
	modules := code.Size + 2*quiet
	scale := 640 / modules
	if scale < 4 {
		scale = 4
	}
	side := modules * scale
	img := image.NewGray(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	black := color.Gray{Y: 0}
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if !code.Black(x, y) {
				continue
			}
			x0, y0 := (x+quiet)*scale, (y+quiet)*scale
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetGray(x0+dx, y0+dy, black)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
