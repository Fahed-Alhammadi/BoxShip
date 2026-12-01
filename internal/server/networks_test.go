package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
)

// netvolReq sends a request with a JSON body, session and CSRF token.
func netvolReq(e *env, method, path, body string) *httptest.ResponseRecorder {
	return do(e.h, method, path, body, map[string]string{csrfHeader: e.csrf, "Content-Type": "application/json"}, e.cookie)
}

func wantField(t *testing.T, rec *httptest.ResponseRecorder, field string) {
	t.Helper()
	if rec.Code != 400 {
		t.Fatalf("code %d, want 400, body %s", rec.Code, rec.Body)
	}
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || m["field"] != field {
		t.Fatalf("body %s, want field %q", rec.Body, field)
	}
}

func hasCall(f *dockertest.FakeAPI, prefix string) bool {
	for _, c := range f.Recorded() {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func networkEnv(t *testing.T) (*env, string) {
	t.Helper()
	var webID string
	e := newEnv(t, func(f *dockertest.FakeAPI) {
		f.AddDefaultNetworks()
		webID = f.AddContainer(dockertest.Container{Name: "web"})
		f.AddNetwork(dockertest.Network{Name: "app", Subnets: []docker.IPAMConfig{{Subnet: "10.5.0.0/24", Gateway: "10.5.0.1"}}, Containers: []string{webID}})
	})
	return e, webID
}

func TestListNetworks(t *testing.T) {
	e, _ := networkEnv(t)
	rec := e.req("GET", "/api/hosts/local/networks")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var list []docker.NetworkSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	got := map[string]docker.NetworkSummary{}
	for _, n := range list {
		got[n.Name] = n
	}
	if len(list) != 4 || !got["bridge"].Predefined || !got["host"].Predefined || !got["none"].Predefined || got["app"].Predefined {
		t.Fatalf("list %+v", list)
	}
	if got["app"].Containers != 1 || got["app"].Subnets[0].Subnet != "10.5.0.0/24" {
		t.Fatalf("app %+v", got["app"])
	}
	if !strings.Contains(rec.Body.String(), `"predefined":true`) || !strings.Contains(rec.Body.String(), `"enableIPv6":false`) {
		t.Fatalf("json %s", rec.Body)
	}
}

func TestInspectNetwork(t *testing.T) {
	e, webID := networkEnv(t)
	rec := e.req("GET", "/api/hosts/local/networks/app")
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var d struct {
		Name      string                   `json:"name"`
		Endpoints []docker.NetworkEndpoint `json:"endpoints"`
		Raw       map[string]any           `json:"raw"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.Name != "app" || len(d.Endpoints) != 1 || d.Endpoints[0].ID != webID || d.Endpoints[0].Name != "web" || d.Raw["Name"] != "app" {
		t.Fatalf("detail %+v", d)
	}
	wantError(t, e.req("GET", "/api/hosts/local/networks/nope"), 404, "network not found")
	wantError(t, e.req("GET", "/api/hosts/local/networks/-bad"), 400, "invalid network id")
}

func TestCreateNetworkValidation(t *testing.T) {
	cases := []struct{ name, body, field string }{
		{"bad name", `{"name":"-x"}`, "name"},
		{"empty name", `{"name":""}`, "name"},
		{"bad driver", `{"name":"n","driver":"overlay"}`, "driver"},
		{"bad subnet", `{"name":"n","ipam":[{"subnet":"10.0.0.0/33"}]}`, "ipam[0].subnet"},
		{"host bits", `{"name":"n","ipam":[{"subnet":"10.0.0.1/24"}]}`, "ipam[0].subnet"},
		{"gateway outside", `{"name":"n","ipam":[{"subnet":"10.0.0.0/24","gateway":"10.0.1.1"}]}`, "ipam[0].gateway"},
		{"range outside", `{"name":"n","ipam":[{"subnet":"10.0.0.0/24","ipRange":"10.0.0.0/16"}]}`, "ipam[0].ipRange"},
		{"too many pools", `{"name":"n","ipam":[{"subnet":"10.0.0.0/24"},{"subnet":"10.0.1.0/24"},{"subnet":"10.0.2.0/24"},{"subnet":"10.0.3.0/24"},{"subnet":"10.0.4.0/24"}]}`, "ipam"},
		{"ipv6 off", `{"name":"n","ipam":[{"subnet":"fd00::/64"}]}`, "ipam[0].subnet"},
		{"macvlan without parent", `{"name":"n","driver":"macvlan"}`, "options.parent"},
		{"ipvlan without parent", `{"name":"n","driver":"ipvlan","options":{"x":"y"}}`, "options.parent"},
		{"bad label", `{"name":"n","labels":{"a=b":"c"}}`, "labels.a=b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, _ := networkEnv(t)
			wantField(t, netvolReq(e, "POST", "/api/hosts/local/networks", c.body), c.field)
			if hasCall(e.fake, "network-create") {
				t.Fatal("engine called")
			}
		})
	}
	e, _ := networkEnv(t)
	wantError(t, netvolReq(e, "POST", "/api/hosts/local/networks", `{"name":"n","bogus":1}`), 400, `invalid request body: json: unknown field "bogus"`)
}

func TestCreateNetwork201(t *testing.T) {
	e, _ := networkEnv(t)
	rec := netvolReq(e, "POST", "/api/hosts/local/networks",
		`{"name":"lan","driver":"macvlan","enableIPv6":true,"ipam":[{"subnet":"192.168.1.0/24","gateway":"192.168.1.1","ipRange":"192.168.1.128/25"},{"subnet":"fd00::/64"}],"options":{"parent":"eth0"},"labels":{"team":"a"}}`)
	if rec.Code != 201 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		ID       string   `json:"id"`
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.ID == "" || resp.Warnings == nil {
		t.Fatalf("body %s", rec.Body)
	}
	n, ok := e.fake.Network("lan")
	if !ok || n.Driver != "macvlan" || len(n.Subnets) != 2 || n.Options["parent"] != "eth0" || !n.EnableIPv6 {
		t.Fatalf("network %+v", n)
	}
	// default driver is bridge
	if rec := netvolReq(e, "POST", "/api/hosts/local/networks", `{"name":"plain"}`); rec.Code != 201 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if n, _ := e.fake.Network("plain"); n.Driver != "bridge" {
		t.Fatalf("driver %q", n.Driver)
	}
	// name in use: engine conflict
	if rec := netvolReq(e, "POST", "/api/hosts/local/networks", `{"name":"plain"}`); rec.Code != 409 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestRemovePredefined409(t *testing.T) {
	e, _ := networkEnv(t)
	for _, name := range []string{"bridge", "host", "none"} {
		wantError(t, e.req("DELETE", "/api/hosts/local/networks/"+name), 409, "built-in networks cannot be removed")
	}
	// by ID too
	n, _ := e.fake.Network("bridge")
	wantError(t, e.req("DELETE", "/api/hosts/local/networks/"+n.ID[:12]), 409, "built-in networks cannot be removed")
	if hasCall(e.fake, "network-remove") {
		t.Fatal("engine asked to remove a built-in network")
	}
}

func TestRemoveNetwork(t *testing.T) {
	e, _ := networkEnv(t)
	e.fake.AddNetwork(dockertest.Network{Name: "spare"})
	if rec := e.req("DELETE", "/api/hosts/local/networks/spare"); rec.Code != 204 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.fake.Network("spare"); ok {
		t.Fatal("not removed")
	}
	wantError(t, e.req("DELETE", "/api/hosts/local/networks/spare"), 404, "network not found")
}

func TestNetworkInUse409(t *testing.T) {
	e, _ := networkEnv(t)
	rec := e.req("DELETE", "/api/hosts/local/networks/app")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "active endpoints") {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
}

func TestConnectDisconnect(t *testing.T) {
	e, webID := networkEnv(t)
	other := e.fake.AddContainer(dockertest.Container{Name: "db"})
	rec := netvolReq(e, "POST", "/api/hosts/local/networks/app/connect", `{"container":"db","aliases":["database"],"ipv4":"10.5.0.20"}`)
	if rec.Code != 204 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	cs := e.fake.Connects()
	if len(cs) != 1 || cs[0].Network != "app" || cs[0].Container != "db" || cs[0].IPv4 != "10.5.0.20" || cs[0].Aliases[0] != "database" {
		t.Fatalf("connects %+v", cs)
	}
	if n, _ := e.fake.Network("app"); len(n.Containers) != 2 || n.Containers[1] != other {
		t.Fatalf("members %v", n.Containers)
	}
	rec = netvolReq(e, "POST", "/api/hosts/local/networks/app/disconnect", `{"container":"web","force":true}`)
	if rec.Code != 204 {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if !hasCall(e.fake, "disconnect app web force=true") {
		t.Fatalf("calls %v", e.fake.Recorded())
	}
	if n, _ := e.fake.Network("app"); len(n.Containers) != 1 || n.Containers[0] == webID {
		t.Fatalf("members %v", n.Containers)
	}
	wantField(t, netvolReq(e, "POST", "/api/hosts/local/networks/app/connect", `{"container":"../x"}`), "container")
	wantField(t, netvolReq(e, "POST", "/api/hosts/local/networks/app/connect", `{"container":"db","aliases":["bad alias"]}`), "aliases[0]")
	wantField(t, netvolReq(e, "POST", "/api/hosts/local/networks/app/disconnect", `{"container":""}`), "container")
	// unknown container: engine 404
	if rec := netvolReq(e, "POST", "/api/hosts/local/networks/app/connect", `{"container":"ghost"}`); rec.Code != 404 {
		t.Fatalf("code %d", rec.Code)
	}
}

func TestConnectIPOutsideSubnet400(t *testing.T) {
	e, _ := networkEnv(t)
	e.fake.AddContainer(dockertest.Container{Name: "db"})
	for body, field := range map[string]string{
		`{"container":"db","ipv4":"10.6.0.2"}`:  "ipv4",
		`{"container":"db","ipv4":"fd00::2"}`:   "ipv4",
		`{"container":"db","ipv4":"nonsense"}`:  "ipv4",
		`{"container":"db","ipv6":"10.5.0.3"}`:  "ipv6",
		`{"container":"db","ipv6":"fd00::99"}`:  "ipv6",
		`{"container":"db","ipv4":"10.5.0.3x"}`: "ipv4",
	} {
		wantField(t, netvolReq(e, "POST", "/api/hosts/local/networks/app/connect", body), field)
	}
	if len(e.fake.Connects()) != 0 {
		t.Fatal("engine called")
	}
}

func TestDisconnectSelf409(t *testing.T) {
	e := newEnvSelf(t, func(f *dockertest.FakeAPI) {
		f.AddContainer(dockertest.Container{ID: testSelfID, Name: "boxship"})
		f.AddContainer(dockertest.Container{Name: "web"})
		f.AddNetwork(dockertest.Network{Name: "app", Subnets: []docker.IPAMConfig{{Subnet: "10.5.0.0/24"}}, Containers: []string{testSelfID}})
	}, testSelfID)
	for _, ref := range []string{testSelfID, testSelfID[:12], "boxship"} {
		wantError(t, netvolReq(e, "POST", "/api/hosts/local/networks/app/disconnect", `{"container":"`+ref+`"}`), 409, "this is BoxShip's own container")
	}
	if hasCall(e.fake, "disconnect ") {
		t.Fatal("engine asked to disconnect BoxShip")
	}
	// connecting it is fine, and other containers can still be disconnected
	if rec := netvolReq(e, "POST", "/api/hosts/local/networks/bridge/connect", `{"container":"boxship"}`); rec.Code != 204 {
		t.Fatalf("connect self: code %d %s", rec.Code, rec.Body)
	}
	if rec := netvolReq(e, "POST", "/api/hosts/local/networks/app/disconnect", `{"container":"web"}`); rec.Code != 204 {
		t.Fatalf("disconnect web: code %d %s", rec.Code, rec.Body)
	}
}

func TestPruneNetworks(t *testing.T) {
	e, _ := networkEnv(t)
	e.fake.AddNetwork(dockertest.Network{Name: "unused"})
	rec := netvolReq(e, "POST", "/api/hosts/local/networks/prune", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"deleted":["unused"],"spaceReclaimed":0}` {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
	if _, ok := e.fake.Network("app"); !ok {
		t.Fatal("network in use pruned")
	}
	if _, ok := e.fake.Network("bridge"); !ok {
		t.Fatal("built-in network pruned")
	}
}

func TestNetworkRoutesNeedCSRF(t *testing.T) {
	e, _ := networkEnv(t)
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/hosts/local/networks"},
		{"DELETE", "/api/hosts/local/networks/app"},
		{"POST", "/api/hosts/local/networks/app/connect"},
		{"POST", "/api/hosts/local/networks/app/disconnect"},
		{"POST", "/api/hosts/local/networks/prune"},
	} {
		rec := do(e.h, c.method, c.path, `{}`, nil, e.cookie)
		if rec.Code != 403 {
			t.Errorf("%s %s: code %d", c.method, c.path, rec.Code)
		}
	}
}

func TestOverviewCountsNetworksAndVolumes(t *testing.T) {
	e, _ := networkEnv(t)
	e.fake.AddVolume(dockertest.Volume{Name: "data"})
	rec := e.req("GET", "/api/hosts/local/overview")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"networks":4,"volumes":1`) {
		t.Fatalf("code %d %s", rec.Code, rec.Body)
	}
}
