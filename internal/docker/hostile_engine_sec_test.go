package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"

	"github.com/fahed-alhammadi/boxship/internal/docker/enginetest"
	"github.com/fahed-alhammadi/boxship/internal/tunnel"
)

// A hostile engine (behind a compromised agent) controls every byte it
// sends back. These tests drive the real SDK client through
// NewDialerClient, over an in-memory pipe and over a real agent tunnel,
// against such an engine.

// hostileHandler answers one request (not /_ping) on the raw connection.
type hostileHandler func(c net.Conn, req *http.Request)

// serveHostile answers /_ping like an engine and hands every other request
// to h. Every response closes the connection.
func serveHostile(c net.Conn, h hostileHandler) {
	defer c.Close()
	req, err := http.ReadRequest(bufio.NewReader(c))
	if err != nil {
		return
	}
	if req.URL.Path == "/_ping" {
		io.WriteString(c, "HTTP/1.1 200 OK\r\nApi-Version: 1.47\r\nConnection: close\r\nContent-Length: 2\r\n\r\nOK")
		return
	}
	h(c, req)
}

// hostileClients returns dialer clients for h: over net.Pipe and through
// a real tunnel pair.
func hostileClients(t *testing.T, h hostileHandler) map[string]API {
	t.Helper()
	pipe, err := NewDialerClient(func(context.Context, string, string) (net.Conn, error) {
		cli, srv := net.Pipe()
		go serveHostile(srv, h)
		return cli, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p := tunnel.NewPair(t, tunnel.PairOptions{Handlers: map[tunnel.Kind]func(net.Conn){
		tunnel.KindDocker: func(c net.Conn) { serveHostile(c, h) },
	}})
	tun, err := NewDialerClient(p.Server.DockerDialer())
	if err != nil {
		t.Fatal(err)
	}
	return map[string]API{"pipe": pipe, "tunnel": tun}
}

func eachHostile(t *testing.T, h hostileHandler, f func(t *testing.T, api API)) {
	for name, api := range hostileClients(t, h) {
		t.Run(name, func(t *testing.T) { f(t, api) })
	}
}

func secCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// writeFill writes n bytes of 'a' (stops early when the reader is gone).
func writeFill(c net.Conn, n int) {
	chunk := bytes.Repeat([]byte("a"), 64<<10)
	for n > 0 {
		k := min(n, len(chunk))
		if _, err := c.Write(chunk[:k]); err != nil {
			return
		}
		n -= k
	}
}

// allocGrowth runs f and returns how many bytes the process allocated
// meanwhile (both sides of the test included, so it is an upper bound for
// the client).
func allocGrowth(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestSecCapHoldsWhenEngineAnswersBeforeBody(t *testing.T) {
	old := maxEngineResponse.Load()
	maxEngineResponse.Store(1 << 20)
	t.Cleanup(func() { maxEngineResponse.Store(old) })

	for _, early := range []bool{true, false} {
		h := func(c net.Conn, req *http.Request) {
			const head = "HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n"
			if early {
				// Answer as soon as the headers are in: net/http's readLoop
				// reads while the transport still writes the body.
				io.WriteString(c, head)
				io.Copy(io.Discard, req.Body)
			} else {
				io.Copy(io.Discard, req.Body)
				io.WriteString(c, head)
			}
			io.WriteString(c, `{"Id":"`)
			writeFill(c, 4<<20)
			io.WriteString(c, `"}`)
		}
		name := "after-body"
		if early {
			name = "before-body"
		}
		t.Run(name, func(t *testing.T) {
			eachHostile(t, h, func(t *testing.T, api API) {
				// A body big enough for several writes on the connection.
				cfg := &container.Config{Image: "x", Env: []string{"A=" + strings.Repeat("b", 256<<10)}}
				id, _, err := api.CreateContainer(secCtx(t), CreateRequest{Name: "n", Config: cfg, Host: &container.HostConfig{}})
				if !errors.Is(err, ErrResponseTooLarge) {
					t.Fatalf("id %d bytes, err %v; want ErrResponseTooLarge", len(id), err)
				}
			})
		})
	}
}

func TestSecOversizedFrameIsNotAllocated(t *testing.T) {
	const payload = 1 << 20
	h := func(c net.Conn, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/json") {
			io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n"+`{"Id":"x","Config":{"Tty":false}}`)
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/vnd.docker.multiplexed-stream\r\nConnection: close\r\n\r\n")
		hdr := make([]byte, 8)
		hdr[0] = 1
		binary.BigEndian.PutUint32(hdr[4:], 0xFFFFFFF0) // claims ~4 GiB
		c.Write(hdr)
		writeFill(c, payload)
	}
	eachHostile(t, h, func(t *testing.T, api API) {
		var n int64
		var err error
		grew := allocGrowth(func() {
			var rc io.ReadCloser
			rc, _, err = api.ContainerLogs(secCtx(t), "web", LogOptions{Stdout: true, Stderr: true, Tail: -1})
			if err != nil {
				return
			}
			defer rc.Close()
			n, err = io.Copy(io.Discard, rc)
		})
		if err != nil {
			t.Fatal(err)
		}
		if n != payload {
			t.Fatalf("got %d payload bytes, want %d", n, payload)
		}
		if grew > 64<<20 {
			t.Fatalf("allocated %d MiB for a %d MiB stream", grew>>20, payload>>20)
		}
	})
}

// unterminated sends a 200 response with an endless JSON string.
func unterminated(ctype string, n int) hostileHandler {
	return func(c net.Conn, req *http.Request) {
		io.Copy(io.Discard, req.Body)
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: "+ctype+"\r\nConnection: close\r\n\r\n{\"id\":\"")
		writeFill(c, n)
	}
}

const unterminatedSize = 32 << 20

func checkTooLarge(t *testing.T, grew uint64, err error) {
	t.Helper()
	if !errors.Is(err, ErrMessageTooLarge) {
		t.Fatalf("err %v, want ErrMessageTooLarge", err)
	}
	// The cut comes at 4 MiB; a json.Decoder reading all of it would
	// allocate well over twice the 32 MiB sent.
	if grew > 48<<20 {
		t.Fatalf("allocated %d MiB", grew>>20)
	}
}

func TestSecStatsMessageBounded(t *testing.T) {
	eachHostile(t, unterminated("application/json", unterminatedSize), func(t *testing.T, api API) {
		var err error
		grew := allocGrowth(func() {
			var st StatsStream
			st, err = api.ContainerStats(secCtx(t), "web")
			if err != nil {
				return
			}
			defer st.Close()
			_, err = st.Next()
		})
		checkTooLarge(t, grew, err)
	})
}

func TestSecProgressMessageBounded(t *testing.T) {
	eachHostile(t, unterminated("application/json", unterminatedSize), func(t *testing.T, api API) {
		var err error
		grew := allocGrowth(func() {
			var rc io.ReadCloser
			rc, err = api.PullImage(secCtx(t), "busybox:latest", PullOptions{})
			if err != nil {
				return
			}
			defer rc.Close()
			for _, e := range DecodeProgress(rc) {
				if e != nil {
					err = e
					break
				}
			}
		})
		checkTooLarge(t, grew, err)
	})
}

func TestSecEventsMessageBounded(t *testing.T) {
	eachHostile(t, unterminated("application/x-ndjson", unterminatedSize), func(t *testing.T, api API) {
		var err error
		grew := allocGrowth(func() {
			events, errc := api.Events(secCtx(t), EventFilter{Types: []string{"container"}})
			select {
			case ev := <-events:
				t.Errorf("unexpected event %+v", ev)
			case err = <-errc:
			}
		})
		checkTooLarge(t, grew, err)
	})
}

func TestSecEventsRequestAndErrors(t *testing.T) {
	var gotQuery string
	h := func(c net.Conn, req *http.Request) {
		gotQuery = req.URL.Path + "?" + req.URL.RawQuery
		if req.URL.Query().Get("since") == "1" {
			io.WriteString(c, "HTTP/1.1 400 Bad Request\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: 20\r\n\r\n"+`{"message":"bad ts"}`)
			return
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n")
		io.WriteString(c, `{"Type":"container","Action":"die","Actor":{"ID":"abc","Attributes":{"name":"web"}},"time":5}`+"\n")
	}
	api := hostileClients(t, h)["pipe"]
	ctx := secCtx(t)
	var opened atomic.Int32
	events, errc := api.Events(ctx, EventFilter{Types: []string{"container"}, Containers: []string{"web"}, Since: time.Unix(7, 0),
		Actions: []string{"die"}, Opened: func() { opened.Add(1) }})
	ev := <-events
	if opened.Load() != 1 {
		t.Fatalf("opened %d times before the first event", opened.Load())
	}
	if ev.Action != "die" || ev.ActorName != "web" || ev.ActorID != "abc" || !ev.Time.Equal(time.Unix(5, 0)) {
		t.Fatalf("event %+v", ev)
	}
	if err := <-errc; !errors.Is(err, io.EOF) {
		t.Fatalf("end %v", err)
	}
	if !strings.HasPrefix(gotQuery, "/v1.47/events?") || !strings.Contains(gotQuery, "since=7") ||
		!strings.Contains(gotQuery, "filters=%7B%22container%22%3A%7B%22web%22%3Atrue%7D%2C%22event%22%3A%7B%22die%22%3Atrue%7D%2C%22type%22%3A%7B%22container%22%3Atrue%7D%7D") {
		t.Fatalf("query %s", gotQuery)
	}
	_, errc = api.Events(ctx, EventFilter{Since: time.Unix(1, 0), Opened: func() { t.Error("opened although the engine refused") }})
	if err := <-errc; !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "bad ts") {
		t.Fatalf("error %v", err)
	}
}

func TestSecDemuxCopyMatchesStdcopy(t *testing.T) {
	var framed bytes.Buffer
	for _, f := range []struct {
		typ byte
		s   string
	}{{1, "out\n"}, {2, "err\n"}, {0, "in\n"}, {1, strings.Repeat("x", 100<<10)}, {2, ""}} {
		hdr := make([]byte, 8)
		hdr[0] = f.typ
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(f.s)))
		framed.Write(hdr)
		framed.WriteString(f.s)
	}
	var wo, we, gotOut, gotErr bytes.Buffer
	wn, werr := stdcopy.StdCopy(&wo, &we, bytes.NewReader(framed.Bytes()))
	gn, gerr := demuxCopy(&gotOut, &gotErr, bytes.NewReader(framed.Bytes()))
	if wn != gn || (werr == nil) != (gerr == nil) || wo.String() != gotOut.String() || we.String() != gotErr.String() {
		t.Fatalf("stdcopy %d %v, demuxCopy %d %v", wn, werr, gn, gerr)
	}

	// Truncated mid-frame: the bytes that arrived, no error.
	trunc := append([]byte{1, 0, 0, 0, 0, 0, 0, 10}, "abc"...)
	var o bytes.Buffer
	if n, err := demuxCopy(&o, io.Discard, bytes.NewReader(trunc)); err != nil || n != 3 || o.String() != "abc" {
		t.Fatalf("truncated: %d %v %q", n, err, o.String())
	}
	// System error frame: the engine's message, bounded.
	sys := append([]byte{3, 0, 0, 0, 0, 0, 0, 4}, "boom"...)
	if _, err := demuxCopy(io.Discard, io.Discard, bytes.NewReader(sys)); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("system error: %v", err)
	}
	huge := []byte{3, 0, 0, 0, 0xff, 0xff, 0xff, 0xf0}
	grew := allocGrowth(func() {
		_, err := demuxCopy(io.Discard, io.Discard, io.MultiReader(bytes.NewReader(huge), io.LimitReader(zeroReader{}, 1<<20)))
		if err == nil {
			t.Error("huge system error frame: no error")
		}
	})
	if grew > 8<<20 {
		t.Fatalf("huge system error frame allocated %d MiB", grew>>20)
	}
	// Unknown stream type.
	if _, err := demuxCopy(io.Discard, io.Discard, bytes.NewReader([]byte{9, 0, 0, 0, 0, 0, 0, 0})); err == nil {
		t.Fatal("unknown stream accepted")
	}
	// A write error ends the copy.
	if _, err := demuxCopy(failWriter{}, io.Discard, bytes.NewReader(framed.Bytes())); err == nil {
		t.Fatal("write error lost")
	}
}

// Events no longer goes through the SDK: the plain unix client (the local
// engine) must still stream them.
func TestSecEventsLocalUnixClient(t *testing.T) {
	sock, _ := enginetest.Start(t)
	api, err := NewClient("unix://" + sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(secCtx(t))
	events, errc := api.Events(ctx, EventFilter{Types: []string{"container"}})
	for i := 0; i < 2; i++ {
		select {
		case ev := <-events:
			if ev.Action != "start" || ev.ActorName != "web" {
				t.Fatalf("event %+v", ev)
			}
		case err := <-errc:
			t.Fatal(err)
		}
	}
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("end %v", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

// The version and info texts of a hostile engine are kept for each host and
// sent to browsers: they are cut and made printable.
func TestHostileEngineInfoTextsAreCut(t *testing.T) {
	long := `9.9\u0000\u001b[31m` + strings.Repeat("v", 1<<20)
	eachHostile(t, func(c net.Conn, req *http.Request) {
		body := `{"Version":"` + long + `","Os":"` + long + `","Arch":"` + long + `","ApiVersion":"` + long + `"}`
		if strings.HasSuffix(req.URL.Path, "/info") {
			body = `{"ID":"` + long + `","Name":"` + long + `","ServerVersion":"` + long + `","OperatingSystem":"` + long + `","OSType":"` + long +
				`","KernelVersion":"` + long + `","Architecture":"` + long + `","Driver":"` + long + `","DockerRootDir":"/` + long + `"}`
		}
		io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n"+body)
	}, func(t *testing.T, api API) {
		e, err := api.Ping(secCtx(t))
		if err != nil {
			t.Fatal(err)
		}
		h, err := api.Info(secCtx(t))
		if err != nil {
			t.Fatal(err)
		}
		if h.DockerRootDir != "" {
			t.Errorf("root dir of %d bytes kept", len(h.DockerRootDir))
		}
		for name, s := range map[string]string{
			"version": e.Version, "os": e.OS, "arch": e.Arch, "id": h.ID, "name": h.Name, "server version": h.ServerVersion, "operating system": h.OS,
			"os type": h.OSType, "kernel": h.KernelVersion, "architecture": h.Arch, "driver": h.StorageDriver, "api version": h.APIVersion,
		} {
			if len(s) != MaxInfoTextBytes || !strings.HasPrefix(s, "9.9[31mv") {
				t.Errorf("%s: %d bytes, %.20q", name, len(s), s)
			}
		}
	})
}
