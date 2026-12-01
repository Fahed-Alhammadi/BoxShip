package branding

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Image types an upload may have (by magic bytes).
const (
	TypePNG  = "image/png"
	TypeJPEG = "image/jpeg"
)

var (
	pngMagic  = []byte("\x89PNG\r\n\x1a\n")
	jpegMagic = []byte{0xff, 0xd8, 0xff}
)

// ErrInvalidImage is a PNG or JPEG that cannot be read.
var ErrInvalidImage = errors.New("the image could not be read; it may be damaged")

// limits are the upload rules of one kind.
type limits struct {
	maxBytes int // body and re-encoded PNG
	minSide  int
	maxSide  int
	square   bool
}

func limitsOf(kind string) (limits, bool) {
	switch kind {
	case KindLogo:
		return limits{maxBytes: validate.MaxLogoBytes, minSide: 16, maxSide: 1024}, true
	case KindFavicon:
		return limits{maxBytes: validate.MaxFaviconBytes, minSide: 16, maxSide: 256, square: true}, true
	}
	return limits{}, false
}

// MaxBytes is the upload size limit of kind (0 for an unknown kind).
func MaxBytes(kind string) int {
	l, _ := limitsOf(kind)
	return l.maxBytes
}

// Sniff returns TypePNG or TypeJPEG from data's magic bytes, or "" for
// anything else (SVG, GIF, WebP, ICO, HTML…).
func Sniff(data []byte) string {
	switch {
	case bytes.HasPrefix(data, pngMagic):
		return TypePNG
	case bytes.HasPrefix(data, jpegMagic):
		return TypeJPEG
	}
	return ""
}

// decodeSlot lets one image decode run at a time, so concurrent uploads
// cannot multiply the memory a decode needs.
var decodeSlot = make(chan struct{}, 1)

// Normalize checks an uploaded image of kind and re-encodes it as PNG. The
// type comes from the magic bytes (PNG or JPEG only); the dimensions are
// read from the header and checked before any pixel is decoded, so a small
// file declaring a huge image cannot allocate it. Re-encoding drops every
// metadata chunk and anything appended to the file (polyglots).
func Normalize(kind string, data []byte) (out []byte, w, h int, err error) {
	return normalize(context.Background(), kind, data)
}

// normalize is Normalize that stops waiting for the decode slot when ctx
// ends (the uploader went away).
func normalize(ctx context.Context, kind string, data []byte) (out []byte, w, h int, err error) {
	lim, ok := limitsOf(kind)
	if !ok {
		return nil, 0, 0, fmt.Errorf("unknown image kind %q", kind)
	}
	if len(data) > lim.maxBytes {
		return nil, 0, 0, fmt.Errorf("%w: the limit is %d KiB", ErrTooLarge, lim.maxBytes>>10)
	}
	var (
		decodeConfig func([]byte) (image.Config, error)
		decode       func([]byte) (image.Image, error)
	)
	switch Sniff(data) {
	case TypePNG:
		decodeConfig = func(b []byte) (image.Config, error) { return png.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }
	case TypeJPEG:
		decodeConfig = func(b []byte) (image.Config, error) { return jpeg.DecodeConfig(bytes.NewReader(b)) }
		decode = func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) }
	default:
		return nil, 0, 0, ErrUnsupportedType
	}

	cfg, err := decodeConfig(data)
	if err != nil {
		return nil, 0, 0, ErrInvalidImage
	}
	if err := checkSize(kind, lim, cfg.Width, cfg.Height); err != nil {
		return nil, 0, 0, err
	}

	if Sniff(data) == TypeJPEG {
		// A progressive JPEG can repeat scans over the whole image; each one
		// costs a full pass in the decoder, which cannot be cancelled.
		if err := checkJPEGScans(data); err != nil {
			return nil, 0, 0, err
		}
	}

	select {
	case decodeSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, 0, ctx.Err()
	}
	defer func() { <-decodeSlot }()
	img, err := decode(data)
	if err != nil {
		return nil, 0, 0, ErrInvalidImage
	}
	b := img.Bounds()
	if err := checkSize(kind, lim, b.Dx(), b.Dy()); err != nil {
		return nil, 0, 0, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, 0, 0, fmt.Errorf("encode png: %w", err)
	}
	if buf.Len() > lim.maxBytes {
		return nil, 0, 0, fmt.Errorf("%w: as PNG it is %d KiB, the limit is %d KiB; use a smaller or simpler image",
			ErrTooLarge, (buf.Len()+1023)>>10, lim.maxBytes>>10)
	}
	return buf.Bytes(), b.Dx(), b.Dy(), nil
}

func checkSize(kind string, lim limits, w, h int) error {
	if w < lim.minSide || h < lim.minSide || w > lim.maxSide || h > lim.maxSide {
		return fmt.Errorf("%w: a %s must be %d to %d pixels on each side (this one is %d × %d)",
			ErrDimensions, kind, lim.minSide, lim.maxSide, w, h)
	}
	if lim.square && w != h {
		return fmt.Errorf("%w: a %s must be square (this one is %d × %d)", ErrDimensions, kind, w, h)
	}
	return nil
}

// MaxJPEGScans is the most start-of-scan segments a JPEG may have. A
// baseline JPEG has one per component group, a normal progressive one about
// ten; thousands only make the decoder repeat full passes over the image.
const MaxJPEGScans = 64

// checkJPEGScans walks the JPEG's markers (segment lengths, entropy-coded
// data with stuffed bytes and restart markers, fill bytes) and refuses more
// than MaxJPEGScans scans or a malformed structure. A file that ends early
// is left to the decoder, which refuses it.
func checkJPEGScans(b []byte) error {
	if len(b) < 2 || b[0] != 0xff || b[1] != 0xd8 {
		return ErrInvalidImage
	}
	scans := 0
	i := 2
	for i < len(b) {
		if b[i] != 0xff {
			return ErrInvalidImage
		}
		for i < len(b) && b[i] == 0xff { // marker prefix and fill bytes
			i++
		}
		if i >= len(b) {
			return nil
		}
		m := b[i]
		i++
		switch {
		case m == 0xd9: // EOI
			return nil
		case m == 0x00:
			return ErrInvalidImage
		case m == 0x01 || (m >= 0xd0 && m <= 0xd7): // TEM, RSTn: no length
			continue
		}
		if i+2 > len(b) {
			return nil
		}
		n := int(b[i])<<8 | int(b[i+1])
		if n < 2 || i+n > len(b) {
			return ErrInvalidImage
		}
		i += n
		if m != 0xda {
			continue
		}
		scans++
		if scans > MaxJPEGScans {
			return fmt.Errorf("%w: it has more than %d scans", ErrInvalidImage, MaxJPEGScans)
		}
		// Skip the entropy-coded data up to the next marker.
		for i < len(b) {
			if b[i] != 0xff {
				i++
				continue
			}
			if i+1 >= len(b) {
				return nil
			}
			next := b[i+1]
			if next == 0x00 || (next >= 0xd0 && next <= 0xd7) { // stuffed byte, restart marker
				i += 2
				continue
			}
			if next == 0xff { // fill byte before a marker
				i++
				continue
			}
			break
		}
	}
	return nil
}
