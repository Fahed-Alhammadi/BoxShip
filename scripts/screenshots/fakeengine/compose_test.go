package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

type rig struct {
	t   *testing.T
	e   *Engine
	srv *httptest.Server
	evs chan string
}

// newRig serves the atlas profile and reads its event stream as BoxShip does.
func newRig(t *testing.T) *rig {
	t.Helper()
	e := atlas(t.TempDir(), "l.sock")
	g := &rig{t: t, e: e, srv: httptest.NewServer(e.routes()), evs: make(chan string, 1000)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); g.srv.Close() })
	req, _ := http.NewRequestWithContext(ctx, "GET", g.srv.URL+"/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer resp.Body.Close()
		dec := json.NewDecoder(resp.Body)
		for {
			var m struct {
				Type, Action string
				Actor        struct {
					ID         string
					Attributes map[string]string
				}
			}
			if dec.Decode(&m) != nil {
				return
			}
			if m.Actor.ID == "" && m.Action != "prune" {
				t.Errorf("%s %s without an ID", m.Type, m.Action)
			}
			g.evs <- m.Type + " " + m.Action
		}
	}()
	return g
}

func (g *rig) call(method, path, body string) (int, string) {
	g.t.Helper()
	req, _ := http.NewRequest(method, g.srv.URL+path, strings.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		g.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// expect reads events until each of want came, in this order.
func (g *rig) expect(want ...string) {
	g.t.Helper()
	timeout := time.After(5 * time.Second)
	var got []string
	for len(want) > 0 {
		select {
		case ev := <-g.evs:
			got = append(got, ev)
			if ev == want[0] {
				want = want[1:]
			}
		case <-timeout:
			g.t.Fatalf("no %q event; got %q", want[0], got)
		}
	}
}

func (g *rig) ctr(name string) *Ctr {
	g.e.mu.Lock()
	defer g.e.mu.Unlock()
	return g.e.findCtr(name)
}

func TestEveryChangeSendsItsEvents(t *testing.T) {
	g := newRig(t)
	for _, step := range []struct {
		method, path, body string
		code               int
		want               []string
	}{
		{"POST", "/containers/grafana/stop", "", 204, []string{"container kill", "network disconnect", "volume unmount", "container die", "container stop"}},
		{"POST", "/containers/grafana/start", "", 204, []string{"network connect", "volume mount", "container start"}},
		{"POST", "/containers/grafana/restart", "", 204, []string{"container kill", "container die", "container stop", "container start", "container restart"}},
		{"POST", "/containers/grafana/pause", "", 204, []string{"container pause"}},
		{"POST", "/containers/grafana/unpause", "", 204, []string{"container unpause"}},
		{"POST", "/containers/grafana/kill?signal=SIGKILL", "", 204, []string{"container kill", "container die"}},
		{"POST", "/containers/grafana/rename?name=graf", "", 204, []string{"container rename"}},
		{"POST", "/containers/graf/update", `{"Memory": 1048576}`, 200, []string{"container update"}},
		{"DELETE", "/containers/graf", "", 204, []string{"container destroy"}},
		{"POST", "/images/create?fromImage=busybox&tag=1.37", "", 200, []string{"image pull"}},
		{"POST", "/images/create?fromImage=busybox&tag=1.37", "", 200, []string{"image pull"}},
		{"POST", "/images/busybox:1.37/tag?repo=mine&tag=1", "", 201, []string{"image tag"}},
		{"DELETE", "/images/mine:1", "", 200, []string{"image untag"}},
		{"DELETE", "/images/busybox:1.37", "", 200, []string{"image untag", "image delete"}},
		{"POST", "/build?t=mine:2", "", 200, []string{"image tag"}},
		{"POST", "/networks/create", `{"Name":"lab"}`, 201, []string{"network create"}},
		{"POST", "/networks/lab/connect", `{"Container":"prometheus"}`, 200, []string{"network connect"}},
		{"DELETE", "/networks/lab", "", 403, nil},
		{"POST", "/networks/lab/disconnect", `{"Container":"prometheus"}`, 200, []string{"network disconnect"}},
		{"DELETE", "/networks/lab", "", 204, []string{"network destroy"}},
		{"POST", "/volumes/create", `{"Name":"lab"}`, 201, []string{"volume create"}},
		{"DELETE", "/volumes/lab", "", 204, []string{"volume destroy"}},
		{"POST", "/containers/prune", "", 200, []string{"container destroy", "container prune"}},
		{"POST", "/images/prune", "", 200, []string{"image delete", "image prune"}},
		{"POST", "/volumes/prune", "", 200, []string{"volume destroy", "volume prune"}},
	} {
		code, body := g.call(step.method, step.path, step.body)
		if code != step.code {
			t.Fatalf("%s %s: %d %s", step.method, step.path, code, body)
		}
		g.expect(step.want...)
	}
}

const blog = `# a comment
services:
  web:
    image: nginx:1.27-alpine
    ports: ["${PORT:-8088}:80"]
    environment:
      - "TITLE=a # b"
    volumes:
      - pages:/usr/share/nginx/html:ro
      - ./conf:/etc/nginx/conf.d
  cache:
    image: "valkey/valkey:8"   # not on the host yet
    container_name: blog-cache
    healthcheck:
      test: ["CMD", "valkey-cli", "ping"]
volumes:
  pages:
`

func TestComposeUpAndDown(t *testing.T) {
	g := newRig(t)
	up := "/_rig/compose/up?project=blog&dir=/stacks/blog&args=--detach+--remove-orphans"
	must := func(path, body string) string {
		t.Helper()
		_, out := g.call("POST", path, body)
		if !strings.HasSuffix(out, "__exit 0\n") {
			t.Fatalf("%s: %s", path, out)
		}
		return out
	}
	must(up, "PORT=9099"+envEnd+blog)
	g.expect("image pull", "network create", "volume create", "container create", "container start", "container create", "container start", "container health_status: healthy")
	web := g.ctr("blog-web-1")
	if web == nil || web.State != "running" || g.ctr("blog-cache") == nil {
		t.Fatal("the stack's containers do not run")
	}
	if p := fmt.Sprint(web.HostConfig["PortBindings"]); !strings.Contains(p, "9099") {
		t.Errorf("ports %s", p)
	}
	if !slices.Contains(anyStrings(web.Config["Env"]), "TITLE=a # b") {
		t.Errorf("env %v", web.Config["Env"])
	}
	if len(web.Mounts) != 2 || web.Mounts[0].Name != "blog_pages" || web.Mounts[0].RW || web.Mounts[1].Source != "/stacks/blog/conf" {
		t.Errorf("mounts %+v", web.Mounts)
	}

	// Nothing changed: nothing happens.
	if out := must(up, "PORT=9099"+envEnd+blog); strings.Contains(out, "Started") {
		t.Errorf("an unchanged stack was started again: %s", out)
	}
	// Another port: only web is made anew, under the same name.
	cache := g.ctr("blog-cache").ID
	must(up, "PORT=9100"+envEnd+blog)
	g.expect("container create", "container die", "container destroy", "container rename", "container start")
	if n := g.ctr("blog-web-1"); n == nil || n.ID == web.ID || g.ctr("blog-cache").ID != cache {
		t.Error("the wrong containers were recreated")
	}

	must("/_rig/compose/stop?project=blog", "")
	g.expect("container stop", "container stop")
	must("/_rig/compose/start?project=blog", "")
	g.expect("container start", "container start")
	must("/_rig/compose/down?project=blog&args=--volumes", "")
	g.expect("container destroy", "container destroy", "volume destroy", "network destroy")
	if g.ctr("blog-web-1") != nil {
		t.Error("down left a container")
	}
}

func TestProfileStackAppearsWithItsDeploy(t *testing.T) {
	g := newRig(t)
	if g.ctr("wiki-wiki-1") != nil {
		t.Fatal("wiki is there before its deploy")
	}
	_, out := g.call("POST", "/_rig/compose/up?project=wiki&dir=/s/wiki", "services:\n  wiki:\n    image: ghcr.io/requarks/wiki:2.5\n")
	if !strings.HasSuffix(out, "__exit 0\n") {
		t.Fatal(out)
	}
	g.expect("image pull", "network create", "container create", "network connect", "container start")
	if c := g.ctr("wiki-wiki-1"); c == nil || time.Since(c.StartedAt) > time.Minute {
		t.Error("wiki does not run since now")
	}
}

// The ambient tick must not look like a change.
func TestTickIsHarmless(t *testing.T) {
	g := newRig(t)
	g.e.mu.Lock()
	n := len(g.e.evts)
	for range 50 {
		g.e.probe(g.e.ctrs[0])
	}
	defer g.e.mu.Unlock()
	for _, ev := range g.e.evts[n:] {
		if !strings.HasPrefix(ev.Action, "exec_") && ev.Action != "health_status: running" {
			t.Fatalf("the tick sent %s %s", ev.Type, ev.Action)
		}
	}
}

func TestEventFilter(t *testing.T) {
	g := newRig(t)
	resp, err := http.Get(g.srv.URL + `/events?filters={"type":{"container":true},"event":{"die":true,"health_status":true}}`)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	g.call("POST", "/containers/vaultwarden/stop", "")
	line, _ := bufio.NewReader(resp.Body).ReadString('\n')
	if !strings.Contains(line, `"Action":"die"`) {
		t.Errorf("first event with a filter: %s", line)
	}
}
