package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"strings"
)

// Progress is one message of the engine's JSON progress stream (pull,
// build, load), flattened.
type Progress struct {
	ID      string
	Status  string
	Stream  string
	Error   string // errorDetail.message (or the legacy "error" field)
	Current int64
	Total   int64
	Aux     json.RawMessage
}

// engineMessage is the wire form (jsonstream.Message plus the legacy
// top-level "error" string some engines still send).
type engineMessage struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Stream   string `json:"stream"`
	Progress *struct {
		Current int64 `json:"current"`
		Total   int64 `json:"total"`
	} `json:"progressDetail"`
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
	ErrorText string          `json:"error"`
	Aux       json.RawMessage `json:"aux"`
}

// DecodeProgress reads the engine's JSON progress messages from r. It stops
// at EOF; a malformed message yields one error and ends the sequence.
func DecodeProgress(r io.Reader) iter.Seq2[Progress, error] {
	return func(yield func(Progress, error) bool) {
		dec := newBoundedDecoder(r)
		for {
			var m engineMessage
			err := dec.Decode(&m)
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				yield(Progress{}, fmt.Errorf("read engine progress: %w", err))
				return
			}
			p := Progress{ID: m.ID, Status: m.Status, Stream: m.Stream, Error: m.ErrorText}
			if m.ErrorDetail != nil && m.ErrorDetail.Message != "" {
				p.Error = m.ErrorDetail.Message
			}
			if m.Progress != nil {
				p.Current, p.Total = m.Progress.Current, m.Progress.Total
			}
			if len(m.Aux) > 0 && string(m.Aux) != "null" {
				p.Aux = m.Aux
			}
			if !yield(p, nil) {
				return
			}
		}
	}
}

// ErrMessageTooLarge ends an engine JSON stream (progress, stats, events)
// whose next message is bigger than maxStreamMessage. The engine may sit
// behind an untrusted agent, and a json.Decoder would otherwise buffer one
// endless message until the server runs out of memory.
var ErrMessageTooLarge = errors.New("engine stream message too large")

// maxStreamMessage bounds one message of an engine JSON stream. The
// largest real ones (a stats sample of a big host, a build's aux message)
// are a few KiB.
const maxStreamMessage = 4 << 20

// boundedDecoder is a json.Decoder that fails with ErrMessageTooLarge once
// it has read more than maxStreamMessage bytes from the source for one
// Decode. Its memory therefore stays below about twice that bound.
type boundedDecoder struct {
	src *budgetReader
	dec *json.Decoder
}

func newBoundedDecoder(r io.Reader) *boundedDecoder {
	src := &budgetReader{r: r}
	return &boundedDecoder{src: src, dec: json.NewDecoder(src)}
}

func (d *boundedDecoder) Decode(v any) error {
	d.src.left = maxStreamMessage
	return d.dec.Decode(v)
}

// budgetReader reads at most left bytes, then fails with ErrMessageTooLarge.
type budgetReader struct {
	r    io.Reader
	left int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, ErrMessageTooLarge
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.r.Read(p)
	b.left -= int64(n)
	return n, err
}

// AuxImageID returns the image ID in a build's aux message
// ({"aux":{"ID":"sha256:…"}}), or "".
func (p Progress) AuxImageID() string {
	if len(p.Aux) == 0 {
		return ""
	}
	var a struct {
		ID string `json:"ID"`
	}
	if json.Unmarshal(p.Aux, &a) != nil {
		return ""
	}
	return a.ID
}

// LoadedImage returns what a `docker load` stream line names: the tag in
// "Loaded image: name:tag", or the ID in "Loaded image ID: sha256:…".
func LoadedImage(stream string) (tag, id string) {
	s := strings.TrimSpace(stream)
	if v, ok := strings.CutPrefix(s, "Loaded image ID: "); ok {
		return "", strings.TrimSpace(v)
	}
	if v, ok := strings.CutPrefix(s, "Loaded image: "); ok {
		return strings.TrimSpace(v), ""
	}
	return "", ""
}
