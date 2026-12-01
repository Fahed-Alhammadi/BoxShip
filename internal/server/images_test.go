package server

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

const imagesPath = "/api/hosts/local/images"

// jsonReq sends a JSON body with the session and CSRF token.
func (e *env) jsonReq(method, path, body string) *httptest.ResponseRecorder {
	return do(e.h, method, path, body, map[string]string{csrfHeader: e.csrf, "Content-Type": "application/json"}, e.cookie)
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %s: %v", rec.Body, err)
	}
	return v
}

func wantFieldError(t *testing.T, rec *httptest.ResponseRecorder, field string) {
	t.Helper()
	if rec.Code != 400 {
		t.Fatalf("code %d, want 400, body %s", rec.Code, rec.Body)
	}
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m["field"] != field || m["error"] == "" {
		t.Fatalf("body %s, want field %q", rec.Body, field)
	}
}

func TestListImagesInUseAndDangling(t *testing.T) {
	var nginx, none, busybox string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		nginx = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:1.27", "nginx:latest"}, Size: 100})
		none = f.AddImage(dockertest.Image{Size: 5})
		busybox = f.AddImage(dockertest.Image{RepoTags: []string{"busybox:latest"}})
		f.AddContainer(dockertest.Container{Name: "web", Image: "nginx", ImageID: nginx})
		f.AddContainer(dockertest.Container{Name: "old", Image: "nginx", ImageID: nginx, State: "exited"})
	})
	rec := e.req("GET", imagesPath)
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	got := decodeBody[[]docker.ImageSummary](t, rec)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	byID := map[string]docker.ImageSummary{}
	for _, i := range got {
		byID[i.ID] = i
	}
	if n := byID[nginx]; n.Containers != 2 || !n.InUse || n.Dangling || len(n.RepoTags) != 2 || n.Size != 100 {
		t.Errorf("nginx %+v", n)
	}
	if n := byID[none]; n.Containers != 0 || n.InUse || !n.Dangling || n.RepoTags == nil {
		t.Errorf("dangling %+v", n)
	}
	if n := byID[busybox]; n.InUse || n.Dangling {
		t.Errorf("busybox %+v", n)
	}
	// Tags and digests are always arrays, never null.
	if strings.Contains(rec.Body.String(), "null") {
		t.Errorf("null in %s", rec.Body)
	}
}

func TestInspectImage(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}}) })
	rec := e.req("GET", imagesPath+"/"+id)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	got := decodeBody[map[string]any](t, rec)
	if got["Id"] != id {
		t.Fatalf("got %v", got)
	}
	wantError(t, e.req("GET", imagesPath+"/"+strings.Repeat("ab", 32)), 404, "image not found")
}

func TestImageHistory(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}})
		f.ImageHistoryResult = []docker.HistoryItem{
			{ID: id, CreatedBy: "CMD [\"nginx\"]", Size: 0, Tags: []string{"nginx:latest"}},
			{ID: "<missing>", CreatedBy: "ADD file:abc in /", Size: 1234},
		}
	})
	rec := e.req("GET", imagesPath+"/"+id+"/history")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	got := decodeBody[[]docker.HistoryItem](t, rec)
	if len(got) != 2 || got[1].Size != 1234 || got[0].CreatedBy != `CMD ["nginx"]` {
		t.Fatalf("got %+v", got)
	}
}

func TestTagImage(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}}) })
	for ref, want := range map[string]string{
		"myrepo/app:v1":                 "myrepo/app:v1",
		"docker.io/library/web":         "web:latest",
		"registry.example.com:5000/x:2": "registry.example.com:5000/x:2",
	} {
		rec := e.jsonReq("POST", imagesPath+"/"+id+"/tag", `{"ref":"`+ref+`"}`)
		if rec.Code != 204 {
			t.Fatalf("%s: code %d %s", ref, rec.Code, rec.Body)
		}
		img, _ := e.fake.ImageByRef(id)
		if !slices.Contains(img.RepoTags, want) {
			t.Fatalf("%s: tags %v, want %s", ref, img.RepoTags, want)
		}
	}
	wantError(t, e.jsonReq("POST", imagesPath+"/"+strings.Repeat("ab", 32)+"/tag", `{"ref":"x:1"}`), 404, "image not found")
}

func TestTagImageInvalidRef400(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}}) })
	for _, ref := range []string{"UPPER/case", "a b", "busybox@sha256:" + strings.Repeat("a", 64), "", strings.Repeat("a", 600)} {
		wantFieldError(t, e.jsonReq("POST", imagesPath+"/"+id+"/tag", `{"ref":"`+ref+`"}`), "ref")
	}
	rec := e.jsonReq("POST", imagesPath+"/"+id+"/tag", `{"ref":"x:1","extra":true}`)
	if rec.Code != 400 {
		t.Fatalf("unknown field: code %d", rec.Code)
	}
	if n := e.fake.Calls("TagImage"); n != 0 {
		t.Fatalf("engine called %d times", n)
	}
}

func TestTagImageNeedsCSRF(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) { id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}}) })
	rec := do(e.h, "POST", imagesPath+"/"+id+"/tag", `{"ref":"x:1"}`, nil, e.cookie)
	wantError(t, rec, 403, "invalid csrf token")
}

func TestRemoveImageInUse409(t *testing.T) {
	var id string
	var cid string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}})
		cid = f.AddContainer(dockertest.Container{Name: "web", Image: "nginx", ImageID: id})
	})
	rec := e.req("DELETE", imagesPath+"/"+id)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "being used by running container") {
		t.Fatalf("running: code %d %s", rec.Code, rec.Body)
	}
	if err := e.fake.ContainerAction(t.Context(), cid, docker.Stop); err != nil {
		t.Fatal(err)
	}
	rec = e.req("DELETE", imagesPath+"/"+id)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "must be forced") {
		t.Fatalf("stopped without force: code %d %s", rec.Code, rec.Body)
	}
	rec = e.req("DELETE", imagesPath+"/"+id+"?force=1")
	if rec.Code != 200 {
		t.Fatalf("force: code %d %s", rec.Code, rec.Body)
	}
	rep := decodeBody[docker.RemoveReport](t, rec)
	if !slices.Equal(rep.Deleted, []string{id}) || !slices.Equal(rep.Untagged, []string{"nginx:latest"}) {
		t.Fatalf("report %+v", rep)
	}
	if _, ok := e.fake.ImageByRef(id); ok {
		t.Fatal("image still there")
	}
	wantError(t, e.req("DELETE", imagesPath+"/"+id), 404, "image not found")
}

func TestUntagOnlyRef(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"app:1", "app:2", "nginx:latest"}})
	})
	rec := e.req("DELETE", imagesPath+"/"+id+"?ref=app:2&force=1")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	rep := decodeBody[docker.RemoveReport](t, rec)
	if !slices.Equal(rep.Untagged, []string{"app:2"}) || len(rep.Deleted) != 0 {
		t.Fatalf("report %+v", rep)
	}
	// "nginx" is normalised to the image's "nginx:latest" tag.
	if rec := e.req("DELETE", imagesPath+"/"+id+"?ref=nginx"); rec.Code != 200 {
		t.Fatalf("short ref: code %d %s", rec.Code, rec.Body)
	}
	img, ok := e.fake.ImageByRef(id)
	if !ok || !slices.Equal(img.RepoTags, []string{"app:1"}) {
		t.Fatalf("image %+v %v", img, ok)
	}
	if got := e.fake.Recorded(); !slices.Contains(got, "remove-image app:2 force=false") {
		t.Fatalf("calls %v", got)
	}
}

func TestUntagRefNotOnImage400(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"app:1", "app:2"}})
		f.AddImage(dockertest.Image{RepoTags: []string{"other:1"}})
	})
	wantFieldError(t, e.req("DELETE", imagesPath+"/"+id+"?ref=other:1"), "ref")
	wantFieldError(t, e.req("DELETE", imagesPath+"/"+id+"?ref=Bad%20Ref"), "ref")
	wantFieldError(t, e.req("DELETE", imagesPath+"/"+id+"?ref="), "ref")
	if n := e.fake.Calls("RemoveImage"); n != 0 {
		t.Fatalf("engine called %d times", n)
	}
}

func TestPruneDanglingVsAll(t *testing.T) {
	var used, tagged, dangling string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		used = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}, Size: 10})
		tagged = f.AddImage(dockertest.Image{RepoTags: []string{"busybox:latest"}, Size: 20})
		dangling = f.AddImage(dockertest.Image{Size: 30})
		f.AddContainer(dockertest.Container{Name: "web", ImageID: used})
	})
	rec := e.jsonReq("POST", imagesPath+"/prune", `{"all":false}`)
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	rep := decodeBody[docker.PruneReport](t, rec)
	if !slices.Equal(rep.Deleted, []string{dangling}) || rep.SpaceReclaimed != 30 {
		t.Fatalf("dangling prune %+v", rep)
	}
	rec = e.jsonReq("POST", imagesPath+"/prune", `{"all":true}`)
	rep = decodeBody[docker.PruneReport](t, rec)
	if !slices.Equal(rep.Deleted, []string{tagged}) || rep.SpaceReclaimed != 20 {
		t.Fatalf("all prune %+v", rep)
	}
	if _, ok := e.fake.ImageByRef(used); !ok {
		t.Fatal("used image pruned")
	}
	if rec := e.jsonReq("POST", imagesPath+"/prune", `{"all":"yes"}`); rec.Code != 400 {
		t.Fatalf("bad body: code %d", rec.Code)
	}
	// An empty result is [] not null.
	rec = e.jsonReq("POST", imagesPath+"/prune", `{"all":false}`)
	if !strings.Contains(rec.Body.String(), `"deleted":[]`) {
		t.Fatalf("empty prune %s", rec.Body)
	}
}

func TestImageIDValidation(t *testing.T) {
	e := newEnv(t, nil)
	for _, p := range []string{"/nginx", "/ABCDEF123456", "/abc", "/sha256:xyz", "/" + strings.Repeat("a", 65)} {
		for _, suffix := range []string{"", "/history", "/export"} {
			wantError(t, e.req("GET", imagesPath+p+suffix), 400, "invalid image id")
		}
		wantError(t, e.req("DELETE", imagesPath+p), 400, "invalid image id")
		wantError(t, e.jsonReq("POST", imagesPath+p+"/tag", `{"ref":"x:1"}`), 400, "invalid image id")
	}
	if got := e.fake.Recorded(); len(got) != 0 {
		t.Fatalf("engine called: %v", got)
	}
}

// Regression: the UI encodes the colon of "sha256:<hex>" as %3A. chi routes
// on the escaped path, so the handlers must unescape the parameter.
func TestImageRoutesAcceptEncodedSha256(t *testing.T) {
	var id string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		id = f.AddImage(dockertest.Image{RepoTags: []string{"nginx:latest"}})
		f.ImageHistoryResult = []docker.HistoryItem{{ID: id, CreatedBy: "CMD"}}
	})
	if !strings.HasPrefix(id, "sha256:") {
		t.Fatalf("fake image id %q has no sha256: prefix", id)
	}
	enc := strings.Replace(id, ":", "%3A", 1)
	for _, p := range []string{"/" + enc, "/" + enc + "/history"} {
		if rec := e.req("GET", imagesPath+p); rec.Code != 200 {
			t.Fatalf("GET %s: %d %s", p, rec.Code, rec.Body)
		}
	}
	// A %-escape that decodes to something invalid is still refused.
	wantError(t, e.req("GET", imagesPath+"/sha256%3A..%2Fx"), 400, "invalid image id")
}
