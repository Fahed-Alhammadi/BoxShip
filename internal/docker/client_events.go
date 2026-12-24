package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"
)

// Events calls the engine's /events endpoint itself instead of through the
// SDK: the SDK decodes the stream with an unbounded json.Decoder, and the
// engine may sit behind an untrusted agent. The request goes through the
// SDK client's own dialer (the capped tunnel dialer for remote hosts), and
// each event is decoded with the bounded decoder (ErrMessageTooLarge).
func (s *sdkClient) Events(ctx context.Context, f EventFilter) (<-chan Event, <-chan error) {
	out := make(chan Event)
	errc := make(chan error, 1)
	go func() {
		body, err := s.openEvents(ctx, f)
		if err != nil {
			errc <- err
			return
		}
		defer body.Close()
		if f.Opened != nil {
			f.Opened()
		}
		dec := newBoundedDecoder(body)
		for {
			var m events.Message
			if err := dec.Decode(&m); err != nil {
				if ctx.Err() != nil {
					err = ctx.Err()
				} else if errors.Is(err, io.ErrUnexpectedEOF) {
					err = io.EOF
				}
				errc <- err
				return
			}
			select {
			case out <- eventOf(m):
			case <-ctx.Done():
				errc <- ctx.Err()
				return
			}
		}
	}()
	return out, errc
}

// openEvents starts the event stream and returns its body.
func (s *sdkClient) openEvents(ctx context.Context, f EventFilter) (io.ReadCloser, error) {
	// Negotiate the API version as the SDK does before a request
	// (ClientVersion is the SDK's newest version until then). One small
	// request per subscription; a failure shows up on the request itself.
	_, _ = s.c.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})

	q := url.Values{}
	filters := map[string]map[string]bool{}
	for term, vals := range map[string][]string{"type": f.Types, "event": f.Actions, "container": f.Containers} {
		for _, v := range vals {
			if filters[term] == nil {
				filters[term] = map[string]bool{}
			}
			filters[term][v] = true
		}
	}
	if len(filters) > 0 {
		b, err := json.Marshal(filters)
		if err != nil {
			return nil, err
		}
		q.Set("filters", string(b))
	}
	if !f.Since.IsZero() {
		q.Set("since", strconv.FormatInt(f.Since.Unix(), 10))
	}

	base := ""
	if u, err := client.ParseHostURL(s.c.DaemonHost()); err == nil && u.Scheme == "tcp" {
		base = u.Path
	}
	p := "/events"
	if v := s.c.ClientVersion(); v != "" {
		p = "/v" + strings.TrimPrefix(v, "v") + p
	}
	u := url.URL{Scheme: "http", Host: "docker", Path: path.Join("/", base, p), RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/x-ndjson, application/json;q=0.9")

	dial := s.c.Dialer()
	hc := &http.Client{Transport: &http.Transport{
		DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		DisableKeepAlives: true,
	}}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("engine events: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, engineStatusError(resp)
	}
	return resp.Body, nil
}

// engineStatusError turns an engine error response into one of the error
// kinds with the engine's message (at most 64 KiB of the body is read).
func engineStatusError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var m struct {
		Message string `json:"message"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &m) == nil && m.Message != "" {
		msg = m.Message
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	msg = "Error response from daemon: " + msg
	switch resp.StatusCode {
	case http.StatusNotFound:
		return &kindError{kind: ErrNotFound, msg: msg}
	case http.StatusConflict:
		return &kindError{kind: ErrConflict, msg: msg}
	case http.StatusBadRequest:
		return &kindError{kind: ErrInvalid, msg: msg}
	}
	return fmt.Errorf("engine events: %s (HTTP %d)", msg, resp.StatusCode)
}

func eventOf(m events.Message) Event {
	t := time.Unix(m.Time, 0)
	if m.TimeNano != 0 {
		t = time.Unix(0, m.TimeNano)
	}
	return Event{
		Time: t.UTC(), Type: string(m.Type), Action: string(m.Action),
		ActorID: m.Actor.ID, ActorName: m.Actor.Attributes["name"], Attributes: m.Actor.Attributes,
	}
}
