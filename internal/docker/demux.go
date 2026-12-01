package docker

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// Stream types of the engine's multiplexed (stdcopy) framing.
const (
	frameStdin     = 0
	frameStdout    = 1
	frameStderr    = 2
	frameSystemErr = 3
)

// maxSystemErr bounds the engine error message kept from a system-error
// frame; the rest of the frame is discarded.
const maxSystemErr = 64 << 10

// demuxChunk is the copy buffer for frame payloads.
const demuxChunk = 32 << 10

// demuxCopy is stdcopy.StdCopy without its memory hazard. StdCopy
// allocates a buffer as big as the size a frame header claims (up to
// 4 GiB), and the header comes from the engine, which may sit behind an
// untrusted agent. demuxCopy copies each payload in fixed-size chunks, so
// it never holds more than one chunk whatever the frame claims.
//
// The behaviour otherwise matches StdCopy: stdin and stdout frames go to
// stdout, stderr frames to stderr, a system-error frame ends the copy
// with the engine's message, an unknown stream type is an error, and the
// source ending (also mid-frame) ends the copy without error.
func demuxCopy(stdout, stderr io.Writer, src io.Reader) (int64, error) {
	var (
		hdr     [8]byte
		buf     = make([]byte, demuxChunk)
		written int64
	)
	for {
		if _, err := io.ReadFull(src, hdr[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return written, nil
			}
			return written, err
		}
		size := int64(binary.BigEndian.Uint32(hdr[4:]))
		var out io.Writer
		switch hdr[0] {
		case frameStdin, frameStdout:
			out = stdout
		case frameStderr:
			out = stderr
		case frameSystemErr:
			msg := make([]byte, min(size, maxSystemErr))
			n, err := io.ReadFull(src, msg)
			if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
				return written, err
			}
			return written, fmt.Errorf("error from daemon in stream: %s", msg[:n])
		default:
			return written, fmt.Errorf("unrecognized stream: %d", hdr[0])
		}
		for size > 0 {
			n, err := io.ReadFull(src, buf[:min(size, int64(len(buf)))])
			if n > 0 {
				nw, werr := out.Write(buf[:n])
				written += int64(nw)
				if werr != nil {
					return written, werr
				}
				if nw != n {
					return written, io.ErrShortWrite
				}
				size -= int64(n)
			}
			if err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					return written, nil
				}
				return written, err
			}
		}
	}
}
