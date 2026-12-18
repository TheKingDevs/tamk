package usecase

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func solidIcon(size int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeIconImageFormats(t *testing.T) {
	red := solidIcon(64, color.RGBA{200, 30, 30, 255})

	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, red, nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString(
		"UklGRlAAAABXRUJQVlA4IEQAAADwAwCdASpAAEAAPjEYi0QiIaERBAAgAwS0gDsAfgAAEZ9x1gArxCmAAP72vgf//MEr8g3ah//+lwfpcH6XB/6LgAAAAA==")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		data   []byte
		format string
	}{
		{"png", pngBytes(t, red), "png"},
		{"jpeg", jpg.Bytes(), "jpeg"},
		{"webp", webp, "webp"},
		{"ico-png-entry", icoWithPNGEntry(t, pngBytes(t, red), 64), "ico"},
		{"ico-dib-entry", icoWithDIBEntry(48), "ico"},
	} {
		img, format, err := DecodeIconImage(tc.data)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if format != tc.format {
			t.Errorf("%s: format %q, want %q", tc.name, format, tc.format)
		}
		if img.Bounds().Dx() < MinIconSize {
			t.Errorf("%s: decoded %v, want at least %dpx", tc.name, img.Bounds(), MinIconSize)
		}
	}
}

func TestDecodeIconImageRejects(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><rect width="100" height="100"/></svg>`), "SVG"},
		{"svg-xml", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>`), "SVG"},
		{"tiny", pngBytes(t, solidIcon(16, color.RGBA{0, 0, 0, 255})), "minimum"},
		{"garbage", []byte("not an image at all, just text padding"), "decode"},
		{"empty", nil, "empty"},
	} {
		if _, _, err := DecodeIconImage(tc.data); err == nil ||
			!strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}

func icoWithPNGEntry(t *testing.T, pngData []byte, size int) []byte {
	t.Helper()
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, []uint16{0, 1, 1})
	buf.WriteByte(byte(size))
	buf.WriteByte(byte(size))
	buf.Write([]byte{0, 0, 1, 0, 32, 0})
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pngData)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6+16))
	buf.Write(pngData)
	return buf.Bytes()
}

// icoWithDIBEntry builds a 32bpp BMP/DIB icon entry (blue square,
// alpha 0 everywhere so transparency comes from the AND mask, which
// is all-clear here: fully opaque).
func icoWithDIBEntry(size int) []byte {
	rowSize := size * 4
	dib := make([]byte, 40+rowSize*size+((size+31)/32)*4*size)
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(size))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(size*2))
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 32)
	for i := 40; i < 40+rowSize*size; i += 4 {
		dib[i+0] = 220 // B
		dib[i+1] = 40  // G
		dib[i+2] = 40  // R
		dib[i+3] = 0   // A unused
	}
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, []uint16{0, 1, 1})
	buf.WriteByte(byte(size))
	buf.WriteByte(byte(size))
	buf.Write([]byte{0, 0, 1, 0, 32, 0})
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(dib)))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6+16))
	buf.Write(dib)
	return buf.Bytes()
}

func TestGenerateIconFiles(t *testing.T) {
	files, err := GenerateIconFiles(solidIcon(256, color.RGBA{200, 30, 30, 255}))
	if err != nil {
		t.Fatal(err)
	}
	// 5 densities x (foreground + square + round) + background + 2 adaptive.
	if len(files) != 18 {
		t.Errorf("generated %d files, want 18", len(files))
	}
	for dest, want := range map[string]int{
		"res/drawable-mdpi/ic_launcher_foreground.png":    108,
		"res/drawable-xxxhdpi/ic_launcher_foreground.png": 432,
		"res/mipmap-mdpi/ic_launcher.png":                 48,
		"res/mipmap-xxxhdpi/ic_launcher_round.png":        192,
	} {
		cfg, err := png.DecodeConfig(bytes.NewReader(files[dest]))
		if err != nil || cfg.Width != want || cfg.Height != want {
			t.Errorf("%s = %dx%d (%v), want %dx%d", dest, cfg.Width, cfg.Height, err, want, want)
		}
	}
	if bg := string(files["res/drawable/ic_launcher_background.xml"]); !strings.Contains(bg, "#C81E1E") {
		t.Errorf("background not sampled from opaque corners:\n%s", bg)
	}
	if adaptive := string(files["res/mipmap-anydpi-v26/ic_launcher.xml"]); !strings.Contains(adaptive, "<adaptive-icon") {
		t.Errorf("adaptive icon malformed:\n%s", adaptive)
	}
	// Round fallback corners are transparent, center opaque.
	round, err := png.Decode(bytes.NewReader(files["res/mipmap-xxxhdpi/ic_launcher_round.png"]))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := round.At(0, 0).RGBA(); a != 0 {
		t.Errorf("round corner alpha = %d, want 0", a)
	}
	if _, _, _, a := round.At(96, 96).RGBA(); a != 0xFFFF {
		t.Errorf("round center alpha = %d, want opaque", a)
	}
}

// Transparent artwork gets a background it cannot vanish into:
// light artwork on black, dark artwork on white.
func TestIconBackgroundTransparentArtwork(t *testing.T) {
	light := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 32; y < 96; y++ {
		for x := 32; x < 96; x++ {
			light.SetRGBA(x, y, color.RGBA{250, 250, 250, 255})
		}
	}
	if bg := iconBackground(light); bg != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("light artwork background = %v, want black", bg)
	}
	dark := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 32; y < 96; y++ {
		for x := 32; x < 96; x++ {
			dark.SetRGBA(x, y, color.RGBA{20, 20, 20, 255})
		}
	}
	if bg := iconBackground(dark); bg != (color.RGBA{255, 255, 255, 255}) {
		t.Errorf("dark artwork background = %v, want white", bg)
	}
}
