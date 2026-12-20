package usecase

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // decode JPEG icons
	"image/png"
	"math"
	"strings"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decode WebP icons
)

// Launcher icon generation for a user-supplied image (a local file or
// a site favicon): the same file set the bundled templates ship — an
// adaptive-icon foreground PNG at every density over a solid
// background, round variants, and square/round fallback mipmaps for
// pre-API 26 launchers.

const (
	// MinIconSize is the smallest usable icon edge: below this the
	// launcher upscale is a blur, so the caller falls back to the
	// default artwork instead of shipping it.
	MinIconSize = 32
	// MaxIconSize bounds decode work for hostile or accidental input.
	MaxIconSize    = 4096
	maxIconPixels  = 16 << 20
	maxIconBytes   = 8 << 20
	iconArtworkBox = 300 // artwork edge inside the 432px (108dp) canvas
)

var iconDensities = []struct {
	name       string
	foreground int // 108dp at this density
	fallback   int // 48dp at this density
}{
	{"mdpi", 108, 48},
	{"hdpi", 162, 72},
	{"xhdpi", 216, 96},
	{"xxhdpi", 324, 144},
	{"xxxhdpi", 432, 192},
}

// DecodeIconImage decodes a PNG, JPEG, WebP or ICO icon under strict
// size limits. SVG is rejected, never rendered: rasterizing it would
// mean executing untrusted markup, so callers fall back to the
// default artwork with a clear warning.
func DecodeIconImage(data []byte) (image.Image, string, error) {
	if len(data) == 0 {
		return nil, "", fmt.Errorf("empty icon file")
	}
	if len(data) > maxIconBytes {
		return nil, "", fmt.Errorf("icon file is %d bytes, limit is %d", len(data), maxIconBytes)
	}
	if isSVG(data) {
		return nil, "", fmt.Errorf("SVG icons are not supported; use a PNG, JPEG, WebP or ICO image")
	}
	if isICO(data) {
		img, err := decodeICO(data)
		if err != nil {
			return nil, "", err
		}
		if err := checkIconSize(img); err != nil {
			return nil, "", err
		}
		return img, "ico", nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("cannot decode icon image: %w", err)
	}
	switch format {
	case "png", "jpeg", "webp":
	default:
		return nil, "", fmt.Errorf("unsupported icon format %q; use PNG, JPEG, WebP or ICO", format)
	}
	if err := checkIconDimensions(cfg.Width, cfg.Height); err != nil {
		return nil, "", err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", fmt.Errorf("cannot decode icon image: %w", err)
	}
	return img, format, nil
}

func isSVG(data []byte) bool {
	head := strings.ToLower(string(data[:min(len(data), 1024)]))
	head = strings.TrimSpace(head)
	return strings.HasPrefix(head, "<") && strings.Contains(head, "<svg")
}

func checkIconSize(img image.Image) error {
	b := img.Bounds()
	return checkIconDimensions(b.Dx(), b.Dy())
}

func checkIconDimensions(w, h int) error {
	if w < MinIconSize || h < MinIconSize {
		return fmt.Errorf("icon is %dx%d, minimum is %dx%d", w, h, MinIconSize, MinIconSize)
	}
	if w > MaxIconSize || h > MaxIconSize || w*h > maxIconPixels {
		return fmt.Errorf("icon is %dx%d, maximum is %dx%d", w, h, MaxIconSize, MaxIconSize)
	}
	return nil
}

// GenerateIconFiles renders the full launcher icon file set for img,
// keyed by project-relative destination path. The artwork is scaled
// into the adaptive-icon safe zone (300 of the 432px canvas) so no
// launcher mask crops it, over a background sampled from the image
// itself: the corner color for opaque artwork, or white/black chosen
// by the artwork luminance when the corners are transparent.
func GenerateIconFiles(img image.Image) (map[string][]byte, error) {
	if err := checkIconSize(img); err != nil {
		return nil, err
	}
	background := iconBackground(img)
	foreground := iconForeground(img)

	// Each density renders independently on the io pool; the
	// foreground/background are read-only while scaling.
	type rendered struct{ fg, square, round []byte }
	sets := make([]rendered, len(iconDensities))
	if err := parallelFor(len(iconDensities), currentBuildLimits().io, func(i int) error {
		dpi := iconDensities[i]
		fg, err := encodePNG(scaleImage(foreground, dpi.foreground, dpi.foreground))
		if err != nil {
			return err
		}
		view := iconFallbackView(foreground, background)
		square, err := encodePNG(scaleImage(view, dpi.fallback, dpi.fallback))
		if err != nil {
			return err
		}
		round, err := encodePNG(roundMask(scaleImage(view, dpi.fallback, dpi.fallback)))
		if err != nil {
			return err
		}
		sets[i] = rendered{fg, square, round}
		return nil
	}); err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for i, dpi := range iconDensities {
		files["res/drawable-"+dpi.name+"/ic_launcher_foreground.png"] = sets[i].fg
		files["res/mipmap-"+dpi.name+"/ic_launcher.png"] = sets[i].square
		files["res/mipmap-"+dpi.name+"/ic_launcher_round.png"] = sets[i].round
	}
	files["res/drawable/ic_launcher_background.xml"] = []byte(iconBackgroundXML(background))
	adaptive := []byte(adaptiveIconXML)
	files["res/mipmap-anydpi-v26/ic_launcher.xml"] = adaptive
	files["res/mipmap-anydpi-v26/ic_launcher_round.xml"] = adaptive
	return files, nil
}

const adaptiveIconXML = `<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@drawable/ic_launcher_background" />
    <foreground android:drawable="@drawable/ic_launcher_foreground" />
</adaptive-icon>
`

func iconBackgroundXML(c color.RGBA) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<vector xmlns:android="http://schemas.android.com/apk/res/android"
    android:width="108dp"
    android:height="108dp"
    android:viewportWidth="108"
    android:viewportHeight="108">
    <path
        android:fillColor="#%02X%02X%02X"
        android:pathData="M0,0h108v108h-108z" />
</vector>
`, c.R, c.G, c.B)
}

// iconForeground places the artwork, scaled to fit the safe-zone box
// with its aspect kept, centered on a transparent 432px canvas.
func iconForeground(img image.Image) *image.RGBA {
	canvas := image.NewRGBA(image.Rect(0, 0, 432, 432))
	b := img.Bounds()
	scale := math.Min(float64(iconArtworkBox)/float64(b.Dx()),
		float64(iconArtworkBox)/float64(b.Dy()))
	w := max(1, int(math.Round(float64(b.Dx())*scale)))
	h := max(1, int(math.Round(float64(b.Dy())*scale)))
	scaled := scaleImage(img, w, h)
	offset := image.Pt((432-w)/2, (432-h)/2)
	draw.Draw(canvas, image.Rectangle{Min: offset, Max: offset.Add(image.Pt(w, h))},
		scaled, image.Point{}, draw.Over)
	return canvas
}

// iconFallbackView composites the foreground over the background and
// crops the center viewport (72 of 108dp) that a launcher mask shows,
// so the pre-API 26 mipmaps frame the artwork like the adaptive icon.
func iconFallbackView(foreground *image.RGBA, background color.RGBA) *image.RGBA {
	base := image.NewRGBA(image.Rect(0, 0, 432, 432))
	draw.Draw(base, base.Bounds(), &image.Uniform{background}, image.Point{}, draw.Src)
	draw.Draw(base, base.Bounds(), foreground, image.Point{}, draw.Over)
	view := image.NewRGBA(image.Rect(0, 0, 288, 288))
	draw.Draw(view, view.Bounds(), base, image.Pt(72, 72), draw.Src)
	return view
}

// iconBackground samples the image corners. Opaque corners give the
// color the artwork was drawn on; transparent corners fall back to
// white, or black when the artwork itself is mostly light and would
// vanish on white.
func iconBackground(img image.Image) color.RGBA {
	b := img.Bounds()
	patch := max(1, min(b.Dx(), b.Dy())/16)
	corners := []image.Point{
		b.Min,
		{b.Max.X - patch, b.Min.Y},
		{b.Min.X, b.Max.Y - patch},
		{b.Max.X - patch, b.Max.Y - patch},
	}
	var r, g, bl, n float64
	for _, corner := range corners {
		for y := corner.Y; y < corner.Y+patch; y++ {
			for x := corner.X; x < corner.X+patch; x++ {
				cr, cg, cb, ca := img.At(x, y).RGBA()
				if ca < 0xF000 {
					continue
				}
				r += float64(cr >> 8)
				g += float64(cg >> 8)
				bl += float64(cb >> 8)
				n++
			}
		}
	}
	if n >= float64(patch*patch) { // at least one opaque corner patch
		return color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 0xFF}
	}
	// Transparent artwork: pick the background by mean luminance of
	// the opaque pixels, sampled on a grid.
	var luminance, samples float64
	step := max(1, min(b.Dx(), b.Dy())/64)
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			cr, cg, cb, ca := img.At(x, y).RGBA()
			if ca < 0x8000 {
				continue
			}
			luminance += 0.2126*float64(cr>>8) + 0.7152*float64(cg>>8) + 0.0722*float64(cb>>8)
			samples++
		}
	}
	if samples > 0 && luminance/samples > 200 {
		return color.RGBA{0, 0, 0, 0xFF}
	}
	return color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}
}

func scaleImage(img image.Image, w, h int) *image.RGBA {
	if img.Bounds().Dx() == w && img.Bounds().Dy() == h {
		out := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(out, out.Bounds(), img, img.Bounds().Min, draw.Src)
		return out
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), xdraw.Over, nil)
	return out
}

// roundMask applies a circular alpha mask with a one-pixel
// anti-aliased edge, for the round fallback mipmap.
func roundMask(img *image.RGBA) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	center := float64(b.Dx()) / 2
	radius := center
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			dx := float64(x-b.Min.X) + 0.5 - center
			dy := float64(y-b.Min.Y) + 0.5 - center
			dist := math.Hypot(dx, dy)
			coverage := math.Min(1, math.Max(0, radius-dist+0.5))
			if coverage >= 1 {
				continue
			}
			c := out.RGBAAt(x, y)
			c.A = uint8(float64(c.A) * coverage)
			out.SetRGBA(x, y, c)
		}
	}
	return out
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode icon PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// --- ICO decoding (largest entry; PNG-embedded or BMP/DIB) ---

func isICO(data []byte) bool {
	return len(data) >= 6 && data[0] == 0 && data[1] == 0 &&
		(data[2] == 1 || data[2] == 2) && data[3] == 0
}

func decodeICO(data []byte) (image.Image, error) {
	count := int(binary.LittleEndian.Uint16(data[4:6]))
	if count == 0 || len(data) < 6+count*16 {
		return nil, fmt.Errorf("invalid ICO file")
	}
	best, bestArea := -1, -1
	for i := range count {
		entry := data[6+i*16:]
		w, h := int(entry[0]), int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		if w*h > bestArea {
			best, bestArea = i, w*h
		}
	}
	entry := data[6+best*16:]
	size := int(binary.LittleEndian.Uint32(entry[8:12]))
	offset := int(binary.LittleEndian.Uint32(entry[12:16]))
	if offset < 0 || size <= 0 || offset+size > len(data) {
		return nil, fmt.Errorf("invalid ICO entry")
	}
	payload := data[offset : offset+size]
	if bytes.HasPrefix(payload, []byte("\x89PNG")) {
		img, err := png.Decode(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("decode ICO PNG entry: %w", err)
		}
		return img, nil
	}
	return decodeICODIB(payload)
}

// decodeICODIB decodes an uncompressed 24/32bpp BMP/DIB icon entry:
// a BITMAPINFOHEADER whose height covers the XOR bitmap plus the AND
// transparency mask stacked below it, rows bottom-up.
func decodeICODIB(data []byte) (image.Image, error) {
	if len(data) < 40 {
		return nil, fmt.Errorf("invalid ICO bitmap")
	}
	headerSize := int(binary.LittleEndian.Uint32(data[0:4]))
	width := int(int32(binary.LittleEndian.Uint32(data[4:8])))       // #nosec G115 -- wrapped values go negative and are rejected below
	height := int(int32(binary.LittleEndian.Uint32(data[8:12]))) / 2 // #nosec G115 -- same rejection below
	bpp := int(binary.LittleEndian.Uint16(data[14:16]))
	compression := binary.LittleEndian.Uint32(data[16:20])
	if headerSize < 40 || width <= 0 || height <= 0 || compression != 0 ||
		(bpp != 24 && bpp != 32) {
		return nil, fmt.Errorf("unsupported ICO bitmap (%dx%d, %dbpp)", width, height, bpp)
	}
	if err := checkIconDimensions(width, height); err != nil {
		return nil, err
	}
	rowSize := ((width*bpp + 31) / 32) * 4
	pixels := headerSize
	if pixels+rowSize*height > len(data) {
		return nil, fmt.Errorf("truncated ICO bitmap")
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	hasAlpha := false
	for y := range height {
		row := data[pixels+(height-1-y)*rowSize:]
		for x := range width {
			px := row[x*(bpp/8):]
			a := uint8(0xFF)
			if bpp == 32 {
				a = px[3]
				if a != 0 {
					hasAlpha = true
				}
			}
			img.SetRGBA(x, y, color.RGBA{px[2], px[1], px[0], a})
		}
	}
	if bpp == 32 && !hasAlpha {
		// No alpha channel in use: transparency lives in the AND
		// mask below the XOR bitmap.
		maskRow := ((width + 31) / 32) * 4
		mask := pixels + rowSize*height
		if mask+maskRow*height <= len(data) {
			for y := range height {
				row := data[mask+(height-1-y)*maskRow:]
				for x := range width {
					if row[x/8]&(1<<(7-uint(x%8))) != 0 {
						c := img.RGBAAt(x, y)
						c.A = 0
						img.SetRGBA(x, y, c)
					}
				}
			}
		} else {
			for y := range height {
				for x := range width {
					c := img.RGBAAt(x, y)
					c.A = 0xFF
					img.SetRGBA(x, y, c)
				}
			}
		}
	}
	return img, nil
}
