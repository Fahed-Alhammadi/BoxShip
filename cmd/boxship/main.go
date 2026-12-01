// Command boxship is the BoxShip server and agent binary.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/fahed-alhammadi/boxship/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// getenv and stdin are the process environment and standard input; tests
// replace them.
var (
	getenv           = os.Getenv
	stdin  io.Reader = os.Stdin
)

// run dispatches the subcommand in args and returns the process exit code.
// With no arguments it runs the server.
func run(args []string, stdout, stderr io.Writer) int {
	cmd := "server"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "server":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := runServer(ctx, getenv); err != nil {
			fmt.Fprintf(stderr, "server: %v\n", err)
			return 1
		}
		return 0
	case "agent":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := runAgent(ctx, getenv); err != nil {
			fmt.Fprintf(stderr, "agent: %v\n", err)
			return 1
		}
		return 0
	case "users":
		return runUsers(args[1:], getenv, stdin, stdout, stderr)
	case "version":
		fmt.Fprintf(stdout, "boxship %s\n", version.Version)
		return 0
	case "healthcheck":
		return runHealthcheck(healthcheckURL(os.Getenv))
	case "volume-helper":
		// Hidden: runs inside the volume browser's helper container.
		return runVolumeHelper(args[1:], "/v", stdout, stderr)
	case "self-update":
		// Hidden: runs inside the updater helper container (Milestone 6).
		return runSelfUpdate(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\nusage: boxship [server|agent|users|version|healthcheck]\n", cmd)
		return 2
	}
}
