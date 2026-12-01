package enginetest

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func unixClient(sock string) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
}

func TestEngineServesPingAndVersionPrefix(t *testing.T) {
	sock, e := Start(t)
	c := unixClient(sock)
	for _, p := range []string{"/_ping", "/v1.47/_ping", "/v1.47/containers/json", "/info"} {
		resp, err := c.Get("http://docker" + p)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, b)
		}
		if p == "/_ping" && (resp.Header.Get("Api-Version") != APIVersion || string(b) != "OK") {
			t.Fatalf("ping %v %q", resp.Header, b)
		}
	}
	if e.Requests.Load() != 4 {
		t.Fatalf("requests %d", e.Requests.Load())
	}
	resp, _ := c.Get("http://docker/containers/nope/json")
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("missing container %d", resp.StatusCode)
	}
	c.CloseIdleConnections()
	deadline := time.Now().Add(2 * time.Second)
	for e.OpenConns() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if e.OpenConns() != 0 {
		t.Fatalf("open conns %d", e.OpenConns())
	}
}

func TestSaveDataDeterministic(t *testing.T) {
	a, _ := io.ReadAll(SaveData(1000))
	var b strings.Builder
	r := SaveData(1000)
	buf := make([]byte, 7)
	for {
		n, err := r.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	if string(a) != b.String() || len(a) != 1000 {
		t.Fatal("SaveData depends on read sizes")
	}
}
