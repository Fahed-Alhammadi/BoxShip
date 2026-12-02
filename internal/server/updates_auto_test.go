package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

const autoPath = "/api/hosts/local/updates/auto"

func autoRows(t *testing.T, st *store.Store) []string {
	t.Helper()
	rows, err := st.Autos(context.Background(), "local")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, r.Kind+":"+r.Target)
	}
	return out
}

func TestAutoUpdateChoices(t *testing.T) {
	self := strings.Repeat("d", 64)
	e := b2uNewEnv(t, self)
	e.addContainer("web", nil)
	e.b2uStack(t)
	e.fake.AddContainer(dockertest.Container{ID: self, Name: "boxship", Image: "nginx:1.27", ImageID: b2uO})
	s := e.session()

	for _, tc := range []struct {
		body string
		code int
		msg  string
	}{
		{`{"kind":"image","target":"web","enabled":true}`, 400, "kind must be"},
		{`{"kind":"container","target":"../x","enabled":true}`, 400, "invalid container name"},
		{`{"kind":"stack","target":"Bad Name","enabled":true}`, 400, "invalid stack name"},
		{`{"kind":"container","target":"nope","enabled":true}`, 404, ""},
		{`{"kind":"stack","target":"nope","enabled":true}`, 404, ""},
		{`{"kind":"container","target":"boxship","enabled":true}`, 409, "BoxShip's own container"},
		{`{"kind":"container","target":"blog-web-1","enabled":true}`, 409, autoStackOnlyMessage},
	} {
		b2uWant(t, s.do(e.h, "PUT", autoPath, tc.body), tc.code, tc.msg)
	}
	if got := autoRows(t, e.st); len(got) != 0 {
		t.Fatalf("refused choices were stored: %v", got)
	}

	for _, body := range []string{
		`{"kind":"container","target":"web","enabled":true}`,
		`{"kind":"container","target":"web","enabled":true}`, // twice is fine
		`{"kind":"stack","target":"blog","enabled":true}`,
	} {
		if rec := s.do(e.h, "PUT", autoPath, body); rec.Code != 204 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if got := strings.Join(autoRows(t, e.st), " "); got != "container:web stack:blog" {
		t.Fatalf("rows %q", got)
	}

	// The choices show on the host's containers.
	at := time.Unix(1_800_000_000, 0).UTC()
	if err := e.st.AutoFailed(context.Background(), "local", store.AutoContainer, "web", "sha256:x", at); err != nil {
		t.Fatal(err)
	}
	choices, err := e.srv().autoChoices(context.Background(), "local")
	if err != nil {
		t.Fatal(err)
	}
	targets := []updates.Target{{Containers: []updates.ContainerRef{
		{Name: "web"}, {Name: "other"},
		{Name: "blog-web-1", Stack: "blog", Managed: true},
		{Name: "blog", Stack: "ext"}, // an external container that happens to be named like the stack
	}}}
	attachAuto(targets, choices)
	c := targets[0].Containers
	if !c[0].Auto || c[0].AutoFailedAt == nil || !c[0].AutoFailedAt.Equal(at) || c[1].Auto || !c[2].Auto || c[2].AutoFailedAt != nil || c[3].Auto {
		t.Fatalf("attached %+v", c)
	}

	// Off again; turning off something unknown is not an error.
	for _, body := range []string{
		`{"kind":"container","target":"web","enabled":false}`,
		`{"kind":"container","target":"gone","enabled":false}`,
	} {
		if rec := s.do(e.h, "PUT", autoPath, body); rec.Code != 204 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if got := strings.Join(autoRows(t, e.st), " "); got != "stack:blog" {
		t.Fatalf("rows %q", got)
	}
}

// TestAutoUpdateForgottenWithStack: removing a stack drops its choice.
func TestAutoUpdateForgottenWithStack(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.b2uStack(t)
	s := e.session()
	if rec := s.do(e.h, "PUT", autoPath, `{"kind":"stack","target":"blog","enabled":true}`); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := s.do(e.h, "DELETE", "/api/hosts/local/stacks/blog", ""); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := autoRows(t, e.st); len(got) != 0 {
		t.Fatalf("rows %v", got)
	}
}

// TestAutoUpdateNothingDue: with nothing chosen, or nothing newer, no job
// is started.
func TestAutoUpdateNothingDue(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.addContainer("web", nil)
	srv := e.srv()
	srv.runAutoUpdates("local")
	if err := e.st.SetAuto(context.Background(), "local", store.AutoContainer, "web", 0); err != nil {
		t.Fatal(err)
	}
	srv.runAutoUpdates("local") // no check results in this env: nothing is newer
	jobs, err := e.jobs.HostJobs(context.Background(), "local", 10)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("jobs %+v %v", jobs, err)
	}
}
