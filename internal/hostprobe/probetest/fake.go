// Package probetest provides a scripted hostprobe.Probe for tests.
package probetest

import (
	"context"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hostprobe"
)

// FakeProbe answers from scripts. Each Counters call returns the next entry
// of CountersSeq (the last one repeats); an entry's Err, when set, is
// returned instead of its counters. Facts works the same with FactsSeq.
// Delay is waited before every answer (cut short with the context's error
// when ctx ends). Fields may be changed between calls under Lock/Unlock or
// with the setters.
type FakeProbe struct {
	mu          sync.Mutex
	CountersSeq []CountersStep
	FactsSeq    []FactsStep
	Delay       time.Duration

	counterCalls int
	factCalls    int
}

// CountersStep is one scripted Counters answer.
type CountersStep struct {
	Counters hostprobe.Counters
	Err      error
}

// FactsStep is one scripted Facts answer.
type FactsStep struct {
	Facts hostprobe.Facts
	Err   error
}

var _ hostprobe.Probe = (*FakeProbe)(nil)

// New returns a probe that always answers c and f.
func New(c hostprobe.Counters, f hostprobe.Facts) *FakeProbe {
	return &FakeProbe{CountersSeq: []CountersStep{{Counters: c}}, FactsSeq: []FactsStep{{Facts: f}}}
}

// Lock and Unlock guard the exported fields.
func (p *FakeProbe) Lock()   { p.mu.Lock() }
func (p *FakeProbe) Unlock() { p.mu.Unlock() }

// SetCounters replaces the Counters script (and restarts it).
func (p *FakeProbe) SetCounters(steps ...CountersStep) {
	p.mu.Lock()
	p.CountersSeq, p.counterCalls = steps, 0
	p.mu.Unlock()
}

// SetFacts replaces the Facts script (and restarts it).
func (p *FakeProbe) SetFacts(steps ...FactsStep) {
	p.mu.Lock()
	p.FactsSeq, p.factCalls = steps, 0
	p.mu.Unlock()
}

// CountersCalls and FactsCalls count the calls since the script was set.
func (p *FakeProbe) CountersCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.counterCalls
}

// FactsCalls counts the Facts calls since the script was set.
func (p *FakeProbe) FactsCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.factCalls
}

func wait(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Counters implements hostprobe.Probe.
func (p *FakeProbe) Counters(ctx context.Context) (hostprobe.Counters, error) {
	p.mu.Lock()
	i := p.counterCalls
	p.counterCalls++
	var step CountersStep
	if n := len(p.CountersSeq); n > 0 {
		step = p.CountersSeq[min(i, n-1)]
	} else {
		step.Err = hostprobe.ErrUnavailable
	}
	d := p.Delay
	p.mu.Unlock()
	if err := wait(ctx, d); err != nil {
		return hostprobe.Counters{}, err
	}
	if step.Err != nil {
		return hostprobe.Counters{}, step.Err
	}
	c := step.Counters
	c.Net = append([]hostprobe.NetIf(nil), c.Net...)
	c.Notes = append([]string(nil), c.Notes...)
	return c, nil
}

// Facts implements hostprobe.Probe.
func (p *FakeProbe) Facts(ctx context.Context) (hostprobe.Facts, error) {
	p.mu.Lock()
	i := p.factCalls
	p.factCalls++
	var step FactsStep
	if n := len(p.FactsSeq); n > 0 {
		step = p.FactsSeq[min(i, n-1)]
	} else {
		step.Err = hostprobe.ErrUnavailable
	}
	d := p.Delay
	p.mu.Unlock()
	if err := wait(ctx, d); err != nil {
		return hostprobe.Facts{}, err
	}
	if step.Err != nil {
		return hostprobe.Facts{}, step.Err
	}
	f := step.Facts
	f.GPUs = append([]hostprobe.GPU(nil), f.GPUs...)
	return f, nil
}

// HostCounters returns valid counters for tests: source "host", 4 CPUs,
// 8 GiB memory (half available), 2 GiB swap (all free), eth0.
func HostCounters() hostprobe.Counters {
	return hostprobe.Counters{
		Time:     time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		Source:   hostprobe.SourceHost,
		BootID:   "0b5e5c1e-1d1a-4b5e-9a49-3f0c1d2e3f40",
		CPUs:     4,
		CPU:      hostprobe.CPUTimes{User: 1000, System: 500, Idle: 8000, IOWait: 100},
		Load1:    0.5,
		Load5:    0.4,
		Load15:   0.3,
		MemTotal: 8 << 30, MemAvail: 4 << 30, SwapTotal: 2 << 30, SwapFree: 2 << 30,
		Net: []hostprobe.NetIf{{Name: "eth0", Rx: 1 << 20, Tx: 1 << 19}},
	}
}
