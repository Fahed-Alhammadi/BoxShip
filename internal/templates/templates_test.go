package templates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"

	"github.com/fahed-alhammadi/boxship/internal/compose"
	"github.com/fahed-alhammadi/boxship/internal/safefetch"
)

func TestBuiltinList(t *testing.T) {
	ts, skipped, err := Builtin()
	if err != nil || skipped != 0 {
		t.Fatalf("built-in list: %v, %d skipped", err, skipped)
	}
	var containers, stacks int
	for _, x := range ts {
		switch x.Type {
		case TypeContainer:
			containers++
			if errs := x.ContainerSpec.Validate(); len(errs) > 0 {
				t.Errorf("%s: %v", x.Title, errs)
			}
		case TypeStack:
			stacks++
			if x.Repository.URL != "https://github.com/Fahed-Alhammadi/BoxShip" {
				t.Errorf("%s: repository %s", x.Title, x.Repository.URL)
			}
		}
		if x.Description == "" || len(x.Categories) == 0 {
			t.Errorf("%s: no description or category", x.Title)
		}
	}
	if containers < 8 || stacks < 2 {
		t.Fatalf("%d containers, %d stacks", containers, stacks)
	}
}

// Every built-in stack template points at a compose file in this
// repository that compose-go loads with the template's default values, and
// that BoxShip itself accepts: a change of these files is live for every
// install as soon as it is on main.
func TestBuiltinStackFilesExistAndLoad(t *testing.T) {
	ts, _, _ := Builtin()
	for _, x := range ts {
		if x.Type != TypeStack {
			continue
		}
		path := filepath.Join("..", "..", filepath.FromSlash(x.Repository.Stackfile))
		data, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %v", x.Title, err)
			continue
		}
		env := map[string]string{}
		for _, f := range x.Env {
			env[f.Name] = f.Default
			if env[f.Name] == "" {
				env[f.Name] = "secret-value"
			}
		}
		_, err = loader.LoadWithContext(context.Background(), types.ConfigDetails{
			WorkingDir:  t.TempDir(),
			ConfigFiles: []types.ConfigFile{{Filename: "compose.yaml", Content: data}},
			Environment: env,
		}, func(o *loader.Options) { o.SetProjectName("tpl", true); o.SkipResolveEnvironment = true })
		if err != nil {
			t.Errorf("%s: %v", x.Title, err)
		}
		var dotenv strings.Builder
		for name, value := range env {
			dotenv.WriteString(name + "=" + value + "\n")
		}
		if res := compose.Validate(context.Background(), "tpl", "/stacks/tpl", string(data), dotenv.String()); len(res.Errors) > 0 {
			t.Errorf("%s: BoxShip refuses its own template: %v", x.Title, res.Errors)
		}
		for _, f := range x.Env {
			if !strings.Contains(string(data), "${"+f.Name) {
				t.Errorf("%s: variable %s is not used in %s", x.Title, f.Name, x.Repository.Stackfile)
			}
		}
	}
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

const listA = `{"version":"3","templates":[{"id":1,"type":1,"title":"Mine","image":"busybox"},{"type":2,"title":"Swarm"}]}`
const listB = `{"version":"3","templates":[{"id":1,"type":1,"title":"Mine v2","image":"busybox"}]}`

// b4FakeList is a scripted admin list: body or error, call count, and an
// optional gate that holds fetches until released.
type b4FakeList struct {
	mu      sync.Mutex
	body    string
	err     error
	calls   int
	opts    safefetch.Options
	gate    chan struct{}
	started chan struct{}
}

func (f *b4FakeList) fetch(_ context.Context, _ string, o safefetch.Options) ([]byte, error) {
	f.mu.Lock()
	f.calls++
	f.opts = o
	gate, started := f.gate, f.started
	f.mu.Unlock()
	if started != nil {
		started <- struct{}{}
	}
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return []byte(f.body), f.err
}

func (f *b4FakeList) set(body string, err error) {
	f.mu.Lock()
	f.body, f.err = body, err
	f.mu.Unlock()
}

func (f *b4FakeList) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func TestCatalogueMergeAndCache(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	var mu sync.Mutex
	cfg := Config{URL: "https://lists.example.com/t.json", TTL: time.Hour}
	setCfg := func(f func(*Config)) { mu.Lock(); f(&cfg); mu.Unlock() }
	fake := &b4FakeList{body: listA}
	c := &Catalogue{
		Config: func() Config { mu.Lock(); defer mu.Unlock(); return cfg },
		Now:    clock.Now,
		Fetch:  fake.fetch,
	}
	builtin, _, _ := Builtin()
	last := func(ts []Template) string { return ts[len(ts)-1].Title }

	// The first call waits for the first fetch.
	ts, skipped, src := c.List(context.Background())
	if len(ts) != len(builtin)+1 || last(ts) != "Mine" || ts[0].ID != builtin[0].ID || skipped != 1 {
		t.Fatalf("merge: %d templates, %d skipped", len(ts), skipped)
	}
	if src.URL != cfg.URL || src.FetchedAt == nil || src.Error != "" || fake.n() != 1 {
		t.Fatalf("source %+v, %d calls", src, fake.n())
	}
	if fake.opts.MaxBytes != MaxListBytes || fake.opts.AllowPrivate {
		t.Fatalf("options %+v", fake.opts)
	}

	// Cached within the TTL.
	clock.Add(59 * time.Minute)
	c.List(context.Background())
	if fake.n() != 1 {
		t.Fatalf("%d calls within the TTL", fake.n())
	}
	// Expired: the caller gets the stale list at once, the refresh runs in
	// the background, the next caller gets the new list.
	fake.set(listB, nil)
	clock.Add(time.Minute)
	if ts, _, _ = c.List(context.Background()); last(ts) != "Mine" && last(ts) != "Mine v2" {
		t.Fatalf("during refresh: %s", last(ts))
	}
	c.waitIdle()
	ts, _, _ = c.List(context.Background())
	if fake.n() != 2 || last(ts) != "Mine v2" {
		t.Fatalf("after expiry: %d calls, %s", fake.n(), last(ts))
	}

	// A failed fetch keeps the last good list and reports the error.
	fake.set(listB, errors.New("boom"))
	clock.Add(time.Hour)
	c.List(context.Background())
	c.waitIdle()
	ts, _, src = c.List(context.Background())
	if last(ts) != "Mine v2" || !strings.Contains(src.Error, "boom") || src.FetchedAt == nil {
		t.Fatalf("after error: %s %+v", last(ts), src)
	}
	// An unparseable list too (the admin's Refresh waits for the result).
	fake.set(`<html>`, nil)
	c.Refresh(context.Background())
	ts, _, src = c.List(context.Background())
	if last(ts) != "Mine v2" || !strings.Contains(src.Error, "JSON") {
		t.Fatalf("bad list: %+v", src)
	}

	// Refresh fetches at once, without the minimum interval.
	fake.set(listA, nil)
	before := fake.n()
	c.Refresh(context.Background())
	ts, _, src = c.List(context.Background())
	if fake.n() != before+1 || last(ts) != "Mine" || src.Error != "" {
		t.Fatalf("refresh: %d calls %+v", fake.n()-before, src)
	}

	// TTL 0 still waits the minimum interval between automatic fetches;
	// private networks follow the setting.
	setCfg(func(c *Config) { c.TTL, c.AllowPrivate = 0, true })
	before = fake.n()
	for range 5 {
		c.List(context.Background())
	}
	c.waitIdle()
	if fake.n() != before {
		t.Fatalf("TTL 0 within the minimum interval: %d calls", fake.n()-before)
	}
	clock.Add(MinRefreshInterval)
	c.List(context.Background())
	c.List(context.Background())
	c.waitIdle()
	if fake.n() != before+1 || !fake.opts.AllowPrivate {
		t.Fatalf("TTL 0 after the interval: %d calls, %+v", fake.n()-before, fake.opts)
	}

	// A new URL drops the old list at once; no URL means built-in only.
	fake.set(listA, errors.New("down"))
	setCfg(func(c *Config) { c.URL = "https://other.example.com/t.json" })
	ts, _, src = c.List(context.Background())
	if len(ts) != len(builtin) || src.FetchedAt != nil || !strings.Contains(src.Error, "down") {
		t.Fatalf("new URL: %d templates %+v", len(ts), src)
	}
	setCfg(func(c *Config) { c.URL = "" })
	before = fake.n()
	ts, _, src = c.List(context.Background())
	if len(ts) != len(builtin) || fake.n() != before || src != (Source{}) {
		t.Fatalf("no URL: %d templates, %d calls, %+v", len(ts), fake.n()-before, src)
	}
}

// Concurrent callers share one fetch, and with a good list they never wait
// for a slow refresh (the lock is not held during the fetch).
func TestCatalogueSingleFlightAndStale(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	gate, started := make(chan struct{}), make(chan struct{}, 100)
	fake := &b4FakeList{body: listA, gate: gate, started: started}
	c := &Catalogue{
		Config: func() Config { return Config{URL: "https://lists.example.com/t.json", TTL: 0} },
		Now:    clock.Now,
		Fetch:  fake.fetch,
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ts, _, _ := c.List(context.Background())
			if ts[len(ts)-1].Title != "Mine" {
				t.Errorf("got %s", ts[len(ts)-1].Title)
			}
		}()
	}
	<-started
	close(gate)
	wg.Wait()
	if fake.n() != 1 {
		t.Fatalf("%d fetches for 20 callers", fake.n())
	}

	// A slow refresh: callers keep getting the last good list at once.
	fake.mu.Lock()
	fake.gate = make(chan struct{})
	fake.body = listB
	slow := fake.gate
	fake.mu.Unlock()
	clock.Add(MinRefreshInterval)
	c.List(context.Background())
	<-started
	done := make(chan string)
	go func() {
		ts, _, _ := c.List(context.Background())
		done <- ts[len(ts)-1].Title
	}()
	select {
	case got := <-done:
		if got != "Mine" {
			t.Fatalf("stale list: %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("List waited for a running refresh")
	}
	close(slow)
	c.waitIdle()
	if ts, _, _ := c.List(context.Background()); ts[len(ts)-1].Title != "Mine v2" || fake.n() != 2 {
		t.Fatalf("after refresh: %s, %d fetches", ts[len(ts)-1].Title, fake.n())
	}
	// A cancelled first caller does not hang.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c2 := &Catalogue{Config: c.Config, Now: clock.Now, Fetch: func(ctx context.Context, _ string, _ safefetch.Options) ([]byte, error) {
		time.Sleep(50 * time.Millisecond)
		return []byte(listA), nil
	}}
	c2.List(ctx)
	c2.waitIdle()
}

func TestCatalogueFind(t *testing.T) {
	c := &Catalogue{Config: func() Config { return Config{} }}
	ts, _, _ := c.List(context.Background())
	got, ok := c.Find(context.Background(), ts[2].ID)
	if !ok || got.Title != ts[2].Title {
		t.Fatal(got, ok)
	}
	if _, ok := c.Find(context.Background(), "000000000000"); ok {
		t.Fatal("found an unknown ID")
	}
}
