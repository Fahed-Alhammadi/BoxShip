package hostprobe

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// Parsers of the /proc files the local probe reads. A /proc tree is not
// trusted further than "it is text": every file is read with a size cap,
// lines that do not parse are skipped, and a file without the values the
// probe needs is an error (never a panic, never a made-up value).

// errTooLarge: a /proc file is larger than MaxProcFileBytes.
var errTooLarge = errors.New("file too large")

// readProcFile reads name inside root, at most MaxProcFileBytes. /proc
// files report size 0, so the cap is enforced while reading.
func readProcFile(root *os.Root, name string) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxProcFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxProcFileBytes {
		return nil, fmt.Errorf("%s: %w", name, errTooLarge)
	}
	return b, nil
}

// lines calls fn for every line of b.
func lines(b []byte, fn func(line string)) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), MaxProcFileBytes+1)
	for sc.Scan() {
		fn(sc.Text())
	}
}

// parseStat reads the aggregate "cpu" line of /proc/stat and counts the
// "cpuN" lines. At least user, nice, system and idle must be present;
// missing later fields (old kernels) are 0. A malformed "cpu" line is an
// error.
func parseStat(b []byte) (CPUTimes, int, error) {
	var (
		t     CPUTimes
		found bool
		cpus  int
		bad   error
	)
	lines(b, func(line string) {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "cpu") {
			return
		}
		if f[0] != "cpu" {
			if _, err := strconv.ParseUint(f[0][3:], 10, 16); err == nil {
				cpus++
			}
			return
		}
		if found {
			return // only the first aggregate line counts
		}
		found = true
		if len(f) < 5 {
			bad = errors.New("stat: short cpu line")
			return
		}
		dst := []*uint64{&t.User, &t.Nice, &t.System, &t.Idle, &t.IOWait, &t.IRQ, &t.SoftIRQ, &t.Steal}
		for i, p := range dst {
			if i+1 >= len(f) {
				break
			}
			v, err := strconv.ParseUint(f[i+1], 10, 64)
			if err != nil {
				bad = fmt.Errorf("stat: invalid cpu value %q", truncate(f[i+1], 32))
				return
			}
			*p = v
		}
	})
	if bad != nil {
		return CPUTimes{}, 0, bad
	}
	if !found {
		return CPUTimes{}, 0, errors.New("stat: no cpu line")
	}
	if cpus < 1 || cpus > MaxCPUs {
		return CPUTimes{}, 0, fmt.Errorf("stat: %d CPUs", cpus)
	}
	return t, cpus, nil
}

// meminfo holds the four values the probe reports, in bytes.
type meminfo struct {
	Total, Avail, SwapTotal, SwapFree uint64
}

// parseMeminfo reads MemTotal, MemAvailable, SwapTotal and SwapFree (kB)
// from /proc/meminfo. Without MemAvailable (kernels before 3.14) the
// available memory is MemFree + Buffers + Cached. A value that is not a
// number or beyond MaxMemBytes is an error; available and free swap are
// capped at their totals.
func parseMeminfo(b []byte) (meminfo, error) {
	vals := map[string]uint64{}
	var bad error
	lines(b, func(line string) {
		key, rest, ok := strings.Cut(line, ":")
		if !ok {
			return
		}
		switch key {
		case "MemTotal", "MemAvailable", "MemFree", "Buffers", "Cached", "SwapTotal", "SwapFree":
		default:
			return
		}
		f := strings.Fields(rest)
		if len(f) == 0 || len(f) > 2 || (len(f) == 2 && f[1] != "kB") {
			bad = fmt.Errorf("meminfo: invalid %s line", key)
			return
		}
		v, err := strconv.ParseUint(f[0], 10, 64)
		if err != nil || v > MaxMemBytes>>10 {
			bad = fmt.Errorf("meminfo: invalid %s value", key)
			return
		}
		vals[key] = v << 10
	})
	if bad != nil {
		return meminfo{}, bad
	}
	total, ok := vals["MemTotal"]
	if !ok || total == 0 {
		return meminfo{}, errors.New("meminfo: no MemTotal")
	}
	m := meminfo{Total: total, SwapTotal: vals["SwapTotal"], SwapFree: vals["SwapFree"]}
	if a, ok := vals["MemAvailable"]; ok {
		m.Avail = a
	} else {
		m.Avail = vals["MemFree"] + vals["Buffers"] + vals["Cached"]
	}
	m.Avail = min(m.Avail, m.Total)
	m.SwapFree = min(m.SwapFree, m.SwapTotal)
	return m, nil
}

// parseLoadavg reads the three load averages of /proc/loadavg.
func parseLoadavg(b []byte) (l1, l5, l15 float64, err error) {
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return 0, 0, 0, errors.New("loadavg: too short")
	}
	var out [3]float64
	for i := range out {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil || !finite(v) || v < 0 || v > MaxLoad {
			return 0, 0, 0, fmt.Errorf("loadavg: invalid value %q", truncate(f[i], 32))
		}
		out[i] = v
	}
	return out[0], out[1], out[2], nil
}

// parseBootID returns the trimmed boot ID, or "" when it is not a valid
// one (the probe then cannot tell reboots apart, which only costs a rate).
func parseBootID(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > MaxBootID || !reBootID.MatchString(s) {
		return ""
	}
	return s
}

// truncate shortens s for an error message.
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
