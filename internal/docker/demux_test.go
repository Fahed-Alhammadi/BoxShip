package docker

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/moby/moby/api/pkg/stdcopy"
)

func TestDemuxNonTTYLogs(t *testing.T) {
	var framed bytes.Buffer
	for _, f := range []struct {
		t stdcopy.StdType
		s string
	}{{stdcopy.Stdout, "one\n"}, {stdcopy.Stderr, "two\n"}, {stdcopy.Stdout, "three\n"}} {
		hdr := make([]byte, 8)
		hdr[0] = byte(f.t)
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(f.s)))
		framed.Write(hdr)
		framed.WriteString(f.s)
	}
	rc := demux(io.NopCloser(&framed))
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "one\ntwo\nthree\n" {
		t.Fatalf("got %q", got)
	}
	rc.Close()
}

func TestLogStreamTTYPassesThrough(t *testing.T) {
	// Starts with bytes that look like a stdcopy header (stdout, length 4):
	// a TTY stream must not be demuxed, so they arrive untouched.
	raw := []byte{1, 0, 0, 0, 0, 0, 0, 4, 'a', 'b', 'c', 'd', '\n', 'e', 'n', 'd', '\n'}
	rc := logStream(io.NopCloser(bytes.NewReader(raw)), true)
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("got %q, want %q", got, raw)
	}
	rc.Close()
}

func TestLogStreamNonTTYDemuxes(t *testing.T) {
	hdr := []byte{byte(stdcopy.Stderr), 0, 0, 0, 0, 0, 0, 4}
	rc := logStream(io.NopCloser(bytes.NewReader(append(hdr, "err\n"...))), false)
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "err\n" {
		t.Fatalf("got %q", got)
	}
	rc.Close()
}
