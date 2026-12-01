package server

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
)

// stallReader returns its prefix, then blocks until its context ends (a
// long pull, build, import, export or download in progress). started is
// closed once the prefix was read.
type stallReader struct {
	ctx       context.Context
	prefix    *bytes.Reader
	start     func()
	closed    chan struct{}
	closeOnce sync.Once
}

func (s *stallReader) Read(p []byte) (int, error) {
	if s.prefix.Len() > 0 {
		return s.prefix.Read(p)
	}
	s.start()
	select {
	case <-s.ctx.Done():
		return 0, s.ctx.Err()
	case <-s.closed:
		return 0, io.ErrClosedPipe
	}
}

func (s *stallReader) Close() error {
	s.closeOnce.Do(func() { close(s.closed) })
	return nil
}

// stallAPI is the fake engine whose streams stall after a first piece.
type stallAPI struct {
	*dockertest.FakeAPI
	started   chan struct{} // closed when a stream stalls
	startOnce sync.Once
}

func (a *stallAPI) stall(ctx context.Context, prefix []byte) io.ReadCloser {
	start := func() { a.startOnce.Do(func() { close(a.started) }) }
	return &stallReader{ctx: ctx, prefix: bytes.NewReader(prefix), start: start, closed: make(chan struct{})}
}

func (a *stallAPI) PullImage(ctx context.Context, _ string, _ docker.PullOptions) (io.ReadCloser, error) {
	return a.stall(ctx, []byte(`{"status":"Pulling from library/busybox"}`+"\n")), nil
}

func (a *stallAPI) BuildImage(ctx context.Context, buildCtx io.Reader, _ docker.BuildOptions) (io.ReadCloser, error) {
	if buildCtx != nil {
		_, _ = io.Copy(io.Discard, buildCtx)
	}
	return a.stall(ctx, []byte(`{"stream":"Step 1/1 : FROM busybox\n"}`+"\n")), nil
}

func (a *stallAPI) LoadImages(ctx context.Context, r io.Reader) (io.ReadCloser, error) {
	_, _ = io.Copy(io.Discard, r)
	return a.stall(ctx, []byte(`{"stream":"loading\n"}`+"\n")), nil
}

func (a *stallAPI) SaveImages(ctx context.Context, _ []string) (io.ReadCloser, error) {
	return a.stall(ctx, bytes.Repeat([]byte("t"), 64<<10)), nil
}

func (a *stallAPI) ContainerLogs(ctx context.Context, _ string, _ docker.LogOptions) (io.ReadCloser, bool, error) {
	return a.stall(ctx, bytes.Repeat([]byte("log line\n"), 8<<10)), true, nil
}

// AttachContainer serves the volume helper: the header of a 1 MB file and
// its first bytes, then nothing.
func (a *stallAPI) AttachContainer(ctx context.Context, _ string) (io.ReadCloser, error) {
	var b bytes.Buffer
	payload := append([]byte("{\"size\":1000000}\n"), bytes.Repeat([]byte("v"), 64<<10)...)
	hdr := make([]byte, 8)
	hdr[0] = 1
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(payload)))
	b.Write(hdr)
	b.Write(payload)
	return a.stall(ctx, b.Bytes()), nil
}

func newStallEnv(t *testing.T) (*env, *stallAPI) {
	t.Helper()
	fake := &dockertest.FakeAPI{Engine: docker.EngineInfo{Version: "27.0", OS: "linux", Arch: "amd64"}}
	fake.AddImage(dockertest.Image{ID: selfImageID, RepoTags: []string{"ghcr.io/x/boxship:latest"}})
	fake.AddContainer(dockertest.Container{ID: testSelfID, Name: "boxship", ImageID: selfImageID, Image: "ghcr.io/x/boxship:latest"})
	fake.AddContainer(dockertest.Container{Name: "web"})
	fake.AddVolume(dockertest.Volume{Name: "data"})
	api := &stallAPI{FakeAPI: fake, started: make(chan struct{})}
	h := newTestHandler(t, func(d *Deps) { d.Hosts = hosts.NewLocal(api, "local", testSelfID) })
	rec := login(h, "admin", testPassword, nil)
	if rec.Code != 200 {
		t.Fatalf("login %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return &env{h: h, fake: fake, cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}, api
}

type streamResult struct {
	code int
	body string
	err  error
}

// A long HTTP stream ends once its session is revoked, like the WebSocket
// streams: NDJSON streams with the reason as their last line, downloads
// with a broken connection (never a complete-looking file).
func TestLongStreamsEndWhenSessionRevoked(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	cases := []struct {
		name, method, path, ctype, body string
		ndjson                          bool
	}{
		{"pull", "POST", "/api/hosts/local/images/pull", "application/json", `{"ref":"busybox"}`, true},
		{"import", "POST", "/api/hosts/local/images/import", "application/x-tar", "tar data", true},
		{"build", "POST", "/api/hosts/local/images/build", "", "", true},
		{"export", "GET", "/api/hosts/local/images/" + strings.TrimPrefix(selfImageID, "sha256:") + "/export", "", "", false},
		{"log download", "GET", "/api/hosts/local/containers/web/logs?tail=10", "", "", false},
		{"volume file", "GET", "/api/hosts/local/volumes/data/files/content?path=f", "", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, api := newStallEnv(t)
			srv := httptest.NewServer(e.h)
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			body, ctype := c.body, c.ctype
			if c.name == "build" {
				body, ctype = buildForm(t)
			}
			req, _ := http.NewRequestWithContext(ctx, c.method, srv.URL+c.path, strings.NewReader(body))
			req.AddCookie(e.cookie)
			req.Header.Set(csrfHeader, e.csrf)
			req.Header.Set("X-Requested-With", "boxship")
			if ctype != "" {
				req.Header.Set("Content-Type", ctype)
			}
			done := make(chan streamResult, 1)
			go func() {
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					done <- streamResult{err: err}
					return
				}
				defer resp.Body.Close()
				b, err := io.ReadAll(resp.Body)
				done <- streamResult{code: resp.StatusCode, body: string(b), err: err}
			}()

			select {
			case <-api.started:
			case r := <-done:
				t.Fatalf("ended before the stream stalled: %d %v %.200s", r.code, r.err, r.body)
			case <-ctx.Done():
				t.Fatal("stream never started")
			}
			// Still running past a few rechecks while the session is valid.
			select {
			case r := <-done:
				t.Fatalf("ended while the session was valid: %d %v %.200s", r.code, r.err, r.body)
			case <-time.After(200 * time.Millisecond):
			}
			wsLogout(t, e)

			select {
			case r := <-done:
				if c.ndjson {
					if r.err != nil || r.code != 200 || !strings.Contains(r.body, reasonSessionEnded) {
						t.Fatalf("%d %v; last line should carry the reason: %.300s", r.code, r.err, r.body)
					}
				} else if r.err == nil {
					t.Fatalf("download ended cleanly (%d, %d bytes); a cut-off download must fail", r.code, len(r.body))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("stream still running after the session was revoked")
			}
		})
	}
}

// buildForm is a minimal Dockerfile build request.
func buildForm(t *testing.T) (string, string) {
	t.Helper()
	const boundary = "XBOUNDARYX"
	var b strings.Builder
	b.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"options\"\r\n\r\n")
	b.WriteString(`{"mode":"dockerfile","tags":["x:latest"]}`)
	b.WriteString("\r\n--" + boundary + "\r\nContent-Disposition: form-data; name=\"dockerfile\"\r\n\r\nFROM busybox\n")
	b.WriteString("\r\n--" + boundary + "--\r\n")
	return b.String(), "multipart/form-data; boundary=" + boundary
}

// The volume download ends with the reason when the session goes before
// the helper started sending.
func TestVolumeDownloadSessionEndsBeforeStart(t *testing.T) {
	setSessionRecheck(t, 50*time.Millisecond)
	e := browseEnv(t, func(f *dockertest.FakeAPI) { f.HelperHang = true })
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	done := make(chan streamResult, 1)
	go func() {
		req, _ := http.NewRequest("GET", srv.URL+"/api/hosts/local/volumes/data/files/content?path=f", nil)
		req.AddCookie(e.cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- streamResult{err: err}
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		done <- streamResult{code: resp.StatusCode, body: string(b)}
	}()
	time.Sleep(150 * time.Millisecond)
	wsLogout(t, e)
	select {
	case r := <-done:
		if r.err != nil || r.code != http.StatusUnauthorized || !strings.Contains(r.body, reasonSessionEnded) {
			t.Fatalf("%d %v %s", r.code, r.err, r.body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("download still waiting after the session was revoked")
	}
	noHelpersLeft(t, e.fake)
}
