package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// offerUpdate makes every container on nginx:1.27 (b2uO) have an update
// to b2uD2.
func (e *b2uEnv) offerUpdate() {
	e.deps.Updater.SetResultsForTest(func(hostID, ref, imageID string) (updates.Check, bool) {
		if ref == "docker.io/library/nginx:1.27" && imageID == b2uO {
			return updates.Check{HostID: hostID, ImageRef: ref, ImageID: imageID, Status: updates.StatusAvailable, RemoteDigest: b2uD2}, true
		}
		return updates.Check{}, false
	})
}

func (e *b2uEnv) plan(t *testing.T) hostPlan {
	t.Helper()
	rec := e.session().do(e.h, "GET", "/api/hosts/local/updates/plan", "")
	if rec.Code != 200 {
		t.Fatalf("plan: %d %s", rec.Code, rec.Body)
	}
	var p hostPlan
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func confirmBody(items []planItem) string {
	b, _ := json.Marshal(map[string]any{"items": items})
	return string(b)
}

// TestUpdateAllRunsOnlyReviewed: a confirmed Update all runs exactly the
// reviewed items, even when another became eligible since (review
// finding 3), and refuses with plan-changed when a reviewed item changed.
func TestUpdateAllRunsOnlyReviewed(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.offerUpdate()
	e.addContainer("web1", nil)
	e.addContainer("web2", nil)
	e.b2uStack(t)
	s := e.session()

	p := e.plan(t)
	var got []string
	for _, it := range p.Items {
		got = append(got, fmt.Sprintf("%s:%s:%s", it.Kind, it.Target, it.Digest))
	}
	want := "container:web1:" + b2uD2 + " container:web2:" + b2uD2 + " stack:blog:" + b2uD2
	if strings.Join(got, " ") != want || p.Incomplete || len(p.Unreadable) != 0 || p.Limit != 500 {
		t.Fatalf("plan %+v, want %s", p, want)
	}
	if svcs := p.Items[2].Services; len(svcs) == 0 || svcs[0].Container != "blog-web-1" || svcs[0].Service != "web" || svcs[0].Digest != b2uD2 {
		t.Fatalf("stack services %+v", svcs)
	}
	reviewed := p.Items[:2]
	e.addContainer("web3", nil) // eligible after the review

	// A reviewed digest that is no longer offered: nothing starts.
	changed := append([]planItem(nil), reviewed...)
	changed[1].Digest = b2uD1
	rec := s.do(e.h, "POST", "/api/hosts/local/updates/all", confirmBody(changed))
	var answer struct{ Error, Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &answer)
	if rec.Code != 409 || answer.Code != "plan-changed" || answer.Error != planChangedMessage {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// A reviewed item that is gone: the same.
	gone := append(append([]planItem(nil), reviewed...), planItem{Kind: updates.JobContainer, Target: "nope", Digest: b2uD2})
	b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/updates/all", confirmBody(gone)), 409, planChangedMessage)
	if jobs, err := e.jobs.HostJobs(context.Background(), "local", 10); err != nil || len(jobs) != 0 {
		t.Fatalf("a refused confirmation left jobs %+v %v", jobs, err)
	}

	// The reviewed items: only those run (the host is free again).
	id := b2uJobID(t, s.do(e.h, "POST", "/api/hosts/local/updates/all", confirmBody(reviewed)))
	j := b2uWait(t, e.h, s, id)
	if j.Status != updates.JobDone || len(j.Items) != 2 || j.Items[0].Target != "web1" || j.Items[1].Target != "web2" {
		t.Fatalf("job %+v", j)
	}
	for _, it := range j.Items {
		if it.Digest != b2uD2 || it.PreviousImage != b2uO || it.NewImage != b2uN {
			t.Fatalf("item %+v", it)
		}
	}
	for name, want := range map[string]string{"web1": b2uN, "web2": b2uN, "web3": b2uO, "blog-web-1": b2uO} {
		c, ok := e.fake.Container(name)
		if !ok || c.ImageID != want {
			t.Errorf("%s runs %s, want %s", name, c.ImageID, want)
		}
	}
}

func TestUpdateAllBodyRefused(t *testing.T) {
	e := b2uNewEnv(t, "")
	s := e.session()
	long := make([]planItem, 501)
	for i := range long {
		long[i] = planItem{Kind: updates.JobContainer, Target: fmt.Sprintf("c%d", i), Digest: b2uD2}
	}
	for _, tc := range []struct{ body, msg string }{
		{`{"items":[]}`, "choose at least one"},
		{`{"items":[{"kind":"image","target":"web","digest":"` + b2uD2 + `"}]}`, "kind must be"},
		{`{"items":[{"kind":"container","target":"../x","digest":"` + b2uD2 + `"}]}`, "invalid container name"},
		{`{"items":[{"kind":"stack","target":"Bad","digest":"` + b2uD2 + `"}]}`, "invalid stack name"},
		{`{"items":[{"kind":"container","target":"web","digest":"latest"}]}`, "invalid digest"},
		{`{"items":[{"kind":"stack","target":"blog","digest":"` + b2uD2 + `,x"}]}`, "invalid digest"},
		{`{"other":1}`, "invalid request body"},
		{confirmBody(long), "at most 500"},
	} {
		b2uWant(t, s.do(e.h, "POST", "/api/hosts/local/updates/all", tc.body), 400, tc.msg)
	}
}

// TestAutoUpdateLimitAfterSelection: automatic updates count only the
// chosen items against the 500-item limit; a chosen set over it starts a
// job that fails with the reason in the host's history (review finding 5).
func TestAutoUpdateLimitAfterSelection(t *testing.T) {
	e := b2uNewEnv(t, "")
	e.offerUpdate()
	for i := range 501 {
		e.addContainer(fmt.Sprintf("w%03d", i), nil)
	}
	srv := e.srv()
	ctx := context.Background()

	if err := e.st.SetAuto(ctx, "local", store.AutoContainer, "w007", 0); err != nil {
		t.Fatal(err)
	}
	srv.runAutoUpdates("local")
	j := e.lastJob(t)
	if j.Status != updates.JobDone || len(j.Items) != 1 || j.Items[0].Target != "w007" {
		t.Fatalf("job %s %q items %+v", j.Status, j.Error, j.Items)
	}

	for i := range 501 {
		if err := e.st.SetAuto(ctx, "local", store.AutoContainer, fmt.Sprintf("w%03d", i), 0); err != nil {
			t.Fatal(err)
		}
	}
	e.addContainer("w501", nil) // w007 is current now: 501 due again
	if err := e.st.SetAuto(ctx, "local", store.AutoContainer, "w501", 0); err != nil {
		t.Fatal(err)
	}
	srv.runAutoUpdates("local")
	j = e.lastJob(t)
	if j.Status != updates.JobFailed || j.Error != "501 items to update: at most 500 at a time" {
		t.Fatalf("job %s %q", j.Status, j.Error)
	}
}

// lastJob waits for the host's newest job to end and returns it.
func (e *b2uEnv) lastJob(t *testing.T) updates.Job {
	t.Helper()
	jobs, err := e.jobs.HostJobs(context.Background(), "local", 1)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs %+v %v", jobs, err)
	}
	return b2uWait(t, e.h, e.session(), jobs[0].ID)
}
