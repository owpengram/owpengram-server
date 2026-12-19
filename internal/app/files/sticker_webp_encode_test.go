package files

import (
	"bytes"
	"image"
	"image/color"
	"math/rand"
	"testing"

	"golang.org/x/image/webp"
)

func TestEncodeLosslessWebPRoundTrips(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	cases := map[string]func(x, y int) color.NRGBA{
		"solid":       func(x, y int) color.NRGBA { return color.NRGBA{R: 200, G: 30, B: 90, A: 255} },
		"transparent": func(x, y int) color.NRGBA { return color.NRGBA{} },
		"gradient":    func(x, y int) color.NRGBA { return color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: 255} },
		"alpha": func(x, y int) color.NRGBA {
			if (x/7+y/5)%2 == 0 {
				return color.NRGBA{R: 10, G: 250, B: 3, A: uint8(x * 3)}
			}
			return color.NRGBA{}
		},
		"noise": func(x, y int) color.NRGBA {
			return color.NRGBA{R: uint8(rng.Intn(256)), G: uint8(rng.Intn(256)), B: uint8(rng.Intn(256)), A: uint8(rng.Intn(256))}
		},
		"stripes": func(x, y int) color.NRGBA {
			v := uint8((x % 3) * 100)
			return color.NRGBA{R: v, G: v, B: 255 - v, A: 255}
		},
	}
	sizes := []image.Point{{1, 1}, {2, 1}, {7, 3}, {100, 100}, {512, 317}}
	for name, fill := range cases {
		for _, size := range sizes {
			src := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
			for y := 0; y < size.Y; y++ {
				for x := 0; x < size.X; x++ {
					src.SetNRGBA(x, y, fill(x, y))
				}
			}
			data, err := encodeLosslessWebP(src)
			if err != nil {
				t.Fatalf("%s %v: encode: %v", name, size, err)
			}
			got, err := webp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s %v: decode: %v", name, size, err)
			}
			if got.Bounds() != src.Bounds() {
				t.Fatalf("%s %v: bounds %v", name, size, got.Bounds())
			}
			for y := 0; y < size.Y; y++ {
				for x := 0; x < size.X; x++ {
					want := src.NRGBAAt(x, y)
					r, g, b, a := got.At(x, y).RGBA()
					have := color.NRGBAModel.Convert(color.RGBA64{R: uint16(r), G: uint16(g), B: uint16(b), A: uint16(a)}).(color.NRGBA)
					if want.A == 0 && have.A == 0 {
						continue
					}
					if nrgba, ok := got.(*image.NRGBA); ok {
						have = nrgba.NRGBAAt(x, y)
					}
					if have != want {
						t.Fatalf("%s %v: pixel (%d,%d) = %v, want %v", name, size, x, y, have, want)
					}
				}
			}
		}
	}
}
