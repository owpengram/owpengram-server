package categoryicons

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// Lottie output follows the conventions rlottie (the renderer of every
// Telegram client) expects of a real .tgs export -- see the
// giftpackdefault package doc and docs/gift-packs.md: "v" 5.5.2, every
// drawable inside a "gr" group closed by a "tr" item, RGBA colours, "hd" and
// "nm" on every item, and each item's keys in an export's own order. Go maps
// would sort the keys, so the JSON is written through the ordered obj type.

const (
	// canvasSize is the Lottie canvas edge, as on Telegram's own stickers and
	// custom emoji.
	canvasSize = 512
	frameRate  = 60
	// frames is the (static) animation's length: one second.
	frames = 60
)

type kv struct {
	K string
	V any
}

// obj is a JSON object that keeps its key order.
type obj []kv

func (o obj) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(f.K)
		buf.Write(k)
		buf.WriteByte(':')
		v, err := json.Marshal(f.V)
		if err != nil {
			return nil, err
		}
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// num is a float written with at most three decimals.
type num float64

func (n num) MarshalJSON() ([]byte, error) {
	v := math.Round(float64(n)*1000) / 1000
	if v == 0 {
		v = 0 // no "-0"
	}
	return []byte(strconv.FormatFloat(v, 'f', -1, 64)), nil
}

func static(v any) obj { return obj{{"a", 0}, {"k", v}} }

func pair(p point) []num { return []num{num(p.X), num(p.Y)} }

// lottieJSON renders a parsed icon as a static single-layer Lottie animation
// in white (the client tints it).
func lottieJSON(name string, ic icon) ([]byte, error) {
	scale := canvasSize / math.Max(ic.W, ic.H)
	// Centre a non-square viewBox.
	offset := point{(canvasSize - ic.W*scale) / 2, (canvasSize - ic.H*scale) / 2}
	toCanvas := func(p point) point { return point{p.X*scale + offset.X, p.Y*scale + offset.Y} }

	white := []num{1, 1, 1, 1}
	shapes := make([]any, 0, len(ic.Elements))
	// SVG paints later elements on top; Lottie draws the first item on top.
	for gi := len(ic.Elements) - 1; gi >= 0; gi-- {
		el := ic.Elements[gi]
		items := make([]any, 0, len(el.Paths)+3)
		for pi, sp := range el.Paths {
			vs := make([][]num, len(sp.Nodes))
			ins := make([][]num, len(sp.Nodes))
			outs := make([][]num, len(sp.Nodes))
			for i, n := range sp.Nodes {
				v := toCanvas(n.V)
				vs[i] = pair(v)
				ins[i] = pair(toCanvas(n.In).sub(v))
				outs[i] = pair(toCanvas(n.Out).sub(v))
			}
			items = append(items, obj{
				{"ind", pi},
				{"ty", "sh"},
				{"ix", pi + 1},
				{"ks", obj{{"a", 0}, {"k", obj{{"i", ins}, {"o", outs}, {"v", vs}, {"c", sp.Closed}}}, {"ix", 2}}},
				{"nm", fmt.Sprintf("Path %d", pi+1)},
				{"mn", "ADBE Vector Shape - Group"},
				{"hd", false},
			})
		}
		if el.Paint.Stroke {
			items = append(items, obj{
				{"ty", "st"},
				{"c", static(white)},
				{"o", static(100)},
				{"w", static(num(el.Paint.StrokeWidth * scale))},
				{"lc", el.Paint.LineCap},
				{"lj", el.Paint.LineJoin},
				{"ml", 4},
				{"bm", 0},
				{"nm", "Stroke 1"},
				{"mn", "ADBE Vector Graphic - Stroke"},
				{"hd", false},
			})
		}
		if el.Paint.Fill {
			items = append(items, obj{
				{"ty", "fl"},
				{"c", static(white)},
				{"o", static(100)},
				{"r", 1},
				{"bm", 0},
				{"nm", "Fill 1"},
				{"mn", "ADBE Vector Graphic - Fill"},
				{"hd", false},
			})
		}
		items = append(items, obj{
			{"ty", "tr"},
			{"p", static([]num{0, 0})},
			{"a", static([]num{0, 0})},
			{"s", static([]num{100, 100})},
			{"r", static(0)},
			{"o", static(100)},
			{"sk", static(0)},
			{"sa", static(0)},
			{"nm", "Transform"},
		})
		shapes = append(shapes, obj{
			{"ty", "gr"},
			{"it", items},
			{"nm", el.Name},
			{"np", len(items) - 1},
			{"cix", 2},
			{"bm", 0},
			{"ix", len(shapes) + 1},
			{"mn", "ADBE Vector Group"},
			{"hd", false},
		})
	}
	layer := obj{
		{"ddd", 0},
		{"ind", 1},
		{"ty", 4},
		{"nm", name},
		{"sr", 1},
		{"ks", obj{
			{"o", static(100)},
			{"r", static(0)},
			{"p", static([]num{0, 0, 0})},
			{"a", static([]num{0, 0, 0})},
			{"s", static([]num{100, 100, 100})},
		}},
		{"ao", 0},
		{"shapes", shapes},
		{"ip", 0},
		{"op", frames},
		{"st", 0},
		{"bm", 0},
	}
	root := obj{
		{"v", "5.5.2"},
		{"fr", frameRate},
		{"ip", 0},
		{"op", frames},
		{"w", canvasSize},
		{"h", canvasSize},
		{"nm", name},
		{"ddd", 0},
		{"assets", []any{}},
		{"layers", []any{layer}},
	}
	return json.Marshal(root)
}

// gzipTGS packs Lottie JSON as a .tgs. The gzip header carries no name or
// time, so the same JSON always gives the same bytes.
func gzipTGS(lottie []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(lottie); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
