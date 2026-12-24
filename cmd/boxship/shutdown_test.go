package main

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request that does not end is cut off after the limit, so a stop always
// leaves time to close the database before Docker kills the container.
func TestStopHTTPCutsOffLongRequests(t *testing.T) {
	ended := make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
		close(ended)
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	res, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	started := time.Now()
	stopHTTP(srv, 100*time.Millisecond, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if took := time.Since(started); took > 3*time.Second {
		t.Fatalf("took %v", took)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the request goes on")
	}
	if shutdownTimeout > 6*time.Second {
		t.Fatalf("%v leaves no time within Docker's 10 s", shutdownTimeout)
	}
}
