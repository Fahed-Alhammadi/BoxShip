// Command fakeengine is a stdlib-only fake Docker Engine API with realistic
// data for BoxShip screenshots. One process serves one host profile on a
// unix socket and keeps that host's fake /proc tree up to date.
//
//	fakeengine -profile atlas -sock l.sock -proc proc-atlas -mountinfo mi-atlas -stacks /abs/stacks
package main

import (
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"
)

var (
	flagProfile    = flag.String("profile", "atlas", "atlas or nas")
	flagSock       = flag.String("sock", "l.sock", "unix socket to listen on")
	flagProc       = flag.String("proc", "", "fake proc tree to write (empty: none)")
	flagMountinfo  = flag.String("mountinfo", "", "fake mountinfo to write (empty: none)")
	flagStacks     = flag.String("stacks", "", "BOXSHIP_STACKS_DIR (stack containers appear after <dir>/<name>/.up exists)")
	flagSockDest   = flag.String("sockdest", "", "socket path as BoxShip sees it (its BOXSHIP_DOCKER_HOST path); default -sock")
	flagVersion    = flag.String("version", "1.0.1", "version label of the running BoxShip image")
	flagNewVersion = flag.String("newversion", "1.0.2", "version label of the newer BoxShip image the registry offers")
)

var versionPrefix = regexp.MustCompile(`^/v[0-9.]+/`)

func main() {
	flag.Parse()
	dest := *flagSockDest
	if dest == "" {
		dest = *flagSock
	}
	var e *Engine
	switch *flagProfile {
	case "atlas":
		e = atlas(*flagStacks, dest)
	case "nas", "media-nas":
		e = mediaNAS(*flagStacks, dest)
	default:
		log.Fatalf("unknown profile %q", *flagProfile)
	}
	if *flagMountinfo != "" {
		if err := writeMountinfo(*flagMountinfo, e.P.SelfID); err != nil {
			log.Fatal(err)
		}
	}
	if *flagProc != "" {
		go e.procLoop(*flagProc)
	}
	go e.liveEvents()
	_ = os.Remove(*flagSock)
	l, err := net.Listen("unix", *flagSock)
	if err != nil {
		log.Fatal(err)
	}
	mux := e.routes()
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if loc := versionPrefix.FindStringIndex(r.URL.Path); loc != nil {
			r.URL.Path = r.URL.Path[loc[1]-1:]
		}
		mux.ServeHTTP(w, r)
	})}
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, syscall.SIGINT, syscall.SIGTERM)
		<-c
		srv.Close()
		os.Remove(*flagSock)
		os.Exit(0)
	}()
	log.Printf("fake engine %s (Docker %s) on %s", e.P.Name, e.P.Version, *flagSock)
	log.Fatal(srv.Serve(l))
}
