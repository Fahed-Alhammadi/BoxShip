package hostprobe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

var b1Clock = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// b1CopyTree copies a testdata proc tree into a temp dir (so tests can
// change it).
func b1CopyTree(t *testing.T, name string) string {
	t.Helper()
	dst := t.TempDir()
	src := filepath.Join("testdata", name)
	err := filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if fi.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func b1Local(hostProc, ownProc string) Probe {
	return NewLocal(LocalConfig{HostProc: hostProc, OwnProc: ownProc, Now: func() time.Time { return b1Clock }})
}

func TestLocalHostTree(t *testing.T) {
	p := b1Local("testdata/proc-host", "testdata/proc-container")
	c, err := p.Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := Counters{
		Time: b1Clock, Source: SourceHost, BootID: "7f3a1c2e-9b4d-4e8f-a6c5-1d2e3f405162", CPUs: 4,
		CPU:   CPUTimes{User: 10132153, Nice: 290696, System: 3084719, Idle: 46828483, IOWait: 16683, SoftIRQ: 25195, Steal: 175},
		Load1: 0.52, Load5: 0.58, Load15: 0.59,
		MemTotal: 16303428 << 10, MemAvail: 9876540 << 10, SwapTotal: 2097148 << 10, SwapFree: 1572860 << 10,
		Net: []NetIf{
			{Name: "eth0", Rx: 5368709120, Tx: 1073741824},
			{Name: "wlan0", Rx: 1048576, Tx: 524288},
		},
		Notes: []string{},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("counters\n got %+v\nwant %+v", c, want)
	}
	f, err := p.Facts(context.Background())
	if err != nil || !f.ProcMounted || f.GPUs == nil {
		t.Fatalf("facts %+v %v", f, err)
	}
}

func TestLocalContainerFallback(t *testing.T) {
	for _, hostProc := range []string{"", filepath.Join(t.TempDir(), "missing"), t.TempDir() /* exists, no stat */} {
		p := b1Local(hostProc, "testdata/proc-container")
		c, err := p.Counters(context.Background())
		if err != nil {
			t.Fatalf("%q: %v", hostProc, err)
		}
		if c.Source != SourceContainer || c.Net != nil || len(c.Notes) != 1 || c.Notes[0] != NoteNoHostProc {
			t.Fatalf("%q: %+v", hostProc, c)
		}
		if !strings.Contains(c.Notes[0], ComposeLine) {
			t.Fatalf("note does not name the compose line: %q", c.Notes[0])
		}
		if c.MemTotal != 8131204<<10 || c.SwapTotal != 0 || c.Load1 != 1.5 || c.CPUs != 4 {
			t.Fatalf("values %+v", c)
		}
		f, err := p.Facts(context.Background())
		if err != nil || f.ProcMounted {
			t.Fatalf("facts %+v %v", f, err)
		}
	}
	if _, err := b1Local("", "").Counters(context.Background()); err == nil {
		t.Fatal("no proc tree at all must fail")
	}
}

func TestLocalNetHidden(t *testing.T) {
	dir := b1CopyTree(t, "proc-host")
	if err := os.RemoveAll(filepath.Join(dir, "1")); err != nil {
		t.Fatal(err)
	}
	c, err := b1Local(dir, "testdata/proc-container").Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != SourceHost || c.Net != nil || len(c.Notes) != 1 || c.Notes[0] != NoteNetHidden {
		t.Fatalf("%+v", c)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		dir := b1CopyTree(t, "proc-host")
		dev := filepath.Join(dir, "1", "net", "dev")
		if err := os.Chmod(dev, 0); err != nil {
			t.Fatal(err)
		}
		c, err := b1Local(dir, "testdata/proc-container").Counters(context.Background())
		if err != nil || c.Net != nil || len(c.Notes) != 1 || c.Notes[0] != NoteNetHidden {
			t.Fatalf("permission denied: %+v %v", c, err)
		}
	}
}

func TestLocalHostileTree(t *testing.T) {
	c, err := b1Local("testdata/proc-hostile", "testdata/proc-container").Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Net) != MaxNetIfs || c.Net[0].Name != "eth0" || c.Net[MaxNetIfs-1].Name != fmt.Sprintf("eth%d", MaxNetIfs-1) {
		t.Fatalf("interfaces not capped: %d %v", len(c.Net), c.Net[len(c.Net)-1])
	}
	if c.BootID != "" {
		t.Fatalf("junk boot id kept: %q", c.BootID)
	}
	if c.MemAvail != c.MemTotal || c.SwapFree != 0 {
		t.Fatalf("available/free not capped: %+v", c)
	}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}

	// An oversized stat is refused (the host tree then counts as not
	// mounted, and the own tree's oversized stat fails the call).
	big := b1CopyTree(t, "proc-hostile")
	huge := strings.Repeat("cpu0 1 2 3 4 5 6 7 8\n", MaxProcFileBytes/20+10)
	if err := os.WriteFile(filepath.Join(big, "stat"), []byte("cpu 1 2 3 4\n"+huge), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b1Local("", big).Counters(context.Background()); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("oversized stat: %v", err)
	}
	if c, err := b1Local(big, "testdata/proc-container").Counters(context.Background()); err != nil || c.Source != SourceContainer {
		t.Fatalf("oversized host stat must fall back: %+v %v", c, err)
	}

	// Junk numbers are an error, never a made-up value.
	for file, body := range map[string]string{
		"stat":    "cpu 1 2 x 4\ncpu0 1 2 3 4\n",
		"meminfo": "MemTotal: lots kB\n",
		"loadavg": "NaN 1 1 1/1 1\n",
	} {
		dir := b1CopyTree(t, "proc-host")
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := b1Local("", dir).Counters(context.Background()); err == nil {
			t.Fatalf("junk %s accepted", file)
		}
	}
}

// os.Root refuses a "stat" that is a symbolic link out of the tree: the
// host tree then does not count, and nothing outside is read.
func TestLocalSymlinkOutsideRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "stat"), []byte("cpu 9 9 9 9\ncpu0 9 9 9 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := b1CopyTree(t, "proc-host")
	if err := os.Remove(filepath.Join(dir, "stat")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "stat"), filepath.Join(dir, "stat")); err != nil {
		t.Fatal(err)
	}
	c, err := b1Local(dir, "testdata/proc-container").Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != SourceContainer || c.CPU.User == 9 {
		t.Fatalf("followed a link out of the tree: %+v", c)
	}
	if _, err := b1Local("", dir).Counters(context.Background()); err == nil {
		t.Fatal("own tree with an escaping stat link must fail")
	}
}

func TestLocalCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := b1Local("testdata/proc-host", "")
	if _, err := p.Counters(ctx); err == nil {
		t.Fatal("canceled context")
	}
	if _, err := p.Facts(ctx); err == nil {
		t.Fatal("canceled context")
	}
}

func TestParseStatTable(t *testing.T) {
	cases := []struct {
		in   string
		cpus int
		ok   bool
	}{
		{"cpu 1 2 3 4\ncpu0 1 2 3 4\n", 1, true},
		{"cpu 1 2 3 4 5 6 7 8 9 10\ncpu0 1\ncpu1 1\n", 2, true},
		{"cpu 1 2 3\ncpu0 1 2 3 4\n", 0, false},    // short
		{"cpu0 1 2 3 4\n", 0, false},               // no aggregate line
		{"cpu 1 2 3 4\n", 0, false},                // no CPU lines
		{"cpu -1 2 3 4\ncpu0 1\n", 0, false},       // negative
		{"cpu 1 2 3 4\ncpuX 1\ncpu0 1\n", 1, true}, // cpuX is not a CPU
	}
	for _, c := range cases {
		_, n, err := parseStat([]byte(c.in))
		if (err == nil) != c.ok || (c.ok && n != c.cpus) {
			t.Errorf("%q: cpus %d err %v", c.in, n, err)
		}
	}
	var b strings.Builder
	b.WriteString("cpu 1 2 3 4\n")
	for i := range MaxCPUs + 1 {
		fmt.Fprintf(&b, "cpu%d 1 2 3 4\n", i)
	}
	if _, _, err := parseStat([]byte(b.String())); err == nil {
		t.Error("more than MaxCPUs accepted")
	}
}

func TestParseMeminfoFallbackAndBounds(t *testing.T) {
	m, err := parseMeminfo([]byte("MemTotal: 1000 kB\nMemFree: 100 kB\nBuffers: 50 kB\nCached: 200 kB\n"))
	if err != nil || m.Avail != 350<<10 || m.Total != 1000<<10 {
		t.Fatalf("old kernel %+v %v", m, err)
	}
	for _, in := range []string{
		"",
		"MemFree: 1 kB\n",
		"MemTotal: 0 kB\n",
		fmt.Sprintf("MemTotal: %d kB\n", uint64(MaxMemBytes>>10)+1),
		"MemTotal: 1 MB\n",
		"MemTotal: 1 kB extra\n",
	} {
		if _, err := parseMeminfo([]byte(in)); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestParseLoadavg(t *testing.T) {
	for _, in := range []string{"", "1 2", "1 2 Inf", "-1 0 0", "1e7 0 0", "a b c"} {
		if _, _, _, err := parseLoadavg([]byte(in)); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestParseNetDevFilter(t *testing.T) {
	in := "h1\nh2\n" +
		" lo: 1 0 0 0 0 0 0 0 1 0 0 0 0 0 0 0\n" +
		" eth0: 10 0 0 0 0 0 0 0 20 0 0 0 0 0 0 0\n" +
		" wg0: 30 0 0 0 0 0 0 0 40 0 0 0 0 0 0 0\n"
	for _, v := range []string{"veth9", "docker0", "br-abc", "virbr0", "cni0", "flannel.1", "cali123", "vxlan.calico", "tun0", "tap0"} {
		in += " " + v + ": 5 0 0 0 0 0 0 0 5 0 0 0 0 0 0 0\n"
	}
	got := parseNetDev([]byte(in))
	want := []NetIf{{Name: "eth0", Rx: 10, Tx: 20}, {Name: "wg0", Rx: 30, Tx: 40}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	if got := parseNetDev(nil); got == nil || len(got) != 0 {
		t.Fatalf("empty file must give an empty, non-nil list: %#v", got)
	}
}

func b1FuzzCounters(t *testing.T, b []byte) {
	if tm, cpus, err := parseStat(b); err == nil {
		c := Counters{Source: SourceHost, CPUs: cpus, CPU: tm, MemTotal: 1}
		if err := c.Check(); err != nil {
			t.Fatalf("stat result fails Check: %v", err)
		}
	}
	if m, err := parseMeminfo(b); err == nil {
		c := Counters{Source: SourceHost, CPUs: 1, MemTotal: m.Total, MemAvail: m.Avail, SwapTotal: m.SwapTotal, SwapFree: m.SwapFree}
		if err := c.Check(); err != nil {
			t.Fatalf("meminfo result fails Check: %v", err)
		}
	}
	c := Counters{Source: SourceHost, CPUs: 1, MemTotal: 1, Net: parseNetDev(b)}
	if err := c.Check(); err != nil {
		t.Fatalf("net/dev result fails Check: %v", err)
	}
}

func FuzzParseStat(f *testing.F) {
	f.Add([]byte("cpu 1 2 3 4\ncpu0 1 2 3 4\n"))
	f.Add([]byte("cpu  10132153 290696 3084719 46828483 16683 0 25195 175 0 0\ncpu0 1\n"))
	f.Fuzz(b1FuzzCounters)
}

func FuzzParseMeminfo(f *testing.F) {
	f.Add([]byte("MemTotal: 1000 kB\nMemAvailable: 2000 kB\nSwapTotal: 1 kB\nSwapFree: 3 kB\n"))
	f.Fuzz(b1FuzzCounters)
}

func FuzzParseNetDev(f *testing.F) {
	f.Add([]byte("h\nh\n eth0: 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16\n"))
	f.Add([]byte("a: 1 1 1 1 1 1 1 1 1 1 1 1 1 1 1 1\na: 2 2 2 2 2 2 2 2 2 2 2 2 2 2 2 2\n"))
	f.Fuzz(b1FuzzCounters)
}
