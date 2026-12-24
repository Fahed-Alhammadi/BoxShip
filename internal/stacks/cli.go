package stacks

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Compose never reads a file from a stack's folder: the containers of a
// stack can write there (a `.:/app` mount), and compose.yaml decides what
// compose runs (a `provider:` service runs a program by path), so a file
// changed on disk would be code execution as BoxShip's user, which
// has the Docker socket. The folder is only the project directory (where
// relative bind mounts point); compose.yaml comes from the database on
// stdin and .env from a copy in the per-run tmpfs folder. compose.yaml and
// .env in the stack folder are written for reference only.

// globalArgs start every compose command line.
func globalArgs(name string) []string {
	return []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", name}
}

// stdinArgs is the argv (after "docker") of a command that loads the
// project: the compose file on stdin, envFile (a file in the per-run
// folder) as the only .env, and the stack folder as project directory.
func stdinArgs(stacksDir, name, envFile string, sub ...string) []string {
	args := append(globalArgs(name),
		"--project-directory", filepath.Join(stacksDir, name),
		"--file", "-",
		"--env-file", envFile)
	return append(args, sub...)
}

// nameArgs is the argv of a command that finds the project by its name
// (the labels of its containers) and loads no file: stop, start, restart,
// down.
func nameArgs(name string, sub ...string) []string {
	return append(globalArgs(name), sub...)
}

// cliEnv is the child's whole environment: nothing of this process's own
// (BOXSHIP_JOIN_TOKEN, BOXSHIP_ADMIN_*…) reaches it. configDir is the per-run
// DOCKER_CONFIG. home is the HOME the stack's .env sets ("" = none): compose
// expands "~" from its own HOME, and its environment wins over .env, so a
// HOME of BoxShip's would put a stack's data into a folder nobody named.
// Without one, "~" and ${HOME} are refused before the run
// (compose.CheckDeployable); the CLI itself needs only DOCKER_CONFIG.
func cliEnv(path, configDir, dockerHost, home string) []string {
	env := []string{
		"PATH=" + path,
		"DOCKER_CONFIG=" + configDir,
		"DOCKER_HOST=" + dockerHost,
		"DOCKER_CLI_HINTS=false",
	}
	if home != "" {
		env = append(env, "HOME="+home)
	}
	return env
}

// Output relay limits of one run.
const (
	lineQueue   = 1024            // lines waiting for a slow writer; more are dropped
	writerGrace = 2 * time.Second // how long run waits for the writer after the process ended
)

// cliRun is one run of the docker CLI.
type cliRun struct {
	docker    string
	args      []string
	env       []string
	stdin     string        // given on stdin ("" = none)
	dir       string        // working directory
	waitDelay time.Duration // SIGTERM → SIGKILL
	// relay, when set, carries the output instead of one made for this run
	// (several runs of one operation share it, so out is never written
	// from two goroutines); its owner finishes it.
	relay *relay
}

// errCLI is a failed run: the exit status and the last output line.
type errCLI struct {
	exit int
	last string
}

func (e *errCLI) Error() string {
	msg := "docker compose failed"
	if e.exit >= 0 {
		msg += " (exit status " + strconv.Itoa(e.exit) + ")"
	}
	if e.last != "" {
		msg += ": " + e.last
	}
	return msg
}

// safeWriter forwards lines to w until w fails once; then it drops them.
// A browser or server that went away never stops an operation (only its
// context does).
type safeWriter struct {
	w      LineWriter
	failed bool
}

func (s *safeWriter) WriteLine(l Line) error {
	if s.failed {
		return nil
	}
	if err := s.w.WriteLine(l); err != nil {
		s.failed = true
	}
	return nil
}

// relay forwards lines to out from its own goroutine, so a writer that
// blocks never holds up the process, the stack lock or the run's
// credentials. Lines that do not fit in the queue are dropped and counted.
type relay struct {
	q       chan Line
	dropped int
	done    chan struct{}

	mu      sync.Mutex
	stopped bool
}

func newRelay(out LineWriter) *relay {
	r := &relay{q: make(chan Line, lineQueue), done: make(chan struct{})}
	go func() {
		defer close(r.done)
		for l := range r.q {
			r.write(out, l)
		}
		// q is closed: dropped is final (written before close).
		if r.dropped > 0 {
			r.write(out, Output(fmt.Sprintf("… %d lines dropped", r.dropped)))
		}
	}()
	return r
}

func (r *relay) write(out LineWriter, l Line) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.stopped {
		_ = out.WriteLine(l)
	}
}

// send queues l, or drops it when the writer is behind. Reader goroutine
// only.
func (r *relay) send(l Line) {
	select {
	case r.q <- l:
	default:
		r.dropped++
	}
}

// finish closes the queue and waits up to grace for the writer. After it
// returns, out is never written again unless a write already in progress
// is still blocked in out itself.
func (r *relay) finish(grace time.Duration) {
	close(r.q)
	t := time.NewTimer(grace)
	defer t.Stop()
	select {
	case <-r.done:
		return
	case <-t.C:
	}
	// Stop the writer without waiting on a write that is stuck.
	if r.mu.TryLock() {
		r.stopped = true
		r.mu.Unlock()
		return
	}
	go func() {
		r.mu.Lock()
		r.stopped = true
		r.mu.Unlock()
	}()
}

// run starts the CLI in its own process group with only c.env, sends each
// line of its combined stdout and stderr to out (cut at MaxLineText) and
// waits for it. When ctx ends the group gets SIGTERM, then SIGKILL after
// waitDelay. It returns *errCLI when the CLI fails, ctx's error when ctx
// ended it. A writer that blocks delays it by writerGrace at most.
func (c cliRun) run(ctx context.Context, out LineWriter) error {
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, c.docker, c.args...)
	cmd.Env = c.env
	cmd.Dir = c.dir
	if c.stdin != "" {
		cmd.Stdin = strings.NewReader(c.stdin)
	}
	cmd.Stdout = pw
	cmd.Stderr = pw
	cmd.WaitDelay = c.waitDelay
	inGroup(cmd)
	if err := cmd.Start(); err != nil {
		pr.Close()
		pw.Close()
		return err
	}
	pw.Close()

	rl := c.relay
	if rl == nil {
		rl = newRelay(out)
		defer rl.finish(writerGrace)
	}
	var last string
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		last = readOutput(pr, rl.send)
	}()
	werr := cmd.Wait()
	// Children that outlived compose (or ignored SIGTERM) go now; that
	// also closes the pipe they may still hold.
	killGroup(cmd)
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
		pr.Close() // a writer outside the group still holds the pipe
		<-readDone
	}
	pr.Close()

	if werr == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var ee *exec.ExitError
	if errors.As(werr, &ee) {
		return &errCLI{exit: ee.ExitCode(), last: last}
	}
	return werr
}

// readOutput sends each line of r to send and returns the last non-empty
// line. A line longer than MaxLineText is cut; the rest of it is dropped.
func readOutput(r io.Reader, send func(Line)) (last string) {
	br := bufio.NewReaderSize(r, 16<<10)
	var cur []byte
	emit := func() {
		s := strings.TrimRight(strings.ToValidUTF8(string(cur), "�"), "\r")
		cur = cur[:0]
		l := Output(s)
		if strings.TrimSpace(l.Text) != "" {
			last = l.Text
		}
		send(l)
	}
	for {
		chunk, err := br.ReadSlice('\n')
		complete := len(chunk) > 0 && chunk[len(chunk)-1] == '\n'
		if complete {
			chunk = chunk[:len(chunk)-1]
		}
		// Keep a few bytes over the cap so Output cuts on a rune boundary.
		if room := MaxLineText + 4 - len(cur); room > 0 {
			cur = append(cur, chunk[:min(len(chunk), room)]...)
		}
		if complete {
			emit()
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			if len(cur) > 0 {
				emit()
			}
			return last
		}
	}
}
