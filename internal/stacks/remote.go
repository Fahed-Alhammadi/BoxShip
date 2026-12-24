package stacks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// agentBase is the URL base of the agent API; the host part is ignored by
// the tunnel's client (every request goes over an agent stream).
const agentBase = "http://agent" + AgentPath

// Time limits of the calls that do no compose work.
const (
	remoteInfoTimeout   = 20 * time.Second
	remoteRemoveTimeout = 60 * time.Second
)

// NewRemote returns the server's client for an agent's stacks API: c is the
// agent session's HTTP client (hosts.Hub.AgentHTTP), whose requests travel
// over the tunnel's agent streams. An agent without the API (0.3.x answers
// 404) gives ErrNotSupported.
//
// An agent is not trusted further than its host: an operation's stream is
// cut after the operation's own timeout (capped at MaxTimeout) plus
// remoteGrace, and after remoteMaxOutput bytes of output text.
func NewRemote(c *http.Client) Runner {
	return remote{c: c, grace: remoteGrace, maxOutput: remoteMaxOutput}
}

// Limits on what an agent can send back for one operation.
const (
	remoteGrace                = 30 * time.Second
	remoteDefaultTimeout       = 15 * time.Minute // when the request has none, like the local runner
	remoteMaxOutput      int64 = 50 << 20
)

type remote struct {
	c         *http.Client
	grace     time.Duration
	maxOutput int64
}

// errOutputLimit ends a stream that sent more than maxOutput bytes.
var errOutputLimit = errors.New("output limit reached: the agent sent too much output; the operation was stopped")

// limitWriter counts output text and fails once more than max bytes came.
type limitWriter struct {
	w   LineWriter
	n   int64
	max int64
}

func (l *limitWriter) WriteLine(ln Line) error {
	l.n += int64(len(ln.Text))
	if l.n > l.max {
		return errOutputLimit
	}
	return l.w.WriteLine(ln)
}

// opTimeout is the overall limit of an operation's stream.
func (r remote) opTimeout(t time.Duration) time.Duration {
	if t <= 0 {
		t = remoteDefaultTimeout
	}
	return min(t, MaxTimeout) + r.grace
}

// errLost is the error when the stream from the agent breaks mid-operation.
func errLost(op string) error {
	return fmt.Errorf("connection to the agent was lost; the %s may still be running on the host", op)
}

func (r remote) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, agentBase+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.c.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("agent stacks API: %w", err)
	}
	return resp, nil
}

// answerError turns a non-200 answer into the runner error it stands for.
func answerError(resp *http.Response) error {
	var ae apiError
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	isJSON := strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") && json.Unmarshal(b, &ae) == nil
	switch {
	case resp.StatusCode == http.StatusNotFound && (!isJSON || ae.Code == ""):
		return ErrNotSupported // an agent without the stacks API
	case ae.Code == codeBusy:
		return ErrBusy
	case ae.Code == codeUnavailable:
		return &UnsupportedError{Reason: ae.Error}
	case isJSON && ae.Error != "":
		return errors.New(ae.Error)
	}
	return fmt.Errorf("the agent answered %s", resp.Status)
}

// lineError gives back the error of a final "error" line, keeping ErrBusy
// recognisable.
func lineError(msg string) error {
	if msg == ErrBusy.Error() {
		return ErrBusy
	}
	return errors.New(msg)
}

// Info implements Runner.
func (r remote) Info(ctx context.Context) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, remoteInfoTimeout)
	defer cancel()
	resp, err := r.do(ctx, http.MethodGet, "", nil)
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Info{}, answerError(resp)
	}
	var in Info
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&in); err != nil {
		return Info{}, fmt.Errorf("agent stacks API: invalid answer: %w", err)
	}
	return in, nil
}

// ErrOldHome refuses a stack that an older agent would deploy on an empty
// temporary folder.
var ErrOldHome = errors.New("the agent on this host is too old for ~ and ${HOME} in a stack: it would put them in a temporary folder. " +
	"Update the agent, or write the full path on the host instead, for example /home/you")

// Deploy implements Runner.
func (r remote) Deploy(ctx context.Context, name string, req DeployRequest, out LineWriter) error {
	if compose.UsesHome(req.Compose, req.Env) {
		in, err := r.Info(ctx)
		if err != nil {
			return err
		}
		if !in.StackHome {
			return ErrOldHome
		}
	}
	return r.stream(ctx, name, "deploy", req, "deploy", req.Timeout, out)
}

// Act implements Runner.
func (r remote) Act(ctx context.Context, name string, req ActRequest, out LineWriter) error {
	if !req.Action.Valid() {
		return fmt.Errorf("unknown stack action %q", req.Action)
	}
	return r.stream(ctx, name, "act", req, string(req.Action), req.Timeout, out)
}

func (r remote) stream(parent context.Context, name, path string, body any, op string, timeout time.Duration, out LineWriter) error {
	if !validate.StackName(name) {
		return errBadName
	}
	ctx, cancel := context.WithTimeout(parent, r.opTimeout(timeout))
	defer cancel()
	resp, err := r.do(ctx, http.MethodPost, "/"+url.PathEscape(name)+"/"+path, body)
	if err != nil {
		if parent.Err() == nil && ctx.Err() != nil {
			return fmt.Errorf("the agent did not finish the %s in time", op)
		}
		return err
	}
	// Closing the body early (limit, timeout) ends the request on the
	// agent, which stops compose.
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return answerError(resp)
	}
	// A broken stream says less than errLost, so ReadLines's own error is
	// only used for the output limit.
	final, rerr := ReadLines(resp.Body, &limitWriter{w: &safeWriter{w: out}, max: r.maxOutput})
	switch {
	case final.Type == LineDone:
		return nil
	case final.Type == LineError:
		return lineError(final.Message)
	case errors.Is(rerr, errOutputLimit):
		return errOutputLimit
	case parent.Err() != nil:
		return fmt.Errorf("the %s was stopped: %w", op, parent.Err())
	case ctx.Err() != nil:
		return fmt.Errorf("the agent did not finish the %s in time; it was stopped", op)
	}
	return errLost(op)
}

// RemoveFiles implements Runner.
func (r remote) RemoveFiles(ctx context.Context, name string) ([]string, error) {
	if !validate.StackName(name) {
		return nil, errBadName
	}
	ctx, cancel := context.WithTimeout(ctx, remoteRemoveTimeout)
	defer cancel()
	resp, err := r.do(ctx, http.MethodDelete, "/"+url.PathEscape(name)+"/files", nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, answerError(resp)
	}
	var k keptJSON
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&k); err != nil {
		return nil, fmt.Errorf("agent stacks API: invalid answer: %w", err)
	}
	if len(k.Kept) == 0 {
		return nil, nil
	}
	return k.Kept, nil
}
