package stacks

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// b1Tunnel serves h as the agent API over an in-process tunnel and returns
// the server side's runner for it.
func b1Tunnel(t *testing.T, h http.Handler) Runner {
	t.Helper()
	handle, shutdown := tunnel.ServeHTTP(h)
	t.Cleanup(func() { _ = shutdown(context.Background()) })
	p := tunnel.NewPair(t, tunnel.PairOptions{Handlers: map[tunnel.Kind]func(net.Conn){tunnel.KindAgent: handle}})
	return NewRemote(p.Server.AgentHTTP())
}

// b1Direct is a remote runner talking to an httptest server running h.
func b1Direct(t *testing.T, h http.Handler) (Runner, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	c := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	}}}
	return NewRemote(c), srv
}

// b1Stub is a Runner with scripted answers.
type b1Stub struct {
	info   func() (Info, error)
	deploy func(ctx context.Context, name string, r DeployRequest, out LineWriter) error
	act    func(ctx context.Context, name string, r ActRequest, out LineWriter) error
	remove func(name string) ([]string, error)
}

func (s b1Stub) Info(context.Context) (Info, error) { return s.info() }
func (s b1Stub) Deploy(ctx context.Context, n string, r DeployRequest, out LineWriter) error {
	return s.deploy(ctx, n, r, out)
}
func (s b1Stub) Act(ctx context.Context, n string, r ActRequest, out LineWriter) error {
	return s.act(ctx, n, r, out)
}
func (s b1Stub) RemoveFiles(_ context.Context, n string) ([]string, error) { return s.remove(n) }

func TestRemoteRoundTripOverTunnel(t *testing.T) {
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Lines: []string{"one", "two", "three"}}})
	r := b1Tunnel(t, Handler(e.r))
	ctx := context.Background()

	in, err := r.Info(ctx)
	if err != nil || !in.Enabled || in.ComposeVersion != "2.40.3" || in.Dir != e.stacks {
		t.Fatalf("info %+v %v", in, err)
	}
	var out b1Lines
	req := DeployRequest{Compose: "services: {}\n", Env: "A=b c\n", Auths: Auths{"registry.example.com:5000": {Username: "u", Password: "p:w\"d"}}, Timeout: time.Minute}
	if err := r.Deploy(ctx, "web", req, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.texts(); !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Errorf("lines %q", got)
	}
	calls := e.opCalls()
	if len(calls) != 1 || calls[0].Files[ComposeFile] != req.Compose || calls[0].Files[EnvFile] != req.Env {
		t.Fatalf("calls %+v", calls)
	}
	if !strings.Contains(calls[0].DockerConfig, `"registry.example.com:5000":{"auth":"`+base64.StdEncoding.EncodeToString([]byte(`u:p:w"d`))+`"}`) {
		t.Errorf("auths did not arrive intact: %s", calls[0].DockerConfig)
	}
	// The next operation carries no logins.
	if err := r.Act(ctx, "web", ActRequest{Action: ActRestart}, Discard); err != nil {
		t.Fatal(err)
	}
	calls = e.opCalls()
	if last := calls[len(calls)-1]; last.Sub != "restart" || last.DockerConfig != `{"auths":{}}` {
		t.Errorf("restart %+v", last)
	}
	// A failure arrives as the operation's error.
	e.script(t, map[string]FakeStep{"stop": {Stderr: []string{"no such service"}, Exit: 1}})
	if err := r.Act(ctx, "web", ActRequest{Action: ActStop}, Discard); err == nil || !strings.Contains(err.Error(), "no such service") {
		t.Errorf("stop: %v", err)
	}
	kept, err := r.RemoveFiles(ctx, "web")
	if err != nil || kept != nil {
		t.Errorf("remove %v %v", kept, err)
	}
	e.assertNoConfigLeft(t)
}

func TestRemoteCancelStopsAgentProcess(t *testing.T) {
	e := b1NewEnv(t, nil)
	e.script(t, map[string]FakeStep{"up": {Sleep: time.Hour}})
	r := b1Tunnel(t, Handler(e.r))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- r.Deploy(ctx, "web", DeployRequest{Compose: testCompose}, Discard) }()
	b1WaitCalls(t, e, "up", 1)
	pid := e.opCalls()[0].PID
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatal("compose kept running on the agent")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The stack's lock is released once the agent side ends.
	deadline = time.Now().Add(10 * time.Second)
	for {
		err := r.Act(context.Background(), "web", ActRequest{Action: ActStop}, Discard)
		if err == nil {
			break
		}
		if !errors.Is(err, ErrBusy) || time.Now().After(deadline) {
			t.Fatalf("after cancel: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.assertNoConfigLeft(t)
}

// An agent up to 1.21 runs compose with a temporary HOME: the server does
// not send it a stack that would end up there.
func TestRemoteOldAgentHome(t *testing.T) {
	deployed, stackHome := 0, false
	r := b1Tunnel(t, Handler(b1Stub{
		info: func() (Info, error) { return Info{Enabled: true, StackHome: stackHome}, nil },
		deploy: func(context.Context, string, DeployRequest, LineWriter) error {
			deployed++
			return nil
		},
	}))
	ctx := context.Background()
	home := DeployRequest{Compose: "services:\n  a:\n    image: x\n    volumes: ['~/a:/a']\n", Env: "HOME=/home/u\n"}
	if err := r.Deploy(ctx, "web", home, Discard); err == nil || !strings.Contains(err.Error(), "Update the agent") || deployed != 0 {
		t.Fatalf("old agent: %v, %d deploys", err, deployed)
	}
	if err := r.Deploy(ctx, "web", DeployRequest{Compose: testCompose}, Discard); err != nil || deployed != 1 {
		t.Fatalf("a stack without a home folder: %v", err)
	}
	stackHome = true
	if err := r.Deploy(ctx, "web", home, Discard); err != nil || deployed != 2 {
		t.Fatalf("new agent: %v", err)
	}
}

func TestRemoteOldAgent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agent/v1/info", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	r := b1Tunnel(t, mux)
	ctx := context.Background()
	if _, err := r.Info(ctx); !errors.Is(err, ErrNotSupported) {
		t.Errorf("info: %v", err)
	}
	if err := r.Deploy(ctx, "web", DeployRequest{}, Discard); !errors.Is(err, ErrNotSupported) {
		t.Errorf("deploy: %v", err)
	}
	if err := r.Act(ctx, "web", ActRequest{Action: ActStop}, Discard); !errors.Is(err, ErrNotSupported) {
		t.Errorf("act: %v", err)
	}
	if _, err := r.RemoveFiles(ctx, "web"); !errors.Is(err, ErrNotSupported) {
		t.Errorf("remove: %v", err)
	}
}

func TestRemoteRefusals(t *testing.T) {
	stub := b1Stub{
		info: func() (Info, error) { return Info{}, nil },
		deploy: func(context.Context, string, DeployRequest, LineWriter) error {
			return ErrBusy
		},
		act: func(context.Context, string, ActRequest, LineWriter) error {
			return &UnsupportedError{Reason: "add the mount line"}
		},
		remove: func(string) ([]string, error) { return []string{"/s/web/data"}, nil },
	}
	r, _ := b1Direct(t, Handler(stub))
	ctx := context.Background()
	if err := r.Deploy(ctx, "web", DeployRequest{}, Discard); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	err := r.Act(ctx, "web", ActRequest{Action: ActStart}, Discard)
	if !errors.Is(err, ErrUnavailable) || err.Error() != "add the mount line" {
		t.Errorf("unavailable: %v", err)
	}
	if kept, err := r.RemoveFiles(ctx, "web"); err != nil || !slices.Equal(kept, []string{"/s/web/data"}) {
		t.Errorf("remove %v %v", kept, err)
	}
	if err := r.Deploy(ctx, "../x", DeployRequest{}, Discard); !errors.Is(err, errBadName) {
		t.Errorf("bad name sent: %v", err)
	}
}

func TestRemoteStreamLost(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(200)
		_ = NDJSONWriter(w, func() { _ = http.NewResponseController(w).Flush() }).WriteLine(Output("pulling"))
		panic(http.ErrAbortHandler)
	})
	r, _ := b1Direct(t, h)
	var out b1Lines
	err := r.Deploy(context.Background(), "web", DeployRequest{}, &out)
	if err == nil || err.Error() != "connection to the agent was lost; the deploy may still be running on the host" {
		t.Fatalf("err %v", err)
	}
	if got := out.texts(); !slices.Equal(got, []string{"pulling"}) {
		t.Errorf("lines %q", got)
	}
}

func TestHandlerRequests(t *testing.T) {
	var gotDeploy DeployRequest
	stub := b1Stub{
		info: func() (Info, error) { return Info{Enabled: true, Dir: "/s"}, nil },
		deploy: func(_ context.Context, _ string, r DeployRequest, out LineWriter) error {
			gotDeploy = r
			_ = out.WriteLine(Output("x"))
			return nil
		},
		act:    func(context.Context, string, ActRequest, LineWriter) error { return errors.New("compose failed") },
		remove: func(string) ([]string, error) { return nil, nil },
	}
	srv := httptest.NewServer(Handler(stub))
	t.Cleanup(srv.Close)
	call := func(method, path, body string) (int, string, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}
	if st, _, b := call("GET", AgentPath, ""); st != 200 || !strings.Contains(b, `"enabled":true`) {
		t.Errorf("info %d %s", st, b)
	}
	st, ct, b := call("POST", AgentPath+"/web/deploy", `{"compose":"c","env":"","pull":true,"timeout":60000000000,"auths":{"ghcr.io":{"username":"u","password":"p"}}}`)
	if st != 200 || ct != "application/x-ndjson" || b != `{"type":"output","text":"x"}`+"\n"+`{"type":"done"}`+"\n" {
		t.Errorf("deploy %d %s %q", st, ct, b)
	}
	if !gotDeploy.Pull || gotDeploy.Timeout != time.Minute || gotDeploy.Auths["ghcr.io"].Password != "p" {
		t.Errorf("decoded %v", gotDeploy)
	}
	// Errors after the start end the stream with an error line.
	if st, _, b := call("POST", AgentPath+"/web/act", `{"action":"stop"}`); st != 200 || b != `{"type":"error","message":"compose failed"}`+"\n" {
		t.Errorf("act %d %q", st, b)
	}
	for _, c := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", AgentPath + "/web/deploy", `{"compose":"c","extra":1}`, 400},
		{"POST", AgentPath + "/web/deploy", `{"compose":"c"} {}`, 400},
		{"POST", AgentPath + "/web/deploy", `{"compose":"` + strings.Repeat("a", MaxAgentBody) + `"}`, 413},
		{"POST", AgentPath + "/web/act", `{"action":"kill"}`, 400},
		{"POST", AgentPath + "/Bad/deploy", `{}`, 404},
		{"POST", AgentPath + "/..%2fx/deploy", `{}`, 404},
		{"DELETE", AgentPath + "/" + strings.Repeat("a", 64) + "/files", ``, 404},
		{"GET", AgentPath + "/web/nothing", ``, 404},
	} {
		st, ct, b := call(c.method, c.path, c.body)
		var ae apiError
		if st != c.status || ct != "application/json" || json.Unmarshal([]byte(b), &ae) != nil || ae.Code == "" {
			t.Errorf("%s %s: %d %s %.100s", c.method, c.path, st, ct, b)
		}
	}
	if st, _, b := call("DELETE", AgentPath+"/web/files", ""); st != 200 || b != `{"kept":[]}`+"\n" {
		t.Errorf("files %d %s", st, b)
	}
}
