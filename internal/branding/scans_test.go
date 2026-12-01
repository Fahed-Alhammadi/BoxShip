package branding

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"testing"
	"time"
)

// b4Seg is one JPEG marker segment.
func b4Seg(m byte, p []byte) []byte {
	n := len(p) + 2
	return append([]byte{0xff, m, byte(n >> 8), byte(n)}, p...)
}

// b4ProgJPEG is a side×side grayscale progressive JPEG: one DC scan, then
// AC scans (each one EOB run over the whole image) until maxScans or about
// budget bytes. It returns the file and its total scan count.
func b4ProgJPEG(side, budget, maxScans int) ([]byte, int) {
	b := []byte{0xff, 0xd8}
	q := make([]byte, 65)
	for i := 1; i < 65; i++ {
		q[i] = 1
	}
	b = append(b, b4Seg(0xdb, q)...)
	b = append(b, b4Seg(0xc2, []byte{8, byte(side >> 8), byte(side), byte(side >> 8), byte(side), 1, 1, 0x11, 0})...)
	dc := append([]byte{0x00, 1}, make([]byte, 15)...)
	b = append(b, b4Seg(0xc4, append(dc, 0))...)
	ac := append([]byte{0x10, 1}, make([]byte, 15)...)
	b = append(b, b4Seg(0xc4, append(ac, 0xe0))...)
	blocks := (side / 8) * (side / 8)
	b = append(b, b4Seg(0xda, []byte{1, 1, 0x00, 0, 0, 0})...)
	b = append(b, make([]byte, (blocks+7)/8)...)
	scans := 1
	for len(b)+14 < budget && scans < maxScans {
		b = append(b, b4Seg(0xda, []byte{1, 1, 0x00, 1, 63, 0x10})...)
		b = append(b, 0x00, 0x00)
		scans++
	}
	return append(b, 0xff, 0xd9), scans
}

func b4First(b []byte, _ int) []byte { return b }

func TestJPEGScanLimit(t *testing.T) {
	bomb, scans := b4ProgJPEG(1024, 20<<10, 1<<30)
	if scans <= MaxJPEGScans || len(bomb) > 21<<10 {
		t.Fatalf("crafted file: %d scans, %d bytes", scans, len(bomb))
	}
	start := time.Now()
	_, _, _, err := Normalize(KindLogo, bomb)
	if !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("refusing took %v", d)
	}

	normal, scans := b4ProgJPEG(64, 1<<20, 10)
	if scans != 10 {
		t.Fatalf("normal file has %d scans", scans)
	}
	if _, err := jpeg.Decode(bytes.NewReader(normal)); err != nil {
		t.Fatalf("test image broken: %v", err)
	}
	out, w, h, err := Normalize(KindLogo, normal)
	if err != nil || w != 64 || h != 64 || Sniff(out) != TypePNG {
		t.Fatalf("progressive JPEG with 10 scans: %v %d×%d", err, w, h)
	}
	// Exactly the limit is fine; one more is not.
	if err := checkJPEGScans(b4First(b4ProgJPEG(64, 1<<20, MaxJPEGScans))); err != nil {
		t.Errorf("%d scans: %v", MaxJPEGScans, err)
	}
	if err := checkJPEGScans(b4First(b4ProgJPEG(64, 1<<20, MaxJPEGScans+1))); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("%d scans: %v", MaxJPEGScans+1, err)
	}
}

func TestCheckJPEGScansStructure(t *testing.T) {
	sos := b4Seg(0xda, []byte{1, 1, 0, 0, 63, 0})
	withData := append(append([]byte{0xff, 0xd8}, sos...), 0x12, 0xff, 0x00, 0x34, 0xff, 0xd0, 0x56, 0xff, 0xff, 0xd9)
	cases := []struct {
		name string
		in   []byte
		ok   bool
	}{
		{"baseline from the encoder", b4JPEG(t, 32, 32), true},
		{"stuffed bytes, restart markers, fill byte in the data", withData, true},
		{"fill bytes before a marker", []byte{0xff, 0xd8, 0xff, 0xff, 0xff, 0xd9}, true},
		{"truncated: left to the decoder", append([]byte{0xff, 0xd8}, sos[:3]...), true},
		{"length past the end", []byte{0xff, 0xd8, 0xff, 0xe0, 0x40, 0x00, 1, 2}, false},
		{"length below 2", []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x01, 0xff, 0xd9}, false},
		{"garbage between segments", []byte{0xff, 0xd8, 0x12, 0xff, 0xd9}, false},
		{"marker 0x00", []byte{0xff, 0xd8, 0xff, 0x00}, false},
		{"no SOI", []byte{0xff}, false},
	}
	for _, c := range cases {
		if err := checkJPEGScans(c.in); (err == nil) != c.ok {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

// TestNormalizeLeavesWhenCancelled: a request queued behind a running
// decode gives up when its context ends.
func TestNormalizeLeavesWhenCancelled(t *testing.T) {
	img := b4PNG(t, 32, 32)
	decodeSlot <- struct{}{} // a decode is running
	defer func() { <-decodeSlot }()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, _, err := normalize(ctx, KindLogo, img)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("returned while the slot was busy: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after cancel")
	}
}

// TestLoadRecomputesHashAndSize: the stored sha256, width and height
// columns are not trusted.
func TestLoadRecomputesHashAndSize(t *testing.T) {
	ctx := context.Background()
	st, _ := b4Store(t)
	s, _ := New(ctx, st)
	a, err := s.PutAsset(ctx, KindLogo, bytes.NewReader(b4PNG(t, 40, 20)), 0)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := st.GetBrandAssets(ctx)
	rows[0].SHA256, rows[0].Width, rows[0].Height = `x" onerror="`, 9999, 1
	if err := st.PutBrandAsset(ctx, rows[0]); err != nil {
		t.Fatal(err)
	}
	s2, _ := New(ctx, st)
	got, ok := s2.Asset(KindLogo)
	if !ok || got.SHA256 != a.SHA256 || got.Width != 40 || got.Height != 20 {
		t.Fatalf("loaded %q %d×%d", got.SHA256, got.Width, got.Height)
	}
}
