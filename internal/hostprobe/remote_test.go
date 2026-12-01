package hostprobe_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
)

// b1Client returns an HTTP client whose every request is served by h (the
// URL host is ignored, like the tunnel's agent client).
func b1Client(h http.Handler) *http.Client {
	return &http.Client{Transport: b1RoundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Result(), nil
	})}
}

type b1RoundTrip func(*http.Request) (*http.Response, error)

func (f b1RoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHandlerRemoteRoundTrip(t *testing.T) {
	ctx := context.Background()
	want := probetest.HostCounters()
	facts := hostprobe.Facts{ProcMounted: true, GPUs: []hostprobe.GPU{{Index: 0, UUID: "GPU-12345678-1234-1234-1234-123456789abc", Model: "NVIDIA T4", BusID: "00000000:01:00.0"}}}
	fake := probetest.New(want, facts)
	r := hostprobe.NewRemote(b1Client(hostprobe.Handler(fake)))
	got, err := r.Counters(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want.Notes = []string{}
	if got.Notes == nil {
		got.Notes = []string{}
	}
	if !got.Time.Equal(want.Time) || got.Time.IsZero() {
		t.Fatalf("time %v", got.Time)
	}
	got.Time = want.Time
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("counters\n got %+v\nwant %+v", got, want)
	}
	f, err := r.Facts(ctx)
	if err != nil || !reflect.DeepEqual(f, facts) {
		t.Fatalf("facts %+v %v", f, err)
	}

	// Headers and methods.
	rec := httptest.NewRecorder()
	hostprobe.Handler(fake).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, hostprobe.AgentPath+"/counters", nil))
	if rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("headers %v", rec.Header())
	}
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodPost, hostprobe.AgentPath+"/counters", nil),
		httptest.NewRequest(http.MethodGet, hostprobe.AgentPath+"/other", nil),
	} {
		rec := httptest.NewRecorder()
		hostprobe.Handler(fake).ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("%s %s answered 200", req.Method, req.URL.Path)
		}
	}
}

func TestRemoteProbeFailurePassesReason(t *testing.T) {
	fake := &probetest.FakeProbe{}
	fake.SetCounters(probetest.CountersStep{Err: &hostprobe.UnavailableError{Reason: "no /proc here\x00"}})
	_, err := hostprobe.NewRemote(b1Client(hostprobe.Handler(fake))).Counters(context.Background())
	if !errors.Is(err, hostprobe.ErrUnavailable) || err.Error() != "no /proc here?" {
		t.Fatalf("err %v", err)
	}
	// A probe answer that fails Check is not served.
	bad := probetest.HostCounters()
	bad.CPUs = 0
	fake.SetCounters(probetest.CountersStep{Counters: bad})
	if _, err := hostprobe.NewRemote(b1Client(hostprobe.Handler(fake))).Counters(context.Background()); err == nil {
		t.Fatal("invalid counters served")
	}
}

func TestRemoteOldAgent(t *testing.T) {
	r := hostprobe.NewRemote(b1Client(http.NotFoundHandler()))
	if _, err := r.Counters(context.Background()); !errors.Is(err, hostprobe.ErrNotSupported) {
		t.Fatalf("counters %v", err)
	}
	if _, err := r.Facts(context.Background()); !errors.Is(err, hostprobe.ErrNotSupported) {
		t.Fatalf("facts %v", err)
	}
}

func TestRemoteRefusesHostileAnswers(t *testing.T) {
	valid := `{"time":"2026-12-01T00:00:00Z","source":"host","bootId":"","cpus":2,"cpu":{"user":1,"nice":0,"system":0,"idle":1,"iowait":0,"irq":0,"softirq":0,"steal":0},"load1":0,"load5":0,"load15":0,"memTotal":10,"memAvailable":5,"swapTotal":0,"swapFree":0,"net":null,"notes":[]}`
	cases := map[string]string{
		"oversized":     `{"notes":["` + strings.Repeat("a", hostprobe.MaxAnswerBytes) + `"]}`,
		"unknown field": strings.Replace(valid, `"cpus":2`, `"cpus":2,"extra":1`, 1),
		"nan":           strings.Replace(valid, `"load1":0`, `"load1":NaN`, 1),
		"fails check":   strings.Replace(valid, `"cpus":2`, `"cpus":5000`, 1),
		"trailing":      valid + `{"x":1}`,
		"not json":      `<html>`,
		"negative":      strings.Replace(valid, `"memTotal":10`, `"memTotal":-10`, 1),
	}
	for name, body := range cases {
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
		if _, err := hostprobe.NewRemote(b1Client(h)).Counters(context.Background()); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, valid) })
	if _, err := hostprobe.NewRemote(b1Client(h)).Counters(context.Background()); err != nil {
		t.Fatalf("valid answer refused: %v", err)
	}
	h = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	if _, err := hostprobe.NewRemote(b1Client(h)).Counters(context.Background()); err == nil {
		t.Error("status 418 accepted")
	}
}

func TestRemoteTimeout(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := hostprobe.NewRemote(b1Client(h)).Counters(ctx); err == nil {
		t.Fatal("no error")
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("did not follow the context")
	}
}

// Redirects are not followed, even to a valid answer; the caller's client
// is not changed.
func TestRemoteDoesNotFollowRedirects(t *testing.T) {
	served := hostprobe.Handler(probetest.New(probetest.HostCounters(), hostprobe.Facts{}))
	followed := false
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/elsewhere" {
			followed = true
			r.URL.Path = hostprobe.AgentPath + "/counters"
			served.ServeHTTP(w, r)
			return
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	})
	client := b1Client(h)
	if _, err := hostprobe.NewRemote(client).Counters(context.Background()); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("redirect: %v", err)
	}
	if followed {
		t.Fatal("redirect followed")
	}
	if client.CheckRedirect != nil {
		t.Fatal("the caller's client was changed")
	}
}
