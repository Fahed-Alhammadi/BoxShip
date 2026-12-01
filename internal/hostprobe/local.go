package hostprobe

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// LocalConfig configures the probe that reads this machine's /proc.
type LocalConfig struct {
	// HostProc is the host's /proc as mounted into the container
	// (HostProcPath). When it does not open or has no readable "stat", the
	// probe falls back to OwnProc with Source "container" and a note.
	HostProc string
	// OwnProc is the process's own /proc (OwnProcPath).
	OwnProc string
	// Now is the clock for Counters.Time; nil means time.Now.
	Now func() time.Time
}

// Notes the local probe adds (shown to the user; printable, ≤ MaxNoteBytes).
const (
	// NoteNoHostProc: /host/proc is not mounted, so network traffic is
	// missing and CPU, load and memory come from the container's /proc.
	NoteNoHostProc = `host network traffic needs the host's /proc: add "` + ComposeLine + `" under volumes and recreate the container`
	// NoteNetHidden: /host/proc is mounted but PID 1's network counters
	// cannot be read (a /proc mounted with hidepid).
	NoteNetHidden = "the host's network counters are not readable (hidepid?)"
)

// NewLocal returns the probe of this machine. Every file is read through
// os.OpenRoot, so a symbolic link in the proc tree cannot lead outside it,
// and with a MaxProcFileBytes cap.
func NewLocal(c LocalConfig) Probe {
	if c.Now == nil {
		c.Now = time.Now
	}
	return &local{cfg: c}
}

type local struct{ cfg LocalConfig }

// open returns the proc tree to read: the host's when it is mounted and
// has a readable stat (hostOK), else the container's own.
func (l *local) open() (root *os.Root, hostOK bool, err error) {
	if l.cfg.HostProc != "" {
		if r, err := os.OpenRoot(l.cfg.HostProc); err == nil {
			if _, err := readProcFile(r, "stat"); err == nil {
				return r, true, nil
			}
			r.Close()
		}
	}
	if l.cfg.OwnProc == "" {
		return nil, false, errors.New("no proc file system to read")
	}
	r, err := os.OpenRoot(l.cfg.OwnProc)
	if err != nil {
		return nil, false, fmt.Errorf("open %s: %w", l.cfg.OwnProc, err)
	}
	return r, false, nil
}

// Counters implements Probe.
func (l *local) Counters(ctx context.Context) (Counters, error) {
	if err := ctx.Err(); err != nil {
		return Counters{}, err
	}
	root, hostOK, err := l.open()
	if err != nil {
		return Counters{}, err
	}
	defer root.Close()

	c := Counters{Time: l.cfg.Now().UTC(), Source: SourceContainer, Notes: []string{}}
	if hostOK {
		c.Source = SourceHost
	}
	b, err := readProcFile(root, "stat")
	if err != nil {
		return Counters{}, err
	}
	if c.CPU, c.CPUs, err = parseStat(b); err != nil {
		return Counters{}, err
	}
	if b, err = readProcFile(root, "meminfo"); err != nil {
		return Counters{}, err
	}
	m, err := parseMeminfo(b)
	if err != nil {
		return Counters{}, err
	}
	c.MemTotal, c.MemAvail, c.SwapTotal, c.SwapFree = m.Total, m.Avail, m.SwapTotal, m.SwapFree
	if b, err = readProcFile(root, "loadavg"); err != nil {
		return Counters{}, err
	}
	if c.Load1, c.Load5, c.Load15, err = parseLoadavg(b); err != nil {
		return Counters{}, err
	}
	if b, err := readProcFile(root, "sys/kernel/random/boot_id"); err == nil {
		c.BootID = parseBootID(b)
	}

	// Network: PID 1's namespace is the host's only in the host's /proc
	// ("net/dev" would resolve "self" to this process's namespace).
	switch {
	case !hostOK:
		c.Notes = append(c.Notes, NoteNoHostProc)
	default:
		b, err := readProcFile(root, "1/net/dev")
		switch {
		case err == nil:
			c.Net = parseNetDev(b)
		case errors.Is(err, fs.ErrPermission), errors.Is(err, fs.ErrNotExist):
			c.Notes = append(c.Notes, NoteNetHidden)
		default:
			c.Notes = append(c.Notes, "the host's network counters could not be read")
		}
	}
	if err := c.Check(); err != nil {
		return Counters{}, fmt.Errorf("host counters: %w", err)
	}
	return c, nil
}

// Facts implements Probe.
func (l *local) Facts(ctx context.Context) (Facts, error) {
	if err := ctx.Err(); err != nil {
		return Facts{}, err
	}
	root, hostOK, err := l.open()
	if err != nil {
		return Facts{}, err
	}
	defer root.Close()
	f := Facts{ProcMounted: hostOK, GPUs: readGPUs(root)}
	if f.GPUs == nil {
		f.GPUs = []GPU{}
	}
	if err := f.Check(); err != nil {
		return Facts{}, fmt.Errorf("host facts: %w", err)
	}
	return f, nil
}
