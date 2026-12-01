package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

var errNoRemove = errors.New("injected failure")

// deadlineRecorder is a ResponseRecorder that supports
// http.ResponseController.SetWriteDeadline and records the deadlines.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

func TestBrowseDownloadIdleDeadline(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 100<<10) // several stdcopy frames
	e := browseEnv(t, func(f *dockertest.FakeAPI) {
		f.HelperOutput = map[string][]byte{"read f": append([]byte("{\"size\":102400}\n"), body...)}
	})
	req := httptest.NewRequest("GET", "/api/hosts/local/volumes/data/files/content"+browseQuery("f"), nil)
	req.AddCookie(e.cookie)
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	start := time.Now()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.Len() != len(body) {
		t.Fatalf("code %d, %d bytes", rec.Code, rec.Body.Len())
	}
	// one deadline per write (header + 4 frames), each about 60 s ahead,
	// then cleared for the next request on the connection
	n := len(rec.deadlines)
	if n < 3 || !rec.deadlines[n-1].IsZero() {
		t.Fatalf("deadlines %v", rec.deadlines)
	}
	for _, d := range rec.deadlines[:n-1] {
		if ahead := d.Sub(start); ahead < 59*time.Second || ahead > 70*time.Second {
			t.Fatalf("deadline %v ahead", ahead)
		}
	}
}

func TestBrowseHelperTimeout504(t *testing.T) {
	old := helperStartTimeout
	helperStartTimeout = 50 * time.Millisecond
	t.Cleanup(func() { helperStartTimeout = old })
	e := browseEnv(t, func(f *dockertest.FakeAPI) { f.HelperHang = true })
	for _, route := range []string{"files", "files/content"} {
		wantError(t, e.req("GET", "/api/hosts/local/volumes/data/"+route+browseQuery("f")), 504, "the volume helper did not finish in time")
	}
	noHelpersLeft(t, e.fake)
}

const selfImageID = "sha256:2222222222222222222222222222222222222222222222222222222222222222"

// browseEnv: BoxShip runs in container testSelfID from selfImageID;
// volume "data" exists.
func browseEnv(t *testing.T, mutate func(f *dockertest.FakeAPI)) *env {
	t.Helper()
	return newEnvSelf(t, func(f *dockertest.FakeAPI) {
		f.AddImage(dockertest.Image{ID: selfImageID, RepoTags: []string{"ghcr.io/x/boxship:latest"}})
		f.AddContainer(dockertest.Container{ID: testSelfID, Name: "boxship", ImageID: selfImageID, Image: "ghcr.io/x/boxship:latest"})
		f.AddVolume(dockertest.Volume{Name: "data"})
		if mutate != nil {
			mutate(f)
		}
	}, testSelfID)
}

func browseQuery(p string) string { return "?path=" + url.QueryEscape(p) }

// noHelpersLeft fails when a helper container still exists.
func noHelpersLeft(t *testing.T, f *dockertest.FakeAPI) {
	t.Helper()
	for _, id := range f.ContainerIDs() {
		if c, _ := f.Container(id); c.Labels[docker.HelperLabel] != "" {
			t.Fatalf("helper %s left behind", c.Name)
		}
	}
}

func TestBrowsePathValidation(t *testing.T) {
	e := browseEnv(t, func(f *dockertest.FakeAPI) {
		f.HelperOutput = map[string][]byte{
			"list ":        []byte(`{"entries":[],"truncated":false}`),
			"list a/b.txt": []byte(`{"entries":[],"truncated":false}`),
			"read a/b.txt": []byte("{\"size\":2}\nhi"),
		}
	})
	bad := []string{"..", "a/../b", "/abs", "a//b", "a/", "./a", "a/.", "x\x00y", strings.Repeat("a", 5000), "\xff"}
	for _, p := range bad {
		for _, route := range []string{"files", "files/content"} {
			wantError(t, e.req("GET", "/api/hosts/local/volumes/data/"+route+browseQuery(p)), 400, "invalid path")
		}
	}
	if hasCall(e.fake, "create ") {
		t.Fatal("helper started for an invalid path")
	}
	for _, p := range []string{"", "a/b.txt"} {
		if rec := e.req("GET", "/api/hosts/local/volumes/data/files"+browseQuery(p)); rec.Code != 200 {
			t.Fatalf("list %q: code %d %s", p, rec.Code, rec.Body)
		}
	}
	if rec := e.req("GET", "/api/hosts/local/volumes/data/files/content"+browseQuery("a/b.txt")); rec.Code != 200 {
		t.Fatalf("read: code %d %s", rec.Code, rec.Body)
	}
}

func TestBrowseList(t *testing.T) {
	listing := `{"entries":[{"name":"dir","type":"dir","size":0,"mode":"drwxr-xr-x","modTime":"2026-01-01T00:00:00Z","unreadableName":true},` +
		`{"name":"l","type":"symlink","size":0,"mode":"Lrwxrwxrwx","modTime":"2026-01-01T00:00:00Z","target":"/etc/passwd","extra":"dropped"}],"truncated":true}`
	e := browseEnv(t, func(f *dockertest.FakeAPI) {
		f.HelperOutput = map[string][]byte{"list sub/dir": []byte(listing)}
	})
	rec := e.req("GET", "/api/hosts/local/volumes/data/files"+browseQuery("sub/dir"))
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var l browseListing
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	if l.Path != "sub/dir" || !l.Truncated || len(l.Entries) != 2 || l.Entries[1].Target != "/etc/passwd" ||
		!l.Entries[0].UnreadableName || l.Entries[1].UnreadableName {
		t.Fatalf("listing %+v", l)
	}
	if strings.Contains(rec.Body.String(), "extra") {
		t.Fatalf("unexpected field passed through: %s", rec.Body)
	}
	// The helper ran with BoxShip's own image on the right volume.
	var created []string
	for _, c := range e.fake.Recorded() {
		if strings.HasPrefix(c, "create boxship-helper-") {
			created = append(created, c)
		}
	}
	if len(created) != 1 {
		t.Fatalf("calls %v", e.fake.Recorded())
	}
	noHelpersLeft(t, e.fake)
}

func TestBrowseHelperExitCodes(t *testing.T) {
	cases := []struct {
		exit   int
		stderr string
		code   int
		msg    string
	}{
		{2, "invalid path", 400, "invalid path"},
		{4, "path not found", 404, "path not found"},
		{5, "not a directory", 400, "not a directory"},
		{5, "something odd <script>", 400, "not a regular file"},
		{1, "boom", 502, "volume helper failed (exit code 1): boom"},
		{127, "", 502, "volume helper failed (exit code 127)"},
	}
	for _, c := range cases {
		e := browseEnv(t, func(f *dockertest.FakeAPI) { f.HelperExit, f.HelperStderr = c.exit, c.stderr })
		wantError(t, e.req("GET", "/api/hosts/local/volumes/data/files"+browseQuery("x")), c.code, c.msg)
		noHelpersLeft(t, e.fake)
	}
}

func TestBrowseDownloadHeaders(t *testing.T) {
	e := browseEnv(t, func(f *dockertest.FakeAPI) {
		f.HelperOutput = map[string][]byte{"read dir/My Report <1>.html": []byte("{\"size\":19}\n<script>x</script>!!")}
	})
	rec := e.req("GET", "/api/hosts/local/volumes/data/files/content"+browseQuery("dir/My Report <1>.html"))
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/octet-stream" {
		t.Errorf("content type %q", h.Get("Content-Type"))
	}
	if h.Get("Content-Disposition") != `attachment; filename="My_Report_1_.html"` {
		t.Errorf("disposition %q", h.Get("Content-Disposition"))
	}
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Length") != "19" {
		t.Errorf("headers %v", h)
	}
	if rec.Body.String() != "<script>x</script>!" {
		t.Errorf("body %q", rec.Body.String())
	}
	// The size limit from the settings is passed to the helper.
	if !hasCall(e.fake, "create boxship-helper-") {
		t.Fatal("no helper")
	}
	noHelpersLeft(t, e.fake)
}

func TestBrowseDownloadLimitPassed(t *testing.T) {
	e := browseEnv(t, nil)
	var cmd []string
	e.fake.Errs = map[string]error{"RemoveContainer": errNoRemove}
	e.req("GET", "/api/hosts/local/volumes/data/files/content"+browseQuery("f"))
	for _, id := range e.fake.ContainerIDs() {
		if c, _ := e.fake.Container(id); c.Labels[docker.HelperLabel] != "" {
			cmd = c.Req.Config.Cmd
		}
	}
	// default volume_download_limit_mb is 10
	if strings.Join(cmd, " ") != "volume-helper read f 10485760" {
		t.Fatalf("cmd %v", cmd)
	}
}

func TestBrowseTooLarge413(t *testing.T) {
	e := browseEnv(t, func(f *dockertest.FakeAPI) { f.HelperExit, f.HelperStderr = 3, "file too large" })
	wantError(t, e.req("GET", "/api/hosts/local/volumes/data/files/content"+browseQuery("big.iso")), 413, "file larger than 10 MB")
	noHelpersLeft(t, e.fake)
}

func TestBrowseDownloadBadHeader(t *testing.T) {
	for name, out := range map[string]string{
		"no header":      "",
		"bad header":     "nonsense\n",
		"over limit":     "{\"size\":99999999999}\n",
		"long header":    strings.Repeat("x", 200),
		"more than said": "{\"size\":1}\nab",
	} {
		e := browseEnv(t, func(f *dockertest.FakeAPI) {
			f.HelperOutput = map[string][]byte{"read f": []byte(out)}
		})
		rec := e.req("GET", "/api/hosts/local/volumes/data/files/content"+browseQuery("f"))
		if name == "more than said" {
			// headers already sent: the body is cut at the announced size
			if rec.Code != 200 || rec.Body.String() != "a" {
				t.Errorf("%s: code %d body %q", name, rec.Code, rec.Body)
			}
		} else if rec.Code != 502 {
			t.Errorf("%s: code %d %s", name, rec.Code, rec.Body)
		}
		noHelpersLeft(t, e.fake)
	}
}

func TestBrowseNotInContainer501(t *testing.T) {
	e := newEnv(t, func(f *dockertest.FakeAPI) { f.AddVolume(dockertest.Volume{Name: "data"}) })
	for _, route := range []string{"files", "files/content"} {
		wantError(t, e.req("GET", "/api/hosts/local/volumes/data/"+route+browseQuery("a")), 501, "volume browsing needs BoxShip to run as a container")
	}
}

func TestBrowseMissingVolume404(t *testing.T) {
	e := browseEnv(t, nil)
	wantError(t, e.req("GET", "/api/hosts/local/volumes/ghost/files"), 404, "volume not found")
	if hasCall(e.fake, "create ") || e.fake.HasVolume("ghost") {
		t.Fatal("helper created for a missing volume")
	}
}

func TestBrowseContentRootIsDirectory(t *testing.T) {
	e := browseEnv(t, nil)
	wantError(t, e.req("GET", "/api/hosts/local/volumes/data/files/content"), 400, "is a directory")
}

func TestBrowseHelperFailureCleansUp(t *testing.T) {
	e := browseEnv(t, func(f *dockertest.FakeAPI) { f.Errs = map[string]error{"ContainerAction:start": errNoRemove} })
	rec := e.req("GET", "/api/hosts/local/volumes/data/files")
	if rec.Code != 502 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	noHelpersLeft(t, e.fake)
}
