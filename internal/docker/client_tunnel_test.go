package docker_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// engineClients returns SDK clients for one fake engine: through
// NewDialerClient with a plain unix dialer, and through a real agent tunnel.
func engineClients(t *testing.T) (*enginetest.Engine, map[string]docker.API) {
	t.Helper()
	sock, e := enginetest.Start(t)
	direct, err := docker.NewDialerClient(func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	})
	if err != nil {
		t.Fatal(err)
	}
	p := tunnel.NewPair(t, tunnel.PairOptions{Handlers: map[tunnel.Kind]func(net.Conn){
		tunnel.KindDocker: tunnel.DialPipe("unix", sock),
	}})
	tunneled, err := docker.NewDialerClient(p.Server.DockerDialer())
	if err != nil {
		t.Fatal(err)
	}
	return e, map[string]docker.API{"dialer": direct, "tunnel": tunneled}
}

func eachClient(t *testing.T, f func(t *testing.T, e *enginetest.Engine, api docker.API)) {
	e, apis := engineClients(t)
	for name, api := range apis {
		t.Run(name, func(t *testing.T) { f(t, e, api) })
	}
}

func tctx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestNewClientUnixPlain(t *testing.T) {
	sock, _ := enginetest.Start(t)
	api, err := docker.NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	info, err := api.Ping(tctx(t))
	if err != nil || info.Version != "27.0.0-fake" {
		t.Fatalf("%+v %v", info, err)
	}
}

func TestDialerClientPingInfoList(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		ctx := tctx(t)
		info, err := api.Ping(ctx)
		if err != nil || info.Version != "27.0.0-fake" || info.OS != "linux" {
			t.Fatalf("ping %+v %v", info, err)
		}
		hi, err := api.Info(ctx)
		if err != nil || hi.Name != "fake-engine" || hi.APIVersion != enginetest.APIVersion {
			t.Fatalf("info %+v %v", hi, err)
		}
		cs, err := api.ListContainers(ctx, true)
		if err != nil || len(cs) != 1 || cs[0].Name != "web" {
			t.Fatalf("list %+v %v", cs, err)
		}
		d, err := api.InspectContainer(ctx, "web")
		if err != nil || d.Summary.ID != strings.Repeat("a1", 32) {
			t.Fatalf("inspect %+v %v", d.Summary, err)
		}
		if _, err := api.InspectContainer(ctx, "nope"); !errors.Is(err, docker.ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
	})
}

func TestDialerClientLogsFollowCancel(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		ctx, cancel := context.WithCancel(tctx(t))
		rc, _, err := api.ContainerLogs(ctx, "web", docker.LogOptions{Follow: true, Stdout: true, Stderr: true, Tail: -1})
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(rc)
		for i := 1; i <= 6; i++ {
			if !sc.Scan() || sc.Text() != "line "+string(rune('0'+i)) {
				t.Fatalf("line %d: %q %v", i, sc.Text(), sc.Err())
			}
		}
		before := e.OpenConns()
		cancel()
		done := make(chan struct{})
		go func() {
			_, _ = io.Copy(io.Discard, rc)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("stream did not end on cancel")
		}
		rc.Close()
		waitFor(t, "engine connection closed", func() bool { return e.OpenConns() < before })
	})
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDialerClientExecHijackEcho(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		ctx := tctx(t)
		es, err := api.Exec(ctx, "web", docker.ExecOptions{Cmd: []string{"/bin/sh"}, Cols: 80, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		defer es.Close()
		if err := es.Resize(ctx, 100, 30); err != nil {
			t.Fatal(err)
		}
		if _, err := es.Write([]byte("echo dp-42\n")); err != nil {
			t.Fatal(err)
		}
		rd := bufio.NewReader(es)
		line, err := rd.ReadString('\n')
		if err != nil || line != "echo dp-42\n" {
			t.Fatalf("%q %v", line, err)
		}
		_, _ = es.Write([]byte("exit\n"))
		_, _ = io.Copy(io.Discard, rd) // output ends when the process exits
		code, err := es.ExitCode(ctx)
		if err != nil || code != 0 {
			t.Fatalf("exit %d %v", code, err)
		}
		if e.ExecStarted.Load() == 0 {
			t.Fatal("exec not started on the engine")
		}
	})
}

func TestDialerClientStatsStream(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		ctx, cancel := context.WithCancel(tctx(t))
		defer cancel()
		st, err := api.ContainerStats(ctx, "web")
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		for i := 0; i < 3; i++ {
			if _, err := st.Next(); err != nil {
				t.Fatalf("sample %d: %v", i, err)
			}
		}
	})
}

func TestDialerClientEventsStream(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		ctx, cancel := context.WithCancel(tctx(t))
		events, errc := api.Events(ctx, docker.EventFilter{})
		for i := 0; i < 3; i++ {
			select {
			case ev := <-events:
				if ev.Action != "start" {
					t.Fatalf("event %+v", ev)
				}
			case err := <-errc:
				t.Fatal(err)
			case <-time.After(5 * time.Second):
				t.Fatal("no event")
			}
		}
		cancel()
		select {
		case <-errc:
		case <-time.After(5 * time.Second):
			t.Fatal("events did not end on cancel")
		}
	})
}

func TestDialerClientPullNDJSON(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		rc, err := api.PullImage(tctx(t), "busybox:latest", docker.PullOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil || !bytes.Contains(b, []byte("Downloaded newer image for docker.io/library/busybox:latest")) {
			t.Fatalf("%s %v", b, err)
		}
		if n := bytes.Count(b, []byte("\n")); n != 4 {
			t.Fatalf("%d lines", n)
		}
	})
}

// genReader yields n pseudo-random bytes without holding them.
type genReader struct {
	n, off int64
}

func (g *genReader) Read(p []byte) (int, error) {
	if g.off >= g.n {
		return 0, io.EOF
	}
	if int64(len(p)) > g.n-g.off {
		p = p[:g.n-g.off]
	}
	for i := range p {
		x := uint64(g.off+int64(i)) * 0x9E3779B97F4A7C15
		p[i] = byte(x >> 56)
	}
	g.off += int64(len(p))
	return len(p), nil
}

func TestDialerClientLoadStreamsBody(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		const size = 100 << 20
		want := sha256.New()
		_, _ = io.Copy(want, &genReader{n: size})

		var peak atomic.Uint64
		stop := make(chan struct{})
		sampled := make(chan struct{})
		go func() {
			defer close(sampled)
			var ms runtime.MemStats
			for {
				runtime.ReadMemStats(&ms)
				if ms.HeapInuse > peak.Load() {
					peak.Store(ms.HeapInuse)
				}
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}()
		runtime.GC()
		var base runtime.MemStats
		runtime.ReadMemStats(&base)
		rc, err := api.LoadImages(tctx(t), &genReader{n: size})
		if err != nil {
			t.Fatal(err)
		}
		out, _ := io.ReadAll(rc)
		rc.Close()
		close(stop)
		<-sampled
		if !bytes.Contains(out, []byte("Loaded image")) {
			t.Fatalf("load output %s", out)
		}
		gotSHA, n := e.Loaded()
		if n != size || gotSHA != hex.EncodeToString(want.Sum(nil)) {
			t.Fatalf("engine got %d bytes, sha %s", n, gotSHA)
		}
		if grew := int64(peak.Load()) - int64(base.HeapInuse); grew > 48<<20 {
			t.Fatalf("heap grew by %d MiB while streaming 100 MiB", grew>>20)
		}
	})
}

func TestDialerClientSaveDownload(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		e.Lock()
		e.SaveSize = 80 << 20 // larger than the response cap: downloads are streams
		e.Unlock()
		rc, err := api.SaveImages(tctx(t), []string{"fake:latest"})
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		got, want := sha256.New(), sha256.New()
		n, err := io.Copy(got, rc)
		if err != nil || n != 80<<20 {
			t.Fatalf("read %d %v", n, err)
		}
		_, _ = io.Copy(want, enginetest.SaveData(80<<20))
		if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
			t.Fatal("download differs")
		}
	})
}

func TestCapBodyCutsHugeJSON(t *testing.T) {
	eachClient(t, func(t *testing.T, e *enginetest.Engine, api docker.API) {
		e.Lock()
		e.ListPadding = 70 << 20
		e.Unlock()
		defer func() {
			e.Lock()
			e.ListPadding = 0
			e.Unlock()
		}()
		_, err := api.ListContainers(tctx(t), true)
		if err == nil || !strings.Contains(err.Error(), "engine response too large") {
			t.Fatalf("got %v", err)
		}
		// The client still works afterwards.
		e.Lock()
		e.ListPadding = 0
		e.Unlock()
		if _, err := api.ListContainers(tctx(t), true); err != nil {
			t.Fatalf("after the cut: %v", err)
		}
	})
}

func TestCapBodyPassesStreams(t *testing.T) {
	for _, p := range []string{
		"/v1.47/containers/abc/logs", "/containers/abc/stats", "/v1.47/containers/abc/attach",
		"/containers/abc/archive", "/v1.47/events", "/exec/abc/start", "/images/get",
		"/v1.47/images/ghcr.io/o/app:1/get", "/images/create", "/images/load", "/build", "/v1.47/images/x/push",
	} {
		if !docker.IsStreamingPath(p) {
			t.Errorf("%s capped", p)
		}
	}
	for _, p := range []string{
		"/v1.47/containers/json", "/containers/abc/json", "/info", "/version", "/images/json",
		"/images/abc/json", "/v1.47/networks", "/volumes", "/system/df", "/containers/abc/logsx",
		"/containers/a/b/logs",
	} {
		if docker.IsStreamingPath(p) {
			t.Errorf("%s not capped", p)
		}
	}
}
