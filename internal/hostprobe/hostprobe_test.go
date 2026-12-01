package hostprobe_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
)

func TestUnsupportedProbe(t *testing.T) {
	ctx := context.Background()
	p := hostprobe.Unsupported("BoxShip is not running on Linux here")
	if _, err := p.Counters(ctx); !errors.Is(err, hostprobe.ErrUnavailable) || err.Error() != "BoxShip is not running on Linux here" {
		t.Fatalf("counters: %v", err)
	}
	if _, err := p.Facts(ctx); !errors.Is(err, hostprobe.ErrUnavailable) {
		t.Fatalf("facts: %v", err)
	}
	if _, err := hostprobe.Unsupported("").Counters(ctx); err == nil || err.Error() != hostprobe.ErrUnavailable.Error() {
		t.Fatalf("empty reason: %v", err)
	}
	if errors.Is(hostprobe.ErrNotSupported, hostprobe.ErrUnavailable) {
		t.Fatal("old agent and unavailable must be told apart")
	}
}

func TestCountersCheck(t *testing.T) {
	if err := probetest.HostCounters().Check(); err != nil {
		t.Fatalf("valid counters refused: %v", err)
	}
	ifs := func(n int) []hostprobe.NetIf {
		out := make([]hostprobe.NetIf, n)
		for i := range out {
			out[i] = hostprobe.NetIf{Name: fmt.Sprintf("eth%d", i)}
		}
		return out
	}
	cases := []struct {
		name string
		mod  func(*hostprobe.Counters)
		ok   bool
	}{
		{"container source", func(c *hostprobe.Counters) { c.Source = hostprobe.SourceContainer; c.Net = nil }, true},
		{"empty boot id", func(c *hostprobe.Counters) { c.BootID = "" }, true},
		{"1 cpu", func(c *hostprobe.Counters) { c.CPUs = 1 }, true},
		{"1024 cpus", func(c *hostprobe.Counters) { c.CPUs = 1024 }, true},
		{"32 interfaces", func(c *hostprobe.Counters) { c.Net = ifs(32) }, true},
		{"8 notes", func(c *hostprobe.Counters) { c.Notes = make([]string, 8) }, true},
		{"max memory", func(c *hostprobe.Counters) { c.MemTotal, c.MemAvail = 1<<50, 1<<50 }, true},
		{"max load", func(c *hostprobe.Counters) { c.Load15 = 1e6 }, true},
		{"vpn interface", func(c *hostprobe.Counters) { c.Net = []hostprobe.NetIf{{Name: "wg0"}, {Name: "eth0.10@eth0"}} }, true},

		{"unknown source", func(c *hostprobe.Counters) { c.Source = "guess" }, false},
		{"empty source", func(c *hostprobe.Counters) { c.Source = "" }, false},
		{"0 cpus", func(c *hostprobe.Counters) { c.CPUs = 0 }, false},
		{"1025 cpus", func(c *hostprobe.Counters) { c.CPUs = 1025 }, false},
		{"negative load", func(c *hostprobe.Counters) { c.Load1 = -0.1 }, false},
		{"NaN load", func(c *hostprobe.Counters) { c.Load5 = math.NaN() }, false},
		{"Inf load", func(c *hostprobe.Counters) { c.Load1 = math.Inf(1) }, false},
		{"huge load", func(c *hostprobe.Counters) { c.Load15 = 1e6 + 1 }, false},
		{"memory over 2^50", func(c *hostprobe.Counters) { c.MemTotal = 1<<50 + 1 }, false},
		{"swap over 2^50", func(c *hostprobe.Counters) { c.SwapTotal = 1<<50 + 1; c.SwapFree = 0 }, false},
		{"available > total", func(c *hostprobe.Counters) { c.MemAvail = c.MemTotal + 1 }, false},
		{"swap free > total", func(c *hostprobe.Counters) { c.SwapFree = c.SwapTotal + 1 }, false},
		{"33 interfaces", func(c *hostprobe.Counters) { c.Net = ifs(33) }, false},
		{"empty interface name", func(c *hostprobe.Counters) { c.Net = []hostprobe.NetIf{{Name: ""}} }, false},
		{"long interface name", func(c *hostprobe.Counters) { c.Net = []hostprobe.NetIf{{Name: strings.Repeat("e", 16)}} }, false},
		{"interface name with slash", func(c *hostprobe.Counters) { c.Net = []hostprobe.NetIf{{Name: "../x"}} }, false},
		{"interface name with markup", func(c *hostprobe.Counters) { c.Net = []hostprobe.NetIf{{Name: "<b>"}} }, false},
		{"duplicate interface", func(c *hostprobe.Counters) { c.Net = []hostprobe.NetIf{{Name: "eth0"}, {Name: "eth0"}} }, false},
		{"9 notes", func(c *hostprobe.Counters) { c.Notes = make([]string, 9) }, false},
		{"long note", func(c *hostprobe.Counters) { c.Notes = []string{strings.Repeat("n", 257)} }, false},
		{"note with control", func(c *hostprobe.Counters) { c.Notes = []string{"a\x1b[31m"} }, false},
		{"note with newline", func(c *hostprobe.Counters) { c.Notes = []string{"a\nb"} }, false},
		{"note invalid utf8", func(c *hostprobe.Counters) { c.Notes = []string{"\xff"} }, false},
		{"boot id junk", func(c *hostprobe.Counters) { c.BootID = "<script>" }, false},
		{"boot id long", func(c *hostprobe.Counters) { c.BootID = strings.Repeat("a", 65) }, false},
	}
	for _, c := range cases {
		v := probetest.HostCounters()
		c.mod(&v)
		err := v.Check()
		if c.ok && err != nil {
			t.Errorf("%s: refused: %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}

func TestFactsCheck(t *testing.T) {
	gpu := func(i int) hostprobe.GPU {
		return hostprobe.GPU{Index: i, UUID: fmt.Sprintf("GPU-%08x-1d1a-4b5e-9a49-3f0c1d2e3f40", i), Model: "NVIDIA GeForce RTX 4090", BusID: "00000000:01:00.0"}
	}
	many := func(n int) []hostprobe.GPU {
		out := make([]hostprobe.GPU, n)
		for i := range out {
			out[i] = gpu(i % hostprobe.MaxGPUs)
		}
		return out
	}
	for _, f := range []hostprobe.Facts{{}, {ProcMounted: true}, {GPUs: many(16)}} {
		if err := f.Check(); err != nil {
			t.Errorf("%+v refused: %v", f, err)
		}
	}
	bad := []func(*hostprobe.GPU){
		func(g *hostprobe.GPU) { g.Index = -1 },
		func(g *hostprobe.GPU) { g.Index = 16 },
		func(g *hostprobe.GPU) { g.UUID = "GPU-short" },
		func(g *hostprobe.GPU) { g.UUID = "" },
		func(g *hostprobe.GPU) { g.BusID = "" },
		func(g *hostprobe.GPU) { g.BusID = "01:00.0;rm" },
		func(g *hostprobe.GPU) { g.Model = strings.Repeat("m", 129) },
		func(g *hostprobe.GPU) { g.Model = "bad\x00model" },
	}
	for i, mod := range bad {
		g := gpu(0)
		mod(&g)
		if err := (hostprobe.Facts{GPUs: []hostprobe.GPU{g}}).Check(); err == nil {
			t.Errorf("bad GPU %d accepted: %+v", i, g)
		}
	}
	if err := (hostprobe.Facts{GPUs: many(17)}).Check(); err == nil {
		t.Error("17 GPUs accepted")
	}
}

func TestCPUTimesHelpers(t *testing.T) {
	c := hostprobe.CPUTimes{User: 1, Nice: 2, System: 3, Idle: 4, IOWait: 5, IRQ: 6, SoftIRQ: 7, Steal: 8}
	if c.Total() != 36 || c.IdleAll() != 9 {
		t.Fatalf("total %d idle %d", c.Total(), c.IdleAll())
	}
	big := hostprobe.CPUTimes{User: math.MaxUint64, Idle: math.MaxUint64, IOWait: 1}
	if big.Total() != math.MaxUint64 || big.IdleAll() != math.MaxUint64 {
		t.Fatal("not saturating")
	}
}

func TestFakeProbe(t *testing.T) {
	ctx := context.Background()
	c1, c2 := probetest.HostCounters(), probetest.HostCounters()
	c2.CPU.User += 100
	boom := errors.New("boom")
	p := &probetest.FakeProbe{CountersSeq: []probetest.CountersStep{{Counters: c1}, {Err: boom}, {Counters: c2}}}
	if got, err := p.Counters(ctx); err != nil || got.CPU != c1.CPU {
		t.Fatalf("1: %+v %v", got, err)
	}
	if _, err := p.Counters(ctx); !errors.Is(err, boom) {
		t.Fatalf("2: %v", err)
	}
	for range 2 {
		if got, err := p.Counters(ctx); err != nil || got.CPU != c2.CPU {
			t.Fatalf("3+: %+v %v", got, err)
		}
	}
	if p.CountersCalls() != 4 {
		t.Fatalf("calls %d", p.CountersCalls())
	}
	// The answer is a copy: changing it does not change the script.
	got, _ := p.Counters(ctx)
	got.Net[0].Name = "changed"
	if again, _ := p.Counters(ctx); again.Net[0].Name != "eth0" {
		t.Fatal("script shared with the caller")
	}
	if _, err := p.Facts(ctx); !errors.Is(err, hostprobe.ErrUnavailable) {
		t.Fatalf("no facts script: %v", err)
	}
	p.SetFacts(probetest.FactsStep{Facts: hostprobe.Facts{ProcMounted: true}})
	if f, err := p.Facts(ctx); err != nil || !f.ProcMounted || p.FactsCalls() != 1 {
		t.Fatalf("facts %+v %v", f, err)
	}
	p.Lock()
	p.Delay = time.Hour
	p.Unlock()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := p.Counters(cctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("delay: %v", err)
	}
	if f := probetest.New(c1, hostprobe.Facts{}); f.CountersCalls() != 0 {
		t.Fatal("New")
	}
}
