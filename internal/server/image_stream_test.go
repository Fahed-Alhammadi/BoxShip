package server

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
)

// ndjsonLines splits an NDJSON response into decoded lines.
func ndjsonLines(t *testing.T, rec *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("content type %q", ct)
	}
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(rec.Body.Bytes()))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

func lastLine(t *testing.T, lines []map[string]any) map[string]any {
	t.Helper()
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	return lines[len(lines)-1]
}

// setUploadLimit sets the upload_limit_mb setting through the API.
func setUploadLimit(t *testing.T, e *env, mb int) {
	t.Helper()
	v := settings.Defaults()
	v.UploadLimitMB = mb
	if rec := e.jsonReq("PUT", "/api/settings/server", settingsBody(t, v)); rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body)
	}
}

func TestPullStreamsNDJSON(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.PullLines = []string{
			`{"status":"Pulling from library/nginx","id":"latest"}`,
			`{"status":"Downloading","progressDetail":{"current":5,"total":10},"id":"abc"}`,
			`{"status":"Digest: sha256:123"}`,
		}
	})
	rec := e.jsonReq("POST", imagesPath+"/pull", `{"ref":"nginx"}`)
	lines := ndjsonLines(t, rec)
	if len(lines) != 4 {
		t.Fatalf("lines %v", lines)
	}
	if lines[1]["id"] != "abc" || lines[1]["current"] != 5.0 || lines[1]["total"] != 10.0 || lines[1]["status"] != "Downloading" {
		t.Errorf("progress line %v", lines[1])
	}
	done := lastLine(t, lines)
	img, _ := e.fake.ImageByRef("nginx:latest")
	if done["done"] != true || done["imageId"] != img.ID || done["tags"].([]any)[0] != "nginx:latest" {
		t.Errorf("done %v", done)
	}
	if rec.Header().Get("X-Accel-Buffering") != "no" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", rec.Header())
	}
	if got := e.fake.Recorded(); !slices.Contains(got, "pull nginx:latest auth=false") {
		t.Errorf("calls %v", got)
	}
}

func TestPullEngineErrorLine(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.PullLines = []string{
			`{"status":"Pulling from library/nope","id":"latest"}`,
			`{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}`,
		}
	})
	lines := ndjsonLines(t, e.jsonReq("POST", imagesPath+"/pull", `{"ref":"nope:1"}`))
	if last := lastLine(t, lines); last["error"] != "manifest unknown" || len(lines) != 2 {
		t.Fatalf("lines %v", lines)
	}

	// An engine error before the stream starts is a plain HTTP error.
	e = newEnv(t, func(f *dockertest.FakeAPI) {
		f.Errs = map[string]error{"PullImage": docker.NewError(docker.ErrNotFound, "pull access denied")}
	})
	wantError(t, e.jsonReq("POST", imagesPath+"/pull", `{"ref":"nope:1"}`), 404, "image not found")
}

func TestPullInvalidRef400(t *testing.T) {
	e := newEnv(t, nil)
	for _, body := range []string{`{"ref":"UPPER/case"}`, `{"ref":"a b"}`, `{"ref":""}`} {
		wantFieldError(t, e.jsonReq("POST", imagesPath+"/pull", body), "ref")
	}
	if rec := e.jsonReq("POST", imagesPath+"/pull", `{"ref":"x","more":1}`); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	if n := e.fake.Calls("PullImage"); n != 0 {
		t.Fatalf("pulled %d times", n)
	}
}

func TestPullUsesRegistryAuthHook(t *testing.T) {
	fake := &dockertest.FakeAPI{}
	var gotHost, gotRef string
	h := newTestHandler(t, func(d *Deps) {
		d.Hosts = hosts.NewLocal(fake, "local", "")
		d.RegistryAuth = func(_ context.Context, hostID, ref string) (string, error) {
			gotHost, gotRef = hostID, ref
			if ref == "private/fail:latest" {
				return "", errors.New("vault locked")
			}
			return "c2VjcmV0", nil
		}
	})
	e := loginEnv(t, h, fake)
	ndjsonLines(t, e.jsonReq("POST", imagesPath+"/pull", `{"ref":"ghcr.io/o/app:1"}`))
	if gotHost != "local" || gotRef != "ghcr.io/o/app:1" {
		t.Fatalf("hook got %q %q", gotHost, gotRef)
	}
	if got := fake.Recorded(); !slices.Contains(got, "pull ghcr.io/o/app:1 auth=true") {
		t.Fatalf("calls %v", got)
	}
	wantError(t, e.jsonReq("POST", imagesPath+"/pull", `{"ref":"private/fail"}`), 502, "registry credentials: vault locked")
}

// loginEnv signs in to h and returns an env for it.
func loginEnv(t *testing.T, h http.Handler, fake *dockertest.FakeAPI) *env {
	t.Helper()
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
	return &env{h: h, fake: fake, cookie: sessionCookie(t, rec), csrf: resp.CSRFToken}
}

// part is one multipart part; parts are written in order.
type part struct {
	name, filename string
	data           []byte
}

func multipartBody(t *testing.T, parts ...part) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, p := range parts {
		var w io.Writer
		var err error
		if p.filename != "" {
			w, err = mw.CreateFormFile(p.name, p.filename)
		} else {
			w, err = mw.CreateFormField(p.name)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(p.data)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

func optionsPart(t *testing.T, v any) part {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return part{name: "options", data: b}
}

func (e *env) build(t *testing.T, parts ...part) *httptest.ResponseRecorder {
	t.Helper()
	body, ct := multipartBody(t, parts...)
	return do(e.h, "POST", imagesPath+"/build", string(body), map[string]string{csrfHeader: e.csrf, "Content-Type": ct}, e.cookie)
}

// tarEntries lists the names and contents of a tar.
func tarEntries(t *testing.T, data []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = string(b)
	}
}

func TestBuildDockerfileModeWrapsTar(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.BuildLines = []string{`{"stream":"Step 1/2 : FROM busybox\n"}`, `{"stream":"Step 2/2 : CMD [\"sh\"]\n"}`}
	})
	df := "FROM busybox\nCMD [\"sh\"]\n"
	arg := "1"
	rec := e.build(t,
		optionsPart(t, map[string]any{
			"mode": "dockerfile", "tags": []string{"myapp", "myapp:1.0"}, "dockerfile": "ignored/Dockerfile",
			"buildArgs": map[string]*string{"VERSION": &arg, "EMPTY": nil}, "labels": map[string]string{"a": "b"},
			"pull": true, "noCache": true,
		}),
		part{name: "dockerfile", data: []byte(df)},
	)
	lines := ndjsonLines(t, rec)
	if lines[0]["stream"] != "Step 1/2 : FROM busybox\n" {
		t.Errorf("first line %v", lines[0])
	}
	opts, ctxTar := e.fake.LastBuild()
	if got := tarEntries(t, ctxTar); len(got) != 1 || got["Dockerfile"] != df {
		t.Fatalf("context %v", got)
	}
	if !slices.Equal(opts.Tags, []string{"myapp:latest", "myapp:1.0"}) || opts.Dockerfile != "Dockerfile" ||
		!opts.Pull || !opts.NoCache || opts.Labels["a"] != "b" || *opts.BuildArgs["VERSION"] != "1" ||
		opts.BuildArgs["EMPTY"] != nil || opts.RemoteContext != "" {
		t.Fatalf("options %+v", opts)
	}
	done := lastLine(t, lines)
	img, ok := e.fake.ImageByRef("myapp:1.0")
	if !ok || done["done"] != true || done["imageId"] != img.ID || len(done["tags"].([]any)) != 2 {
		t.Fatalf("done %v (image %v)", done, img)
	}
}

func TestBuildTarModeStreamsUnchanged(t *testing.T) {
	var plain bytes.Buffer
	tw := tar.NewWriter(&plain)
	for name, content := range map[string]string{"build/Dockerfile.prod": "FROM scratch\n", "app.txt": "hi"} {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content))})
		_, _ = tw.Write([]byte(content))
	}
	_ = tw.Close()
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(plain.Bytes())
	_ = zw.Close()

	for name, data := range map[string][]byte{"plain": plain.Bytes(), "gzip": gz.Bytes()} {
		e := newEnv(t, nil)
		rec := e.build(t,
			optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"app:1"}, "dockerfile": "build/Dockerfile.prod"}),
			part{name: "context", filename: "ctx.tar", data: data},
		)
		if last := lastLine(t, ndjsonLines(t, rec)); last["done"] != true {
			t.Fatalf("%s: last %v", name, last)
		}
		opts, got := e.fake.LastBuild()
		if !bytes.Equal(got, data) {
			t.Fatalf("%s: context changed (%d bytes, want %d)", name, len(got), len(data))
		}
		if opts.Dockerfile != "build/Dockerfile.prod" {
			t.Fatalf("%s: dockerfile %q", name, opts.Dockerfile)
		}
	}
}

func TestBuildGitModeValidation(t *testing.T) {
	e := newEnv(t, nil)
	for _, remote := range []string{
		"http://github.com/o/r.git", "https://user:pw@github.com/o/r.git", "https://github.com/o/r .git",
		"https://github.com/" + strings.Repeat("a", 3000), "", "git@github.com:o/r.git", "file:///etc",
		// The classic builder fetches non-.git https URLs as plain tarballs.
		"https://github.com/o/r", "https://example.com/context.tar.gz", "https://github.com/o/r#main.git",
	} {
		rec := e.build(t, optionsPart(t, map[string]any{"mode": "git", "tags": []string{"app:1"}, "remote": remote}))
		wantFieldError(t, rec, "remote")
	}
	if n := e.fake.Calls("BuildImage"); n != 0 {
		t.Fatalf("built %d times", n)
	}
	good := "https://github.com/o/r.git#main:docker"
	rec := e.build(t, optionsPart(t, map[string]any{"mode": "git", "tags": []string{"app:1"}, "remote": good}))
	ndjsonLines(t, rec)
	opts, ctxData := e.fake.LastBuild()
	if opts.RemoteContext != good || len(ctxData) != 0 || opts.Dockerfile != "" {
		t.Fatalf("options %+v, context %d bytes", opts, len(ctxData))
	}
}

func TestBuildUploadLimit413(t *testing.T) {
	e := newEnv(t, nil)
	setUploadLimit(t, e, 1)
	rec := e.build(t,
		optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"app:1"}}),
		part{name: "context", filename: "ctx.tar", data: bytes.Repeat([]byte("x"), 2<<20)},
	)
	wantError(t, rec, 413, "upload larger than 1 MB")

	// Under the limit it works.
	rec = e.build(t,
		optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"app:1"}}),
		part{name: "context", filename: "ctx.tar", data: bytes.Repeat([]byte("x"), 512<<10)},
	)
	if last := lastLine(t, ndjsonLines(t, rec)); last["done"] != true {
		t.Fatalf("last %v", last)
	}
}

func TestBuildDockerfileTooLarge413(t *testing.T) {
	e := newEnv(t, nil)
	rec := e.build(t,
		optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"app:1"}}),
		part{name: "dockerfile", data: bytes.Repeat([]byte("#"), maxDockerfile+1)},
	)
	wantError(t, rec, 413, "Dockerfile larger than 1 MiB")
	rec = e.build(t, part{name: "options", data: bytes.Repeat([]byte(" "), maxBuildOptions+1)})
	wantError(t, rec, 413, "build options larger than 16 KiB")
	if n := e.fake.Calls("BuildImage"); n != 0 {
		t.Fatalf("built %d times", n)
	}
}

func TestBuildNeedsCSRF(t *testing.T) {
	e := newEnv(t, nil)
	body, ct := multipartBody(t,
		optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"app:1"}}),
		part{name: "dockerfile", data: []byte("FROM busybox\n")},
	)
	wantError(t, do(e.h, "POST", imagesPath+"/build", string(body), map[string]string{"Content-Type": ct}, e.cookie), 403, "invalid csrf token")
	wantError(t, do(e.h, "POST", imagesPath+"/build", string(body), map[string]string{"Content-Type": ct, csrfHeader: e.csrf}), 401, "not signed in")
	if n := e.fake.Calls("BuildImage"); n != 0 {
		t.Fatalf("built %d times", n)
	}
}

func TestBuildBadOptionsJSON400(t *testing.T) {
	e := newEnv(t, nil)
	cases := []struct {
		parts []part
		field string // "" = plain 400
	}{
		{[]part{{name: "options", data: []byte("{not json")}}, ""},
		{[]part{{name: "options", data: []byte(`{"mode":"tar","tags":["a:1"],"bogus":1}`)}}, ""},
		{[]part{{name: "options", data: []byte(`{"mode":"git","tags":["a:1"],"remote":"https://h/r.git"} {"x":1}`)}}, ""},                                                            // trailing data
		{[]part{optionsPart(t, map[string]any{"mode": "git", "tags": []string{"a:1"}, "remote": "https://h/r.git"}), {name: "context", data: []byte("x")}}, ""},                      // extra part
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}}), {name: "dockerfile", data: []byte("FROM x")}, {name: "more", data: []byte("y")}}, ""}, // extra part
		{[]part{{name: "dockerfile", data: []byte("FROM x")}}, ""},                                                                                                                   // options must come first
		{[]part{optionsPart(t, map[string]any{"mode": "zip", "tags": []string{"a:1"}})}, "mode"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{}})}, "tags"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"Bad Tag"}})}, "tags[0]"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a@sha256:" + strings.Repeat("a", 64)}})}, "tags[0]"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": slices.Repeat([]string{"a:1"}, 11)})}, "tags"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}, "buildArgs": map[string]string{"1BAD": "x"}})}, "buildArgs"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}, "labels": map[string]string{"": "x"}})}, "labels"},
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}})}, ""}, // missing dockerfile part
		{[]part{optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}}), {name: "dockerfile", data: []byte(" \n")}}, "dockerfile"},
		{[]part{optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"a:1"}}), {name: "dockerfile", data: []byte("FROM x")}}, ""}, // wrong part
	}
	for i, c := range cases {
		rec := e.build(t, c.parts...)
		if c.field != "" {
			wantFieldError(t, rec, c.field)
			continue
		}
		if rec.Code != 400 {
			t.Fatalf("case %d: code %d %s", i, rec.Code, rec.Body)
		}
	}
	// Not multipart at all.
	if rec := e.jsonReq("POST", imagesPath+"/build", `{"mode":"git"}`); rec.Code != 400 {
		t.Fatalf("json body: code %d", rec.Code)
	}
	if n := e.fake.Calls("BuildImage"); n != 0 {
		t.Fatalf("built %d times", n)
	}
}

func TestBuildDockerfilePathTraversal400(t *testing.T) {
	e := newEnv(t, nil)
	for _, p := range []string{"../Dockerfile", "/etc/passwd", "a/../../b", "./Dockerfile", "a//b"} {
		rec := e.build(t,
			optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"a:1"}, "dockerfile": p}),
			part{name: "context", filename: "c.tar", data: []byte("x")},
		)
		wantFieldError(t, rec, "dockerfile")
	}
}

func TestBuildEngineErrorLine(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.BuildLines = []string{`{"stream":"Step 1/1 : RUN false\n"}`, `{"errorDetail":{"code":1,"message":"The command '/bin/sh -c false' returned a non-zero code: 1"}}`}
	})
	rec := e.build(t,
		optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}}),
		part{name: "dockerfile", data: []byte("FROM busybox\nRUN false\n")},
	)
	lines := ndjsonLines(t, rec)
	if last := lastLine(t, lines); !strings.Contains(last["error"].(string), "non-zero code") {
		t.Fatalf("lines %v", lines)
	}
}

// slowBody writes data in n pieces, pausing between them, through a pipe.
func slowBody(data []byte, n int, pause time.Duration) io.ReadCloser {
	pr, pw := io.Pipe()
	go func() {
		step := (len(data) + n - 1) / n
		for i := 0; i < len(data); i += step {
			if i > 0 {
				time.Sleep(pause)
			}
			if _, err := pw.Write(data[i:min(i+step, len(data))]); err != nil {
				return
			}
		}
		pw.Close()
	}()
	return pr
}

// The server's ReadTimeout would cut a long upload off; the upload routes
// extend the deadline (after auth), other routes do not.
func TestUploadExtendsReadDeadline(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddImage(dockertest.Image{RepoTags: []string{"a:1"}}) })
	srv := httptest.NewUnstartedServer(e.h)
	srv.Config.ReadTimeout = 200 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	post := func(path, ct string, body io.ReadCloser) (int, error) {
		req, _ := http.NewRequest("POST", srv.URL+path, body)
		req.Header.Set("Content-Type", ct)
		req.Header.Set(csrfHeader, e.csrf)
		req.AddCookie(e.cookie)
		res, err := srv.Client().Do(req)
		if err != nil {
			return 0, err
		}
		defer res.Body.Close()
		_, _ = io.ReadAll(res.Body)
		return res.StatusCode, nil
	}

	data, ct := multipartBody(t,
		optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"app:1"}}),
		part{name: "context", filename: "c.tar", data: bytes.Repeat([]byte("x"), 4096)},
	)
	code, err := post(imagesPath+"/build", ct, slowBody(data, 4, 200*time.Millisecond))
	if err != nil || code != 200 {
		t.Fatalf("slow build upload: %d %v", code, err)
	}
	if _, got := e.fake.LastBuild(); len(got) != 4096 {
		t.Fatalf("context %d bytes", len(got))
	}

	code, err = post(imagesPath+"/import", "application/x-tar", slowBody(bytes.Repeat([]byte("y"), 4096), 4, 200*time.Millisecond))
	if err != nil || code != 200 {
		t.Fatalf("slow import upload: %d %v", code, err)
	}

	code, err = post(imagesPath+"/"+id+"/tag", "application/json", slowBody([]byte(`{"ref":"slow:1"}`), 4, 200*time.Millisecond))
	if err == nil && code == 204 {
		t.Fatal("slow JSON body was accepted past the read timeout")
	}
}

func TestExportStreamsTarWithAllTags(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"ghcr.io/o/app:1.2", "app:latest"}})
		f.SaveData = []byte("tar bytes")
	})
	rec := e.req("GET", imagesPath+"/"+id+"/export")
	if rec.Code != 200 || rec.Body.String() != "tar bytes" {
		t.Fatalf("code %d %q", rec.Code, rec.Body)
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/x-tar" ||
		h.Get("Content-Disposition") != `attachment; filename="ghcr.io_o_app_1.2.tar"` ||
		h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers %v", h)
	}
	if got := e.fake.LastSave(); !slices.Equal(got, []string{"ghcr.io/o/app:1.2", "app:latest"}) {
		t.Fatalf("saved %v", got)
	}
}

func TestExportUntaggedUsesID(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddImage(dockertest.Image{}) })
	rec := e.req("GET", imagesPath+"/"+id+"/export")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	short := strings.TrimPrefix(id, "sha256:")[:12]
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="`+short+`.tar"` {
		t.Fatalf("disposition %q", got)
	}
	if got := e.fake.LastSave(); !slices.Equal(got, []string{id}) {
		t.Fatalf("saved %v", got)
	}
	wantError(t, e.req("GET", imagesPath+"/"+strings.Repeat("cd", 32)+"/export"), 404, "image not found")
}

func (e *env) importReq(body []byte, ct string) *httptest.ResponseRecorder {
	return do(e.h, "POST", imagesPath+"/import", string(body), map[string]string{csrfHeader: e.csrf, "Content-Type": ct}, e.cookie)
}

func TestImportStreamsBodyToEngine(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.LoadLines = []string{
			`{"stream":"Loaded image: app:1\n"}`,
			`{"stream":"Loaded image: app:latest\n"}`,
		}
	})
	data := bytes.Repeat([]byte{0, 1, 2, 'x'}, 10000)
	lines := ndjsonLines(t, e.importReq(data, "application/x-tar"))
	if !bytes.Equal(e.fake.LastLoad(), data) {
		t.Fatal("body changed on the way to the engine")
	}
	if lines[0]["stream"] != "Loaded image: app:1\n" {
		t.Fatalf("first %v", lines[0])
	}
	done := lastLine(t, lines)
	if done["done"] != true || len(done["tags"].([]any)) != 2 || done["tags"].([]any)[1] != "app:latest" {
		t.Fatalf("done %v", done)
	}
	if _, ok := e.fake.ImageByRef("app:1"); !ok {
		t.Fatal("loaded image missing")
	}
	// gzip is accepted too (the engine detects compression).
	ndjsonLines(t, e.importReq([]byte("gz"), "application/gzip"))

	// An untagged image comes back as an ID.
	e.fake.LoadLines = []string{`{"stream":"Loaded image ID: sha256:abc\n"}`}
	if done := lastLine(t, ndjsonLines(t, e.importReq(data, "application/x-tar"))); done["imageId"] != "sha256:abc" {
		t.Fatalf("done %v", done)
	}
}

func TestImportLimit413(t *testing.T) {
	e := newEnv(t, nil)
	setUploadLimit(t, e, 1)
	wantError(t, e.importReq(bytes.Repeat([]byte("x"), 2<<20), "application/x-tar"), 413, "upload larger than 1 MB")
}

func TestImportWrongContentType415(t *testing.T) {
	e := newEnv(t, nil)
	for _, ct := range []string{"application/json", "", "multipart/form-data; boundary=x", "text/plain"} {
		rec := e.importReq([]byte("x"), ct)
		if rec.Code != 415 {
			t.Fatalf("%q: code %d", ct, rec.Code)
		}
	}
	if n := e.fake.Calls("LoadImages"); n != 0 {
		t.Fatalf("loaded %d times", n)
	}
}

func TestImportNeedsCSRF(t *testing.T) {
	e := newEnv(t, nil)
	rec := do(e.h, "POST", imagesPath+"/import", "x", map[string]string{"Content-Type": "application/x-tar"}, e.cookie)
	wantError(t, rec, 403, "invalid csrf token")
	if got := e.fake.Recorded(); len(got) != 0 {
		t.Fatalf("engine called: %v", got)
	}
}

func TestBuildWithoutImageIDErrorLine(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.BuildLines = []string{`{"stream":"Step 1/1 : FROM busybox\n"}`}
		f.BuildNoAux = true
	})
	rec := e.build(t,
		optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"a:1"}}),
		part{name: "dockerfile", data: []byte("FROM busybox\n")},
	)
	if last := lastLine(t, ndjsonLines(t, rec)); last["error"] != "build finished without an image ID" || last["done"] != nil {
		t.Fatalf("last %v", last)
	}
}

// A save that breaks off mid-stream must not look like a complete
// download: the connection is reset instead of ending cleanly.
func TestExportAbortsOnStreamError(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"app:1"}})
		f.SaveData = bytes.Repeat([]byte("t"), 64<<10)
		f.SaveReadErr = errors.New("engine went away")
	})
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest("GET", srv.URL+imagesPath+"/"+id+"/export", nil)
	req.AddCookie(e.cookie)
	res, err := srv.Client().Do(req)
	if err != nil {
		return // reset before the headers: also a failed download
	}
	defer res.Body.Close()
	if _, err := io.ReadAll(res.Body); err == nil {
		t.Fatal("truncated export read as a complete download")
	}
}

// Build contexts and imports are streamed: the engine call starts while the
// upload is still arriving, so the server never holds the whole body.
func TestUploadsAreStreamed(t *testing.T) {
	started := make(chan struct{}, 1)
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.UploadStarted = func() { started <- struct{}{} }
	})
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	run := func(path, ct string, head, tail []byte) {
		t.Helper()
		pr, pw := io.Pipe()
		done := make(chan error, 1)
		go func() {
			req, _ := http.NewRequest("POST", srv.URL+path, pr)
			req.Header.Set("Content-Type", ct)
			req.Header.Set(csrfHeader, e.csrf)
			req.AddCookie(e.cookie)
			res, err := srv.Client().Do(req)
			if err == nil {
				_, _ = io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != 200 {
					err = errors.New(res.Status)
				}
			}
			done <- err
		}()
		if _, err := pw.Write(head); err != nil {
			t.Fatal(err)
		}
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			pw.Close()
			t.Fatalf("%s: engine call did not start before the upload finished", path)
		}
		_, _ = pw.Write(tail)
		pw.Close()
		if err := <-done; err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}

	body, ct := multipartBody(t,
		optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"app:1"}}),
		part{name: "context", filename: "c.tar", data: bytes.Repeat([]byte("x"), 64<<10)},
	)
	run(imagesPath+"/build", ct, body[:len(body)/2], body[len(body)/2:])
	if _, got := e.fake.LastBuild(); len(got) != 64<<10 {
		t.Fatalf("context %d bytes", len(got))
	}
	data := bytes.Repeat([]byte("y"), 64<<10)
	run(imagesPath+"/import", "application/x-tar", data[:1000], data[1000:])
	if !bytes.Equal(e.fake.LastLoad(), data) {
		t.Fatal("import body changed")
	}
}

// b3Build sends a build as s on the local host.
func b3Build(t *testing.T, e *b3Env, s session, parts ...part) *httptest.ResponseRecorder {
	t.Helper()
	body, ct := multipartBody(t, parts...)
	return b3Check(t, do(e.h, "POST", imagesPath+"/build", string(body), map[string]string{csrfHeader: s.csrf, "Content-Type": ct}, s.cookie))
}

// b3BuildKeys returns the sorted X-Registry-Config keys of the last build
// and checks each login's server address matches its key.
func b3BuildKeys(t *testing.T, e *b3Env) []string {
	t.Helper()
	opts, _ := e.fake.LastBuild()
	for k, a := range opts.AuthConfigs {
		if a.ServerAddress != k || a.Password != b3Pass || a.Username == "" {
			t.Fatalf("login for %s: %v", k, a)
		}
	}
	return slices.Sorted(maps.Keys(opts.AuthConfigs))
}

// TestBuildDockerfileModeUsesFromLines: a Dockerfile build sends only the
// registries its FROM lines name, and of those only the usable ones.
func TestBuildDockerfileModeUsesFromLines(t *testing.T) {
	e := b3NewEnv(t, nil)
	b3Registries(t, e)
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	df := "FROM nginx AS web\nFROM ghcr.io/octo/base:1\nFROM registry.example.com:5000/x\nCOPY --from=web /a /a\n"
	opts := optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"app:1"}})
	ndjsonLines(t, b3Build(t, e, e.admin, opts, part{name: "dockerfile", data: []byte(df)}))
	if got := b3BuildKeys(t, e); !slices.Equal(got, []string{"ghcr.io", dockerHubAuthKey, "registry.example.com:5000"}) {
		t.Fatalf("admin build keys %v", got)
	}
	ndjsonLines(t, b3Build(t, e, e.bob, opts, part{name: "dockerfile", data: []byte(df)}))
	if got := b3BuildKeys(t, e); !slices.Equal(got, []string{"ghcr.io"}) {
		t.Fatalf("user build keys %v", got)
	}
	ndjsonLines(t, b3Build(t, e, e.admin, opts, part{name: "dockerfile", data: []byte("FROM quay.io/a/b\n")}))
	if got := b3BuildKeys(t, e); len(got) != 0 {
		t.Fatalf("unrelated registry sent %v", got)
	}
	// Picking registries is for tar and Git builds only.
	withIDs := optionsPart(t, map[string]any{"mode": "dockerfile", "tags": []string{"app:1"}, "registries": []int64{1}})
	wantFieldError(t, b3Build(t, e, e.admin, withIDs, part{name: "dockerfile", data: []byte(df)}), "registries")
}

// TestBuildTarAndGitModesUsePickedRegistries: only the picked registries,
// each of which must be usable by the caller.
func TestBuildTarAndGitModesUsePickedRegistries(t *testing.T) {
	e := b3NewEnv(t, nil)
	b3Registries(t, e)
	e.exec(t, `INSERT INTO host_users VALUES ('local', ?)`, e.bobID)
	ids := map[string]int64{}
	for _, r := range e.b3List(t, e.admin) {
		ids[r.Address] = r.ID
	}
	tarCtx := part{name: "context", filename: "c.tar", data: []byte("not really a tar")}
	tarOpts := func(reg []int64) part {
		return optionsPart(t, map[string]any{"mode": "tar", "tags": []string{"app:1"}, "registries": reg})
	}
	gitOpts := func(reg []int64) part {
		return optionsPart(t, map[string]any{"mode": "git", "tags": []string{"app:1"}, "remote": "https://github.com/o/r.git", "registries": reg})
	}

	ndjsonLines(t, b3Build(t, e, e.admin, tarOpts(nil), tarCtx))
	if got := b3BuildKeys(t, e); len(got) != 0 {
		t.Fatalf("no pick, keys %v", got)
	}
	ndjsonLines(t, b3Build(t, e, e.admin, tarOpts([]int64{ids["registry.example.com:5000"], ids["docker.io"]}), tarCtx))
	if got := b3BuildKeys(t, e); !slices.Equal(got, []string{dockerHubAuthKey, "registry.example.com:5000"}) {
		t.Fatalf("admin tar keys %v", got)
	}
	ndjsonLines(t, b3Build(t, e, e.bob, gitOpts([]int64{ids["ghcr.io"]})))
	if got := b3BuildKeys(t, e); !slices.Equal(got, []string{"ghcr.io"}) {
		t.Fatalf("user git keys %v", got)
	}
	builds := e.fake.Calls("BuildImage")
	// Refused: a user's unshared registry (same answer as an unknown id),
	// an unknown id, too many ids.
	for _, c := range []struct {
		s   session
		opt part
	}{
		{e.bob, tarOpts([]int64{ids["registry.example.com:5000"]})},
		{e.bob, gitOpts([]int64{ids["ghcr.io"], ids["docker.io"]})},
		{e.admin, tarOpts([]int64{999})},
		{e.admin, tarOpts(slices.Repeat([]int64{ids["ghcr.io"]}, maxBuildRegistries+1))},
	} {
		rec := b3Build(t, e, c.s, c.opt, tarCtx)
		wantFieldError(t, rec, "registries")
		if strings.Contains(rec.Body.String(), "Work") {
			t.Fatalf("refusal names the registry: %s", rec.Body)
		}
	}
	if n := e.fake.Calls("BuildImage"); n != builds {
		t.Fatalf("refused builds ran: %d", n-builds)
	}
}
