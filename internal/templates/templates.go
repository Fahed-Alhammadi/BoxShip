// Package templates is the app-template catalogue: a built-in list plus an
// optional list at an admin-set URL (v2/v3 app-template JSON), cached for
// the time Settings → Server says, and the one-time fetch of a stack
// template's compose file from its Git host (git.go).
//
// Templates are data from the internet: text is cleaned to plain text,
// logos are never loaded, container templates only prefill the create form
// and stack templates are saved for review, never deployed.
package templates

import (
	"context"
	_ "embed"
	"fmt"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/safefetch"
)

// Template types.
const (
	TypeContainer = "container"
	TypeStack     = "stack"
)

// Template is one normalised template (the JSON of GET /api/templates).
type Template struct {
	ID                string                `json:"id"`
	Type              string                `json:"type"` // TypeContainer or TypeStack
	Title             string                `json:"title"`
	Description       string                `json:"description"`
	Note              string                `json:"note"` // plain text
	Categories        []string              `json:"categories"`
	Platform          string                `json:"platform"`
	AdministratorOnly bool                  `json:"administratorOnly"`
	Env               []EnvField            `json:"env"`
	ContainerSpec     *docker.ContainerSpec `json:"containerSpec,omitempty"` // container templates
	Repository        *Repo                 `json:"repository,omitempty"`    // stack templates
}

// EnvField is a variable the user fills in.
type EnvField struct {
	Name        string      `json:"name"`
	Label       string      `json:"label"`
	Description string      `json:"description"`
	Default     string      `json:"default"`
	Preset      bool        `json:"preset"` // set by the template, not shown in the form
	Select      []EnvOption `json:"select,omitempty"`
}

// EnvOption is one choice of a select variable.
type EnvOption struct {
	Text    string `json:"text"`
	Value   string `json:"value"`
	Default bool   `json:"default,omitempty"`
}

func (f EnvField) hasOption(v string) bool {
	for _, o := range f.Select {
		if o.Value == v {
			return true
		}
	}
	return false
}

// Value is the value of f for a user's input: presets keep the template's
// value; a missing input takes the default; a select must match an option.
func (f EnvField) Value(input string, given bool) (string, error) {
	if f.Preset || !given {
		return f.Default, nil
	}
	if len(f.Select) > 0 && !f.hasOption(input) {
		return "", fmt.Errorf("%s must be one of the listed choices", f.Name)
	}
	return input, nil
}

// Repo is where a stack template's compose file is fetched from, once.
type Repo struct {
	URL       string `json:"url"`           // https://host/<namespace>/<repo>
	Ref       string `json:"ref,omitempty"` // branch, tag or commit; "" = default branch
	Stackfile string `json:"stackfile"`     // path of the compose file in the repository
}

// Source describes the admin list (GET /api/templates → source).
type Source struct {
	URL       string     `json:"url"` // "" = built-in list only
	FetchedAt *time.Time `json:"fetchedAt"`
	Error     string     `json:"error"`
}

// BuiltinSource is the source name of the built-in list (part of its IDs).
const BuiltinSource = "builtin"

//go:embed default.json
var defaultJSON []byte

// Builtin parses the built-in list. It is tested to have no skipped
// entries.
func Builtin() ([]Template, int, error) { return Parse(defaultJSON, BuiltinSource) }

// Config is what the catalogue reads from Settings → Server on each call.
type Config struct {
	URL          string
	TTL          time.Duration // 0 = fetch every time
	AllowPrivate bool
}

// Fetcher fetches a URL (safefetch.Get in production).
type Fetcher func(ctx context.Context, url string, o safefetch.Options) ([]byte, error)

func defaultFetch(ctx context.Context, url string, o safefetch.Options) ([]byte, error) {
	b, _, err := safefetch.Get(ctx, url, o)
	return b, err
}

// MinRefreshInterval is the shortest time between two automatic fetches of
// the admin list, whatever the cache time says (also with 0), so requests
// cannot drive outbound fetches. The admin's Refresh is not limited.
const MinRefreshInterval = time.Minute

// Catalogue merges the built-in list with the admin list and caches the
// latter. The zero value is not usable; set Config.
//
// The admin list is fetched outside the lock, at most one fetch at a time
// (single flight). While a refresh runs, callers get the last good list
// (stale while revalidate); only when there is no good list yet do they
// wait for the running fetch.
type Catalogue struct {
	Config func() Config
	Fetch  Fetcher          // nil = safefetch.Get
	Now    func() time.Time // nil = time.Now

	mu        sync.Mutex
	builtin   []Template
	loaded    bool
	url       string     // the URL the cache belongs to
	list      []Template // last good admin list
	skipped   int
	fetchedAt time.Time // last good fetch
	triedAt   time.Time // start of the last attempt
	lastErr   string
	inflight  chan struct{} // non-nil while a fetch for url runs; closed when it ends
}

func (c *Catalogue) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// syncLocked loads the built-in list once and drops the cache when the URL
// setting changed (a fetch still running for the old URL is ignored).
func (c *Catalogue) syncLocked(cfg Config) {
	if !c.loaded {
		c.builtin, _, _ = Builtin()
		c.loaded = true
	}
	if cfg.URL != c.url {
		c.url, c.list, c.skipped, c.fetchedAt, c.triedAt, c.lastErr, c.inflight = cfg.URL, nil, 0, time.Time{}, time.Time{}, "", nil
	}
}

// List returns the built-in templates followed by the admin list's, the
// number of skipped entries in the admin list, and its source. An expired
// cache starts one background refresh; a failed fetch keeps the last good
// list and reports the error.
func (c *Catalogue) List(ctx context.Context) ([]Template, int, Source) {
	cfg := c.Config()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.syncLocked(cfg)
	if cfg.URL == "" {
		return append([]Template(nil), c.builtin...), 0, Source{}
	}
	interval := max(cfg.TTL, MinRefreshInterval)
	if c.inflight == nil && (c.triedAt.IsZero() || c.now().Sub(c.triedAt) >= interval) {
		c.startLocked(cfg)
	}
	if c.fetchedAt.IsZero() && c.inflight != nil {
		// Nothing to show yet: wait for the running fetch (not cancelled
		// if this request goes away).
		ch := c.inflight
		c.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		c.mu.Lock()
		c.syncLocked(c.Config())
	}
	return c.resultLocked(cfg)
}

func (c *Catalogue) resultLocked(cfg Config) ([]Template, int, Source) {
	src := Source{URL: cfg.URL, Error: c.lastErr}
	if !c.fetchedAt.IsZero() {
		t := c.fetchedAt
		src.FetchedAt = &t
	}
	out := make([]Template, 0, len(c.builtin)+len(c.list))
	out = append(out, c.builtin...)
	out = append(out, c.list...)
	return out, c.skipped, src
}

// startLocked starts one fetch of cfg.URL in the background.
func (c *Catalogue) startLocked(cfg Config) {
	c.triedAt = c.now()
	ch := make(chan struct{})
	c.inflight = ch
	fetch := c.Fetch
	if fetch == nil {
		fetch = defaultFetch
	}
	go func() {
		defer close(ch)
		// Not tied to any request; safefetch bounds it in time.
		data, err := fetch(context.Background(), cfg.URL, safefetch.Options{
			AllowPrivate: cfg.AllowPrivate, MaxBytes: MaxListBytes, Timeout: safefetch.DefaultTimeout,
		})
		var ts []Template
		var skipped int
		if err == nil {
			ts, skipped, err = Parse(data, cfg.URL)
		} else {
			err = fmt.Errorf("could not fetch the template list: %w", err)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.inflight != ch {
			return // the URL changed meanwhile
		}
		c.inflight = nil
		if err != nil {
			c.lastErr = err.Error()
			return
		}
		c.list, c.skipped, c.fetchedAt, c.lastErr = ts, skipped, c.now(), ""
	}()
}

// Refresh fetches the admin list now (the admin's button: no minimum
// interval) and waits for the result, or joins a fetch already running.
func (c *Catalogue) Refresh(ctx context.Context) {
	cfg := c.Config()
	c.mu.Lock()
	c.syncLocked(cfg)
	if cfg.URL == "" {
		c.mu.Unlock()
		return
	}
	if c.inflight == nil {
		c.startLocked(cfg)
	}
	ch := c.inflight
	c.mu.Unlock()
	select {
	case <-ch:
	case <-ctx.Done():
	}
}

// waitIdle waits for a running fetch (tests).
func (c *Catalogue) waitIdle() {
	c.mu.Lock()
	ch := c.inflight
	c.mu.Unlock()
	if ch != nil {
		<-ch
	}
}

// Find returns the template with id from the current catalogue.
func (c *Catalogue) Find(ctx context.Context, id string) (Template, bool) {
	ts, _, _ := c.List(ctx)
	for _, t := range ts {
		if t.ID == id {
			return t, true
		}
	}
	return Template{}, false
}
