// Package stacks runs Docker Compose stacks on a host. It is the host side
// of Milestone 4: the Runner contract, the local runner (writes a stack's
// files under the stacks dir and runs the `docker compose` CLI), the agent's
// HTTP handler for it (/agent/v1/stacks/…) and the server's client for that
// handler. The server uses the local runner for the host it runs on and the
// remote client for agent hosts, so both behave the same.
//
// This file is the contract shared by both sides and by the server; the
// implementations live in local.go, remote.go and handler.go.
package stacks

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"time"
	"unicode/utf8"
)

// Defaults and limits of the contract.
const (
	// DefaultDir is the stacks folder (BOXSHIP_STACKS_DIR), mounted at the same
	// path on the host and in the container so relative bind mounts in a
	// compose file resolve to the same place for the engine.
	DefaultDir = "/opt/boxship/stacks"
	// ComposeFile and EnvFile are a stack's two files in <dir>/<name>/.
	ComposeFile = "compose.yaml"
	EnvFile     = ".env"
	// MaxLineText caps one output line (longer lines are cut).
	MaxLineText = 8 << 10
	// MaxAgentBody caps an agent request body (the server's settings do
	// not reach the agent).
	MaxAgentBody = 16 << 20
	// MaxTimeout is the longest operation an agent accepts.
	MaxTimeout = 2 * time.Hour
	// AgentPath is the agent's stacks API prefix (reached only through
	// agent streams the server opens).
	AgentPath = "/agent/v1/stacks"
	// FeatureStacks is listed in the agent's /agent/v1/info "features".
	FeatureStacks = "stacks"
)

// Compose labels on the containers of a project (set by `docker compose`).
const (
	LabelProject     = "com.docker.compose.project"
	LabelService     = "com.docker.compose.service"
	LabelWorkingDir  = "com.docker.compose.project.working_dir"
	LabelConfigFiles = "com.docker.compose.project.config_files" // comma-separated
	LabelEnvFile     = "com.docker.compose.project.environment_file"
)

// Errors of the contract.
var (
	// ErrNotSupported: the agent predates stacks (0.3.x answers 404).
	ErrNotSupported = errors.New("stacks are not supported by this agent: update it to 0.4 or later")
	// ErrBusy: one operation per stack at a time.
	ErrBusy = errors.New("another operation is running on this stack")
	// ErrUnavailable is wrapped by every error of an Unsupported runner.
	ErrUnavailable = errors.New("stacks are not available on this host")
)

// IsUnavailable reports whether err means the host cannot run stacks at all
// (Unsupported runner, old agent), as opposed to a failed operation.
func IsUnavailable(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotSupported)
}

// Auth is one registry login sent with a single operation. It never
// prints: fmt (every verb) and slog show "[redacted]". JSON carries it to
// the agent.
type Auth struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

const redacted = "[redacted]"

// String implements fmt.Stringer.
func (Auth) String() string { return redacted }

// GoString implements fmt.GoStringer (%#v).
func (Auth) GoString() string { return redacted }

// Format implements fmt.Formatter, so no verb (%v, %+v, %#v, %s, %q, %x…)
// prints the fields.
func (Auth) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// LogValue implements slog.LogValuer.
func (Auth) LogValue() slog.Value { return slog.StringValue(redacted) }

// Auths maps a registry address ("docker.io", "ghcr.io", host[:port]) to
// its login. Logs show only the addresses.
type Auths map[string]Auth

// LogValue lists the registry addresses only (a JSON log handler would
// otherwise marshal the logins).
func (a Auths) LogValue() slog.Value { return slog.AnyValue(slices.Sorted(maps.Keys(a))) }

// DeployRequest deploys a stack: its files are written from Compose and Env
// (the database is the source of truth), then `[pull,] up -d
// --remove-orphans` runs with Auths as the only registry logins.
type DeployRequest struct {
	Compose string        `json:"compose"`
	Env     string        `json:"env"`
	Auths   Auths         `json:"auths,omitempty"` // registry address ("docker.io", "ghcr.io", host[:port]) → login; this operation only
	Pull    bool          `json:"pull"`            // pull-and-redeploy
	Timeout time.Duration `json:"timeout"`         // from Settings; the agent caps it at MaxTimeout
	// NoPull runs `up --pull never`: image updates and rollbacks have already
	// put the exact images in place, and a service's pull_policy (e.g.
	// "always") must not fetch something else. Ignored when Pull is set.
	NoPull bool `json:"noPull,omitempty"`
}

// Format keeps the file contents and logins out of every fmt verb.
func (r DeployRequest) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "DeployRequest{compose:%d bytes env:%d bytes auths:%v pull:%t noPull:%t timeout:%s}",
		len(r.Compose), len(r.Env), r.registries(), r.Pull, r.NoPull, r.Timeout)
}

// LogValue keeps the file contents and logins out of logs.
func (r DeployRequest) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Int("composeBytes", len(r.Compose)), slog.Int("envBytes", len(r.Env)),
		slog.Any("registries", r.registries()), slog.Bool("pull", r.Pull), slog.Duration("timeout", r.Timeout),
	)
}

func (r DeployRequest) registries() []string { return slices.Sorted(maps.Keys(r.Auths)) }

// Action is a stack operation other than deploy.
type Action string

// Actions.
const (
	ActStop    Action = "stop"
	ActStart   Action = "start"
	ActRestart Action = "restart"
	ActDown    Action = "down" // stop and remove containers and networks (and volumes with Volumes)
)

// Valid reports whether a is one of the actions above.
func (a Action) Valid() bool {
	switch a {
	case ActStop, ActStart, ActRestart, ActDown:
		return true
	}
	return false
}

// ActRequest runs an action on a deployed stack.
type ActRequest struct {
	Action  Action        `json:"action"`
	Volumes bool          `json:"volumes"` // down -v
	Timeout time.Duration `json:"timeout"`
}

// Info says whether a host can run stacks, and if not, why and how to fix
// it.
type Info struct {
	Enabled        bool   `json:"enabled"`
	Reason         string `json:"reason,omitempty"` // why not, with the fix ("add - /opt/boxship/stacks:/opt/boxship/stacks to …")
	Dir            string `json:"dir"`
	ComposeVersion string `json:"composeVersion,omitempty"`
}

// Line types.
const (
	LineOutput = "output"
	LineDone   = "done"
	LineError  = "error"
)

// Line is one NDJSON line of an operation's output, passed to the browser
// unchanged.
//
// A Runner writes only "output" lines and reports the outcome through its
// return value; whoever ends the stream (the agent handler, the server's
// route) writes the final "done" or "error" line (see Finish). The remote
// client turns that final line back into its return value.
type Line struct {
	Type    string   `json:"type"`              // "output" | "done" | "error"
	Text    string   `json:"text,omitempty"`    // one output line, ≤ MaxLineText
	Message string   `json:"message,omitempty"` // error
	Kept    []string `json:"kept,omitempty"`    // done line of a removal: folders left in the stack dir
}

// Output returns an output line, cut to MaxLineText bytes on a rune boundary.
func Output(text string) Line { return Line{Type: LineOutput, Text: Truncate(text, MaxLineText)} }

// Truncate cuts s to at most n bytes without splitting a UTF-8 sequence.
func Truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// Finish returns the final line for an operation's result: "done" when err
// is nil, else "error" with err's text.
func Finish(err error) Line {
	if err == nil {
		return Line{Type: LineDone}
	}
	return Line{Type: LineError, Message: err.Error()}
}

// LineWriter receives an operation's output lines in order. A write error
// never stops the operation (only its context does): the runner stops
// writing and finishes, so a deploy outlives a browser that went away.
type LineWriter interface {
	WriteLine(Line) error
}

// LineWriterFunc adapts a function to LineWriter.
type LineWriterFunc func(Line) error

// WriteLine implements LineWriter.
func (f LineWriterFunc) WriteLine(l Line) error { return f(l) }

// Discard is a LineWriter that drops every line.
var Discard LineWriter = LineWriterFunc(func(Line) error { return nil })

// NDJSONWriter writes each line as one JSON object and newline to w, then
// calls flush (if not nil), so a browser or the server sees it at once.
func NDJSONWriter(w io.Writer, flush func()) LineWriter {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return LineWriterFunc(func(l Line) error {
		if err := enc.Encode(l); err != nil {
			return err
		}
		if flush != nil {
			flush()
		}
		return nil
	})
}

// maxNDJSONLine bounds one encoded line when reading (MaxLineText of text
// can grow up to 6× when JSON-escaped).
const maxNDJSONLine = 6*MaxLineText + 4<<10

// ErrNoFinalLine: an NDJSON stream ended without a "done" or "error" line.
var ErrNoFinalLine = errors.New("the output ended without a result")

// ReadLines decodes an NDJSON stream from r. Output lines go to out; the
// final line decides the result: "done" → (that line, nil), "error" →
// (that line, an error with its message). A stream that ends without one
// returns ErrNoFinalLine. Lines after the final one are ignored.
func ReadLines(r io.Reader, out LineWriter) (Line, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4<<10), maxNDJSONLine)
	for sc.Scan() {
		raw := sc.Bytes()
		if len(raw) == 0 {
			continue
		}
		var l Line
		if err := json.Unmarshal(raw, &l); err != nil {
			return Line{}, fmt.Errorf("invalid output line: %w", err)
		}
		switch l.Type {
		case LineDone:
			return l, nil
		case LineError:
			return l, errors.New(l.Message)
		case LineOutput:
			l.Text = Truncate(l.Text, MaxLineText)
			if err := out.WriteLine(l); err != nil {
				return Line{}, err
			}
		default:
			return Line{}, fmt.Errorf("invalid output line type %q", l.Type)
		}
	}
	if err := sc.Err(); err != nil {
		return Line{}, err
	}
	return Line{}, ErrNoFinalLine
}

// ContentHash is the SHA-256 of compose || 0 || env: the "deployed hash"
// stored after a successful deploy, compared with the saved files to show
// "changes not deployed".
func ContentHash(compose, env string) []byte {
	h := sha256.New()
	io.WriteString(h, compose)
	h.Write([]byte{0})
	io.WriteString(h, env)
	return h.Sum(nil)
}

// Runner runs stack operations on one host. name is always a valid stack
// name (validate.StackName); implementations check it again. Deploy and
// Act write "output" lines to out and return nil on success; see Line.
type Runner interface {
	// Info reports whether the host can run stacks. The error is for
	// transport failures (and ErrNotSupported from an old agent); a host
	// that cannot run stacks answers Info{Enabled: false, Reason: …}.
	Info(ctx context.Context) (Info, error)
	// Deploy writes the stack's files, optionally pulls, and runs `up
	// --detach --remove-orphans`.
	Deploy(ctx context.Context, name string, r DeployRequest, out LineWriter) error
	// Act runs stop, start, restart or down on the stack.
	Act(ctx context.Context, name string, r ActRequest, out LineWriter) error
	// RemoveFiles removes compose.yaml and .env, and the stack's folder if
	// it is then empty; kept lists what remains in it (data folders).
	RemoveFiles(ctx context.Context, name string) (kept []string, err error)
}

// UnsupportedError is the error of every operation of an Unsupported
// runner; errors.Is(err, ErrUnavailable) holds.
type UnsupportedError struct{ Reason string }

func (e *UnsupportedError) Error() string { return e.Reason }

// Unwrap makes errors.Is(err, ErrUnavailable) true.
func (e *UnsupportedError) Unwrap() error { return ErrUnavailable }

// Unsupported returns a Runner for a host that cannot run stacks (no
// socket, no mount, agent offline). Info answers Enabled false with reason;
// every operation fails with *UnsupportedError{reason}.
func Unsupported(reason string) Runner {
	if reason == "" {
		reason = ErrUnavailable.Error()
	}
	return unsupported{reason}
}

type unsupported struct{ reason string }

func (u unsupported) Info(context.Context) (Info, error) {
	return Info{Enabled: false, Reason: u.reason}, nil
}

func (u unsupported) Deploy(context.Context, string, DeployRequest, LineWriter) error {
	return &UnsupportedError{u.reason}
}

func (u unsupported) Act(context.Context, string, ActRequest, LineWriter) error {
	return &UnsupportedError{u.reason}
}

func (u unsupported) RemoveFiles(context.Context, string) ([]string, error) {
	return nil, &UnsupportedError{u.reason}
}
