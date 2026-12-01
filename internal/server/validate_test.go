package server

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

func TestContainerActionInvalidID(t *testing.T) {
	e := newEnv(t, nil)
	for _, p := range []string{
		"/api/hosts/local/containers/..%2fx/start",
		"/api/hosts/local/containers/-x/stop",
		"/api/hosts/local/containers/" + strings.Repeat("a", 129) + "/start",
		"/api/hosts/local/containers/a%00/start",
	} {
		wantError(t, e.req("POST", p), 400, "invalid container id")
	}
	wantError(t, e.req("DELETE", "/api/hosts/local/containers/-x"), 400, "invalid container id")
	wantError(t, e.req("GET", "/api/hosts/local/containers/-x/logs"), 400, "invalid container id")
	for _, c := range e.fake.Recorded() {
		if !strings.HasPrefix(c, "ping") {
			t.Fatalf("engine called: %v", e.fake.Recorded())
		}
	}
}

func TestContainerConflict409(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.ActionErr = docker.NewError(docker.ErrConflict, "container abc is not running")
	})
	wantError(t, e.req("POST", "/api/hosts/local/containers/abc/pause"), 409, "container abc is not running")
	e.fake.ActionErr = docker.NewError(docker.ErrInvalid, "bad parameter")
	wantError(t, e.req("POST", "/api/hosts/local/containers/abc/start"), 400, "bad parameter")
}

func TestDecodeJSONRejectsUnknownFieldsAndOversize(t *testing.T) {
	type body struct {
		Name string `json:"name"`
	}
	run := func(in string, max int64) (*httptest.ResponseRecorder, body, bool) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader(in))
		var b body
		ok := decodeJSON(rec, req, max, &b)
		return rec, b, ok
	}
	if _, b, ok := run(`{"name":"x"}`, 100); !ok || b.Name != "x" {
		t.Fatalf("valid body: %v %+v", ok, b)
	}
	for _, in := range []string{`{"name":"x","extra":1}`, `{"name":`, `{"name":"x"} {}`, `[]`, ``} {
		rec, _, ok := run(in, 100)
		if ok || rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid request body") {
			t.Errorf("%q: ok=%v %d %s", in, ok, rec.Code, rec.Body)
		}
	}
	rec, _, ok := run(`{"name":"`+strings.Repeat("x", 200)+`"}`, 100)
	if ok || rec.Code != 413 {
		t.Fatalf("oversize: ok=%v %d %s", ok, rec.Code, rec.Body)
	}
}

// flushRecorder counts flushes so the test sees each line go out on its own.
type flushRecorder struct {
	*httptest.ResponseRecorder
	flushed []string
}

func (f *flushRecorder) Flush() {
	f.flushed = append(f.flushed, f.Body.String())
	f.ResponseRecorder.Flush()
}

func TestNDJSONFlushesEachLine(t *testing.T) {
	rec := &flushRecorder{ResponseRecorder: httptest.NewRecorder()}
	n := newNDJSON(rec)
	if n.Started() {
		t.Fatal("started before the first line")
	}
	if err := n.Send(map[string]any{"status": "Downloading", "current": 1}); err != nil {
		t.Fatal(err)
	}
	if err := n.SendError("boom"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"{\"current\":1,\"status\":\"Downloading\"}\n",
		"{\"current\":1,\"status\":\"Downloading\"}\n{\"error\":\"boom\"}\n",
	}
	if len(rec.flushed) != 2 || rec.flushed[0] != want[0] || rec.flushed[1] != want[1] {
		t.Fatalf("flushes %q", rec.flushed)
	}
	h := rec.Header()
	if rec.Code != 200 || h.Get("Content-Type") != "application/x-ndjson" || h.Get("Cache-Control") != "no-store" || h.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("status %d headers %v", rec.Code, h)
	}
}

// A handler that calls extendReadDeadline can read a body that arrives more
// slowly than the server's ReadTimeout; one that does not, cannot.
func TestExtendReadDeadline(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/extended", func(w http.ResponseWriter, r *http.Request) {
		if err := extendReadDeadline(w, 5*time.Second); err != nil {
			t.Error(err)
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		io.WriteString(w, string(b))
	})
	mux.HandleFunc("/plain", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		io.WriteString(w, string(b))
	})
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()

	slowPost := func(path string) (string, error) {
		conn, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			return "", err
		}
		defer conn.Close()
		io.WriteString(conn, "POST "+path+" HTTP/1.1\r\nHost: x\r\nContent-Length: 6\r\nConnection: close\r\n\r\n")
		for _, part := range []string{"ab", "cd", "ef"} {
			time.Sleep(150 * time.Millisecond)
			if _, err := io.WriteString(conn, part); err != nil {
				return "", err
			}
		}
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			return "", &httpStatusErr{resp.StatusCode}
		}
		return string(b), nil
	}
	if got, err := slowPost("/extended"); err != nil || got != "abcdef" {
		t.Fatalf("extended: %q %v", got, err)
	}
	if got, err := slowPost("/plain"); err == nil {
		t.Fatalf("plain route read a slow body: %q", got)
	}
}

type httpStatusErr struct{ code int }

func (e *httpStatusErr) Error() string { return http.StatusText(e.code) }
