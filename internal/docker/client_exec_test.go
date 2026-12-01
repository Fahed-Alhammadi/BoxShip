package docker_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
)

// b1TTYEngine is a tiny Engine API whose one exec behaves like a shell at
// its prompt: it records stdin and ends on Ctrl-D (unless ignore is set).
type b1TTYEngine struct {
	ignore  bool
	running atomic.Bool
	mu      sync.Mutex
	stdin   []byte
}

func (b *b1TTYEngine) got() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.stdin...)
}

func b1StartTTYEngine(t *testing.T, ignore bool) (docker.API, *b1TTYEngine) {
	t.Helper()
	b := &b1TTYEngine{ignore: ignore}
	sock := filepath.Join(enginetest.ShortTempDir(t), "t.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ver := regexp.MustCompile(`^/v[0-9.]+/`)
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", enginetest.APIVersion)
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("POST /containers/{id}/exec", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"e1"}`))
	})
	mux.HandleFunc("GET /exec/{id}/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ID": "e1", "Running": b.running.Load(), "ExitCode": 0})
	})
	mux.HandleFunc("POST /exec/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = buf.WriteString("HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		_ = buf.Flush()
		b.running.Store(true)
		defer b.running.Store(false)
		rd := bufio.NewReader(io.MultiReader(buf.Reader, conn))
		for {
			c, err := rd.ReadByte()
			if err != nil {
				return
			}
			b.mu.Lock()
			b.stdin = append(b.stdin, c)
			b.mu.Unlock()
			if c == docker.KeyCtrlD && !b.ignore {
				return
			}
		}
	})
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loc := ver.FindStringIndex(r.URL.Path); loc != nil {
			r.URL.Path = r.URL.Path[loc[1]-1:]
		}
		mux.ServeHTTP(w, r)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { srv.Close() })
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	return api, b
}

func b1Exec(t *testing.T, api docker.API) docker.ExecSession {
	t.Helper()
	es, err := api.Exec(context.Background(), "web", docker.ExecOptions{Cmd: []string{"/bin/sh"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { es.Close() })
	go func() { _, _ = io.Copy(io.Discard, es) }()
	return es
}

func TestSDKExecHangupEndsShell(t *testing.T) {
	api, eng := b1StartTTYEngine(t, false)
	es := b1Exec(t, api)
	waitFor(t, "exec running", eng.running.Load)
	if _, err := es.Write([]byte("sleep 9")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start := time.Now()
	still, err := es.Hangup(ctx)
	if err != nil || still {
		t.Fatalf("still %v err %v", still, err)
	}
	if d := time.Since(start); d < docker.HangupGap {
		t.Fatalf("no pause between Ctrl-C and Ctrl-D (%v)", d)
	}
	if got := string(eng.got()); got != "sleep 9\x03\x04" {
		t.Fatalf("stdin %q", got)
	}
	if c, e := es.IDs(); c != "web" || e != "e1" {
		t.Fatalf("ids %q %q", c, e)
	}
}

func TestSDKExecHangupReportsSurvivor(t *testing.T) {
	api, eng := b1StartTTYEngine(t, true)
	es := b1Exec(t, api)
	waitFor(t, "exec running", eng.running.Load)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	still, err := es.Hangup(ctx)
	if err != nil || !still {
		t.Fatalf("still %v err %v", still, err)
	}
	if got := string(eng.got()); got != "\x03\x04" {
		t.Fatalf("stdin %q", got)
	}
}

func TestSDKExecHangupNoOpAfterExit(t *testing.T) {
	api, eng := b1StartTTYEngine(t, false)
	es := b1Exec(t, api)
	waitFor(t, "exec running", eng.running.Load)
	_, _ = es.Write([]byte{docker.KeyCtrlD})
	waitFor(t, "exec ended", func() bool { return !eng.running.Load() })
	still, err := es.Hangup(context.Background())
	if err != nil || still {
		t.Fatalf("still %v err %v", still, err)
	}
	if got := string(eng.got()); got != "\x04" {
		t.Fatalf("stdin %q", got)
	}
}

// Through the agent tunnel too: the keys travel as plain engine traffic.
func TestDialerClientExecHangup(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		ctx := tctx(t)
		before := e.ExecStarted.Load()
		es, err := api.Exec(ctx, "web", docker.ExecOptions{Cmd: []string{"/bin/sh"}})
		if err != nil {
			t.Fatal(err)
		}
		defer es.Close()
		waitFor(t, "exec started", func() bool { return e.ExecStarted.Load() > before })
		// The fake engine's shell is line-based: it ignores both keys.
		hctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		still, err := es.Hangup(hctx)
		if err != nil || !still {
			t.Fatalf("still %v err %v", still, err)
		}
	})
}
