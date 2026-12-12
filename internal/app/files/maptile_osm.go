package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"path/filepath"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"telesrv/internal/maptiles"
)

// 本文件实现 geo 消息地图缩略图的 OSM 数据源：未配置 Mapbox token（或 Mapbox 失败）时，
// 用本服务 /maptiles 代理缓存的同一批 OSM 256px 瓦片拼出 (lat,long,zoom,w,h,scale)
// 对应的静态图，右下角写 "© OpenStreetMap contributors"，JPEG 编码。不画定位针：与 Mapbox
// 静态图一致，TDesktop（st::historyMapPoint）与 DrKLO（ChatMessageCell）自己在中心叠加 marker。
// 合成结果走与 Mapbox 完全相同的 mapTileProxy 缓存（原子落盘、内存兜底、负缓存、限速），
// 因此同一次下载的所有 offset/limit 分片字节一致；瓦片抓取失败时回退确定性占位图。
//
// 清晰度：scale>=2 时用 zoom+1 的瓦片（同一地理范围 2 倍像素）输出 @2x，与 Mapbox 路径
// 的 @2x 一致（scale 3 同样按 2x，客户端自适应缩放）；超过 OSM 最大 zoom 19 的部分放大。

const (
	osmTileSize           = 256
	osmPreviewMaxTiles    = 100
	osmPreviewTimeout     = 20 * time.Second
	osmPreviewParallel    = 4
	osmPreviewJPEGQuality = 88
	osmPreviewCacheSubdir = "osm-static"
	// osmMaxLat 是 Web Mercator 的纬度上限。
	osmMaxLat = 85.05112878
)

// OSMTileGetter 是 OSM 瓦片源（*maptiles.Source）。
type OSMTileGetter interface {
	Get(ctx context.Context, z, x, y int) ([]byte, error)
}

// WithOSMMapPreviews 让 geo 缩略图在没有 Mapbox token（或 Mapbox 失败）时用 OSM 瓦片合成。
// src 为 nil（TELESRV_MAP_TILES_ENABLED=false）时不启用，保持占位图。
func WithOSMMapPreviews(src OSMTileGetter, cacheDir, attribution string) Option {
	return func(s *Service) {
		if src == nil || cacheDir == "" {
			return
		}
		if p, ok := src.(*maptiles.Source); ok && p == nil {
			return
		}
		p := newMapTileProxy(filepath.Join(cacheDir, osmPreviewCacheSubdir))
		p.keyPrefix = "osm1"
		p.render = func(lat, long float64, w, h, zoom int, retina string) ([]byte, error) {
			return renderOSMPreview(src, attribution, lat, long, w, h, zoom, retina != "")
		}
		s.osmPreviews = p
	}
}

// renderOSMPreview 合成 w×h（retina 时 2w×2h 像素）的地图，中心为 (lat,long)。
func renderOSMPreview(src OSMTileGetter, attribution string, lat, long float64, w, h, zoom int, retina bool) ([]byte, error) {
	r := 1
	tileZoom := zoom
	if retina {
		r = 2
		tileZoom++
	}
	outW, outH := w*r, h*r
	// 超过 OSM 最大 zoom 时用最深一级瓦片放大 f 倍。
	f := 1
	for tileZoom > maptiles.MaxZoom {
		tileZoom--
		f *= 2
	}
	srcW, srcH := (outW+f-1)/f, (outH+f-1)/f

	n := 1 << tileZoom
	world := float64(n * osmTileSize)
	lat = math.Max(-osmMaxLat, math.Min(osmMaxLat, lat))
	latRad := lat * math.Pi / 180
	cx := (long + 180) / 360 * world
	cy := (1 - math.Log(math.Tan(latRad)+1/math.Cos(latRad))/math.Pi) / 2 * world
	x0 := int(math.Floor(cx - float64(srcW)/2))
	y0 := int(math.Floor(cy - float64(srcH)/2))
	tx0, tx1 := floorDiv(x0, osmTileSize), floorDiv(x0+srcW-1, osmTileSize)
	ty0, ty1 := floorDiv(y0, osmTileSize), floorDiv(y0+srcH-1, osmTileSize)
	if (tx1-tx0+1)*(ty1-ty0+1) > osmPreviewMaxTiles {
		return nil, fmt.Errorf("osm preview needs too many tiles: %dx%d", tx1-tx0+1, ty1-ty0+1)
	}

	type job struct{ tx, ty, wx int }
	var jobs []job
	for ty := ty0; ty <= ty1; ty++ {
		if ty < 0 || ty >= n {
			continue // 极区之外：保留底色
		}
		for tx := tx0; tx <= tx1; tx++ {
			jobs = append(jobs, job{tx: tx, ty: ty, wx: ((tx % n) + n) % n})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), osmPreviewTimeout)
	defer cancel()
	tiles := make([]image.Image, len(jobs))
	errs := make([]error, len(jobs))
	sem := make(chan struct{}, osmPreviewParallel)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j job) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			data, err := src.Get(ctx, tileZoom, j.wx, j.ty)
			if err != nil {
				errs[i] = err
				return
			}
			img, _, err := image.Decode(bytes.NewReader(data))
			if err != nil {
				errs[i] = fmt.Errorf("decode osm tile %d/%d/%d: %w", tileZoom, j.wx, j.ty, err)
				return
			}
			tiles[i] = img
		}(i, j)
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	canvas := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	fillRect(canvas, 0, 0, srcW, srcH, color.RGBA{R: 0xF2, G: 0xEF, B: 0xE9, A: 0xFF})
	for i, j := range jobs {
		at := image.Pt(j.tx*osmTileSize-x0, j.ty*osmTileSize-y0)
		b := tiles[i].Bounds()
		xdraw.Draw(canvas, image.Rectangle{Min: at, Max: at.Add(b.Size())}, tiles[i], b.Min, xdraw.Src)
	}
	out := canvas
	if f > 1 {
		out = image.NewRGBA(image.Rect(0, 0, outW, outH))
		xdraw.CatmullRom.Scale(out, out.Bounds(), canvas, canvas.Bounds(), xdraw.Src, nil)
	}
	drawOSMAttribution(out, attribution, r)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: osmPreviewJPEGQuality}); err != nil {
		return nil, fmt.Errorf("encode osm preview: %w", err)
	}
	return buf.Bytes(), nil
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

var (
	attributionFontOnce sync.Once
	attributionFont     *opentype.Font
)

// drawOSMAttribution 在右下角画半透明底的署名；放不下时缩短为 "© OpenStreetMap"，
// 仍放不下则不画（小尺寸缩略图）。
func drawOSMAttribution(img *image.RGBA, text string, scale int) {
	if text == "" {
		return
	}
	attributionFontOnce.Do(func() {
		attributionFont, _ = opentype.Parse(goregular.TTF)
	})
	if attributionFont == nil {
		return
	}
	face, err := opentype.NewFace(attributionFont, &opentype.FaceOptions{
		Size: float64(9 * scale), DPI: 72, Hinting: font.HintingFull,
	})
	if err != nil {
		return
	}
	defer face.Close()
	bounds := img.Bounds()
	pad := 2 * scale
	drawer := &font.Drawer{Dst: img, Src: image.NewUniform(color.RGBA{R: 0x33, G: 0x33, B: 0x33, A: 0xFF}), Face: face}
	candidates := []string{text}
	if text == maptiles.DefaultAttribution {
		candidates = append(candidates, "© OpenStreetMap")
	}
	for _, s := range candidates {
		width := drawer.MeasureString(s).Ceil()
		if width+2*pad > bounds.Dx()*3/4 {
			continue
		}
		metrics := face.Metrics()
		height := (metrics.Ascent + metrics.Descent).Ceil()
		box := image.Rect(bounds.Max.X-width-2*pad, bounds.Max.Y-height-2*pad, bounds.Max.X, bounds.Max.Y)
		xdraw.Draw(img, box, image.NewUniform(color.NRGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xB4}), image.Point{}, xdraw.Over)
		drawer.Dot = fixed.P(box.Min.X+pad, box.Min.Y+pad+metrics.Ascent.Ceil())
		drawer.DrawString(s)
		return
	}
}
