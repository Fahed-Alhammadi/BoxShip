package hostprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// remoteTimeout bounds one call to an agent's host API.
const remoteTimeout = 5 * time.Second

// agentBase is the URL base of the agent's host API; the host part is
// ignored by the tunnel's client (every request goes over an agent stream).
const agentBase = "http://agent" + AgentPath

// NewRemote returns the server's client for an agent's host API: c is the
// agent session's HTTP client (hosts.Hub.AgentHTTP), whose requests travel
// over the tunnel's agent streams. Answers are capped at MaxAnswerBytes,
// strictly decoded (unknown fields refused) and checked; an agent without
// the API (0.4 answers 404) gives ErrNotSupported.
//
// Redirects are not followed: an agent answers the two paths itself, and a
// redirect would only point the server somewhere else.
func NewRemote(c *http.Client) Probe {
	cc := *c
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return remote{c: &cc}
}

type remote struct{ c *http.Client }

// Counters implements Probe.
func (r remote) Counters(ctx context.Context) (Counters, error) {
	var c Counters
	if err := r.get(ctx, "/counters", &c); err != nil {
		return Counters{}, err
	}
	if err := c.Check(); err != nil {
		return Counters{}, fmt.Errorf("agent host counters: %w", err)
	}
	return c, nil
}

// Facts implements Probe.
func (r remote) Facts(ctx context.Context) (Facts, error) {
	var f Facts
	if err := r.get(ctx, "/facts", &f); err != nil {
		return Facts{}, err
	}
	if err := f.Check(); err != nil {
		return Facts{}, fmt.Errorf("agent host facts: %w", err)
	}
	return f, nil
}

// errTooLargeAnswer: the agent sent more than MaxAnswerBytes.
var errTooLargeAnswer = errors.New("agent answer too large")

func (r remote) get(ctx context.Context, path string, v any) error {
	ctx, cancel := context.WithTimeout(ctx, remoteTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, agentBase+path, nil)
	if err != nil {
		return err
	}
	resp, err := r.c.Do(req)
	if err != nil {
		return fmt.Errorf("agent host API: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxAnswerBytes+1))
	if err != nil {
		return fmt.Errorf("agent host API: %w", err)
	}
	if len(body) > MaxAnswerBytes {
		return errTooLargeAnswer
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrNotSupported
	case http.StatusServiceUnavailable:
		var e errorAnswer
		if err := strictDecode(body, &e); err == nil && e.Error != "" {
			return &UnavailableError{Reason: cleanReason(e.Error)}
		}
		return &UnavailableError{Reason: "the agent could not read its host"}
	default:
		return fmt.Errorf("agent host API: status %d", resp.StatusCode)
	}
	if err := strictDecode(body, v); err != nil {
		return fmt.Errorf("agent host API: %w", err)
	}
	return nil
}

// strictDecode decodes exactly one JSON value without unknown fields.
func strictDecode(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data after the answer")
	}
	return nil
}
