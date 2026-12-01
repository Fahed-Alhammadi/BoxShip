package branding

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"runtime"
	"strings"
	"testing"
)

// b4PNG is a w×h PNG with a little colour so it is not trivially empty.
func b4PNG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func b4JPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// b4Chunk builds one PNG chunk.
func b4Chunk(typ string, data []byte) []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(len(data)))
	b.WriteString(typ)
	b.Write(data)
	crc := crc32.NewIEEE()
	crc.Write([]byte(typ))
	crc.Write(data)
	_ = binary.Write(&b, binary.BigEndian, crc.Sum32())
	return b.Bytes()
}

// b4WithText inserts tEXt and iTXt chunks right after IHDR.
func b4WithText(p []byte) []byte {
	const ihdrEnd = 8 + 8 + 13 + 4
	out := append([]byte{}, p[:ihdrEnd]...)
	out = append(out, b4Chunk("tEXt", []byte("Comment\x00<script>alert(1)</script>"))...)
	out = append(out, b4Chunk("iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00<x:xmpmeta secret/>"))...)
	return append(out, p[ihdrEnd:]...)
}

// b4Bomb is a tiny PNG whose header declares a w×h image.
func b4Bomb(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6 // 8-bit RGBA
	out := append([]byte{}, pngMagic...)
	out = append(out, b4Chunk("IHDR", ihdr)...)
	out = append(out, b4Chunk("IDAT", []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})...)
	return append(out, b4Chunk("IEND", nil)...)
}

func TestNormalizeAccepts(t *testing.T) {
	cases := []struct {
		name, kind string
		in         []byte
		w, h       int
	}{
		{"png logo", KindLogo, b4PNG(t, 200, 50), 200, 50},
		{"jpeg logo", KindLogo, b4JPEG(t, 64, 64), 64, 64},
		{"smallest logo", KindLogo, b4PNG(t, 16, 16), 16, 16},
		{"largest logo", KindLogo, b4PNG(t, 1024, 16), 1024, 16},
		{"png favicon", KindFavicon, b4PNG(t, 32, 32), 32, 32},
		{"jpeg favicon", KindFavicon, b4JPEG(t, 256, 256), 256, 256},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, w, h, err := Normalize(c.kind, c.in)
			if err != nil {
				t.Fatal(err)
			}
			if w != c.w || h != c.h {
				t.Errorf("size %d×%d, want %d×%d", w, h, c.w, c.h)
			}
			if Sniff(out) != TypePNG {
				t.Fatalf("output is not PNG")
			}
			img, err := png.Decode(bytes.NewReader(out))
			if err != nil || img.Bounds().Dx() != c.w || img.Bounds().Dy() != c.h {
				t.Fatalf("output does not decode: %v", err)
			}
		})
	}
}

func TestNormalizeStripsPayloads(t *testing.T) {
	base := b4PNG(t, 40, 40)
	polyglot := append(append([]byte{}, base...), []byte("<html><script>alert(1)</script></html>")...)
	out, _, _, err := Normalize(KindLogo, polyglot)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(out, polyglot) || bytes.Contains(out, []byte("<script")) {
		t.Fatal("trailing payload kept")
	}
	if !bytes.HasSuffix(out, b4Chunk("IEND", nil)) {
		t.Fatal("output has bytes after IEND")
	}

	withText := b4WithText(base)
	if _, err := png.Decode(bytes.NewReader(withText)); err != nil {
		t.Fatalf("test image broken: %v", err)
	}
	out, _, _, err = Normalize(KindLogo, withText)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"tEXt", "iTXt", "zTXt", "eXIf", "script", "xmpmeta"} {
		if bytes.Contains(out, []byte(s)) {
			t.Errorf("output still has %q", s)
		}
	}
}

func TestNormalizeRefuses(t *testing.T) {
	var gifBuf bytes.Buffer
	_ = gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 32, 32), color.Palette{color.Black, color.White}), nil)
	webp := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 40)...)
	truncated := b4PNG(t, 64, 64)
	truncated = truncated[:len(truncated)/2]
	cases := []struct {
		name, kind string
		in         []byte
		want       error
	}{
		{"svg with script", KindLogo, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ErrUnsupportedType},
		{"xml svg", KindLogo, []byte(`<?xml version="1.0"?><svg/>`), ErrUnsupportedType},
		{"svg with leading space", KindFavicon, []byte("  \n<svg onload=alert(1)/>"), ErrUnsupportedType},
		{"gif", KindLogo, gifBuf.Bytes(), ErrUnsupportedType},
		{"webp", KindLogo, webp, ErrUnsupportedType},
		{"ico", KindFavicon, []byte{0, 0, 1, 0, 1, 0, 16, 16, 0, 0}, ErrUnsupportedType},
		{"html", KindLogo, []byte("<!doctype html><script>alert(1)</script>"), ErrUnsupportedType},
		{"empty", KindLogo, nil, ErrUnsupportedType},
		{"logo 15 px", KindLogo, b4PNG(t, 15, 64), ErrDimensions},
		{"logo 1025 px", KindLogo, b4PNG(t, 1025, 20), ErrDimensions},
		{"favicon not square", KindFavicon, b4PNG(t, 64, 32), ErrDimensions},
		{"favicon 257 px", KindFavicon, b4PNG(t, 257, 257), ErrDimensions},
		{"logo over 1 MiB", KindLogo, append(b4PNG(t, 20, 20), make([]byte, 1<<20)...), ErrTooLarge},
		{"favicon over 256 KiB", KindFavicon, append(b4PNG(t, 20, 20), make([]byte, 256<<10)...), ErrTooLarge},
		{"truncated png", KindLogo, truncated, ErrInvalidImage},
		{"png magic only", KindLogo, pngMagic, ErrInvalidImage},
		{"jpeg magic only", KindLogo, []byte{0xff, 0xd8, 0xff, 0xe0}, ErrInvalidImage},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, _, err := Normalize(c.kind, c.in)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
	if _, _, _, err := Normalize("banner", b4PNG(t, 20, 20)); err == nil {
		t.Error("unknown kind accepted")
	}
}

func TestNormalizeMessages(t *testing.T) {
	_, _, _, err := Normalize(KindLogo, []byte("<svg/>"))
	if err == nil || !strings.Contains(err.Error(), "SVG is not accepted") {
		t.Errorf("svg message %v", err)
	}
	_, _, _, err = Normalize(KindFavicon, b4PNG(t, 64, 32))
	if err == nil || !strings.Contains(err.Error(), "square") || !strings.Contains(err.Error(), "64 × 32") {
		t.Errorf("square message %v", err)
	}
}

// TestNormalizeBomb: a ~70-byte PNG declaring 20000×20000 (1.6 GB of RGBA)
// is refused from its header, before any pixel buffer is allocated.
func TestNormalizeBomb(t *testing.T) {
	bomb := b4Bomb(20000, 20000)
	if len(bomb) > 100 {
		t.Fatalf("bomb is %d bytes", len(bomb))
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, _, _, err := Normalize(KindLogo, bomb)
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrDimensions) {
		t.Fatalf("err = %v", err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n > 256<<10 {
		t.Fatalf("allocated %d bytes for a refused image", n)
	}
	allocs := testing.AllocsPerRun(20, func() { _, _, _, _ = Normalize(KindFavicon, bomb) })
	if allocs > 50 {
		t.Errorf("%v allocations per refused bomb", allocs)
	}
}

func TestSniff(t *testing.T) {
	for in, want := range map[string]string{
		string(pngMagic) + "rest": TypePNG,
		"\xff\xd8\xff\xe0":        TypeJPEG,
		"\x89PNG":                 "",
		"<svg":                    "",
		"GIF89a":                  "",
	} {
		if got := Sniff([]byte(in)); got != want {
			t.Errorf("Sniff(%q) = %q, want %q", in, got, want)
		}
	}
	if MaxBytes(KindLogo) != 1<<20 || MaxBytes(KindFavicon) != 256<<10 || MaxBytes("x") != 0 {
		t.Error("MaxBytes")
	}
}
