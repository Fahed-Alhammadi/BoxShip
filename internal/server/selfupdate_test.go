package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/selfupdate"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// m6b3SelfEnv is the access environment with the BoxShip update parts
// wired (local host not in a container, one agent host "nas").
func m6b3SelfEnv(t *testing.T) (*accessEnv, *updates.Jobs) {
	t.Helper()
	var jobs *updates.Jobs
	e := newAccessEnv(t, func(d *Deps) {
		jobs = updates.NewJobs(updates.JobsConfig{Store: d.Store, Logger: d.Logger})
		d.Jobs = jobs
		d.SelfUpdate = selfupdate.New(selfupdate.Config{
			Store: d.Store, Hosts: d.Hosts, Jobs: jobs, Logger: d.Logger, DataDir: t.TempDir(),
			DockerHost: "unix:///var/run/docker.sock", Version: "1.0.0",
		})
	})
	return e, jobs
}

func m6b3WaitJob(t *testing.T, jobs *updates.Jobs, id string) updates.Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if j, err := jobs.Get(context.Background(), id); err == nil && j.Status.Final() {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("job %s did not end", id)
	return updates.Job{}
}

func TestSystemUpdateStatusAPI(t *testing.T) {
	e, _ := m6b3SelfEnv(t)
	rec := e.admin.do(e.h, "GET", "/api/system/update", "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var st selfupdate.SystemUpdate
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Supported || !strings.Contains(st.Reason, "does not run in a container") || st.Current.Version != "1.0.0" {
		t.Fatalf("status %+v", st)
	}
	if len(st.Agents) != 1 || st.Agents[0].HostID != remoteID || st.Agents[0].Name != "nas" || st.Agents[0].CanUpdate ||
		st.Agents[0].Reason == "" {
		t.Fatalf("agents %+v", st.Agents)
	}
	// Admins only.
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/system/update"}, {"POST", "/api/system/update/check"}, {"POST", "/api/system/update"},
		{"POST", "/api/hosts/" + remoteID + "/agent/update"}, {"POST", "/api/agents/update"},
	} {
		if rec := e.bob.do(e.h, c.method, c.path, `{}`); rec.Code != 403 {
			t.Errorf("bob %s %s: %d", c.method, c.path, rec.Code)
		}
	}
}

func TestSystemUpdateCheckAPI(t *testing.T) {
	e, _ := m6b3SelfEnv(t)
	// The reply waits for the check; here it has no answer (not in a container).
	rec := e.admin.do(e.h, "POST", "/api/system/update/check", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"failed"`) || !strings.Contains(rec.Body.String(), `"error":"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "POST", "/api/system/update/check", `{"x":1}`); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
}

func TestSystemUpdateAPIValidation(t *testing.T) {
	e, jobs := m6b3SelfEnv(t)
	digest := "sha256:" + strings.Repeat("1", 64)
	cases := []struct {
		body string
		code int
	}{
		{``, 400},
		{`{}`, 400},
		{`{"digest":"sha256:ABC"}`, 400},
		{`{"digest":"` + digest + `","force":true}`, 400},
		{`{"digest":"` + digest + `"} {}`, 400},
		{`{"digest":"` + digest + `","backup":"no"}`, 400},
		{`{"digest":"` + digest + `"}`, 409}, // not supported here (not in a container)
		{`{"digest":"` + digest + `","backup":false}`, 409},
	}
	for _, c := range cases {
		if rec := e.admin.do(e.h, "POST", "/api/system/update", c.body); rec.Code != c.code {
			t.Errorf("%q: %d %s, want %d", c.body, rec.Code, rec.Body, c.code)
		}
	}
	if j, ok := jobs.Running(hosts.LocalID); ok {
		t.Fatalf("a job started: %+v", j)
	}
}

func TestAgentUpdateAPI(t *testing.T) {
	e, jobs := m6b3SelfEnv(t)
	// The local host has no agent.
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/agent/update", ""); rec.Code != 400 {
		t.Fatalf("local: %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"digest":"nope"}`, `{"other":1}`} {
		if rec := e.admin.do(e.h, "POST", "/api/hosts/"+remoteID+"/agent/update", body); rec.Code != 400 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := e.admin.do(e.h, "POST", "/api/hosts/zzzzzzzzzzzz/agent/update", ""); rec.Code != 404 {
		t.Fatalf("unknown host: %d", rec.Code)
	}
	rec := e.admin.do(e.h, "POST", "/api/hosts/"+remoteID+"/agent/update", "")
	if rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var resp struct {
		JobID string `json:"jobId"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	// The test agent runs no BoxShip image: the job fails with the
	// reason, and nothing was pulled or created there.
	j := m6b3WaitJob(t, jobs, resp.JobID)
	if j.Kind != updates.JobAgent || j.HostID != remoteID || j.Status != updates.JobFailed || !strings.Contains(j.Error, "cannot be updated") {
		t.Fatalf("job %+v", j)
	}

	// Update all agents: a global job; while it holds the lock, others are
	// refused.
	hold, err := jobs.Start(context.Background(), updates.JobServer, hosts.LocalID, "boxship", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/agents/update", "/api/hosts/" + remoteID + "/agent/update"} {
		if rec := e.admin.do(e.h, "POST", path, ""); rec.Code != 409 {
			t.Fatalf("%s while busy: %d %s", path, rec.Code, rec.Body)
		}
	}
	hold.Finish(updates.JobDone, nil)
	rec = e.admin.do(e.h, "POST", "/api/agents/update", "")
	if rec.Code != 202 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	j = m6b3WaitJob(t, jobs, resp.JobID)
	if j.Kind != updates.JobAgentsAll || j.Status != updates.JobDone || len(j.Items) != 1 || j.Items[0].Status != updates.JobSkipped {
		t.Fatalf("job %+v", j)
	}
}

func TestSelfUpdateRoutesWithoutDeps(t *testing.T) {
	e := newAccessEnv(t, nil)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/system/update"}, {"POST", "/api/system/update/check"},
		{"POST", "/api/system/update"}, {"POST", "/api/hosts/" + remoteID + "/agent/update"}, {"POST", "/api/agents/update"},
		{"GET", "/api/system/backups"}, {"GET", "/api/system/backups/backup-a.db"}, {"DELETE", "/api/system/backups/backup-a.db"},
	} {
		if rec := e.admin.do(e.h, c.method, c.path, `{}`); rec.Code != 503 {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}
