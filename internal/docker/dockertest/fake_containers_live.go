package dockertest

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// LiveState is the fake's state for the container detail page: top and
// stats (M2 plan Tasks 5 and 7). It is embedded in FakeAPI, so its exported
// fields are set as f.Field.
type LiveState struct {
	// TopResult is returned by ContainerTop.
	TopResult docker.Top
	// StatsSamples are streamed one per StatsTick (default 10 ms). After
	// the last one the stream ends with io.EOF (the container stopped),
	// unless StatsFollow is set: then it blocks until closed.
	StatsSamples []docker.StatsSample
	StatsTick    time.Duration
	StatsFollow  bool

	statsStreams []*StatsStream
}

// StatsStreams returns every stats stream handed out so far.
func (f *FakeAPI) StatsStreams() []*StatsStream {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*StatsStream(nil), f.statsStreams...)
}

// ContainerTop implements docker.API: TopResult, or Errs["ContainerTop"].
func (f *FakeAPI) ContainerTop(_ context.Context, id string) (docker.Top, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("top %s", id)
	if err := f.fail("ContainerTop"); err != nil {
		return docker.Top{}, err
	}
	if f.strict() && f.lookup(id) == nil {
		return docker.Top{}, noSuchContainer(id)
	}
	return f.TopResult, nil
}

// ContainerStats implements docker.API (Errs["ContainerStats"]).
func (f *FakeAPI) ContainerStats(ctx context.Context, id string) (docker.StatsStream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("stats %s", id)
	if err := f.fail("ContainerStats"); err != nil {
		return nil, err
	}
	if f.strict() && f.lookup(id) == nil {
		return nil, noSuchContainer(id)
	}
	tick := f.StatsTick
	if tick <= 0 {
		tick = 10 * time.Millisecond
	}
	s := &StatsStream{
		samples: append([]docker.StatsSample(nil), f.StatsSamples...),
		tick:    tick, follow: f.StatsFollow, ctx: ctx, done: make(chan struct{}),
	}
	f.statsStreams = append(f.statsStreams, s)
	return s, nil
}

// StatsStream is the fake's docker.StatsStream.
type StatsStream struct {
	mu      sync.Mutex
	samples []docker.StatsSample
	tick    time.Duration
	follow  bool
	ctx     context.Context
	done    chan struct{}
	closed  bool
}

// Next waits one tick and returns the next sample; io.EOF after the last
// (or blocks until closed when following).
func (s *StatsStream) Next() (docker.StatsSample, error) {
	select {
	case <-time.After(s.tick):
	case <-s.done:
		return docker.StatsSample{}, io.ErrClosedPipe
	case <-s.ctx.Done():
		return docker.StatsSample{}, s.ctx.Err()
	}
	s.mu.Lock()
	if len(s.samples) > 0 {
		v := s.samples[0]
		s.samples = s.samples[1:]
		s.mu.Unlock()
		return v, nil
	}
	follow := s.follow
	s.mu.Unlock()
	if !follow {
		return docker.StatsSample{}, io.EOF
	}
	select {
	case <-s.done:
		return docker.StatsSample{}, io.ErrClosedPipe
	case <-s.ctx.Done():
		return docker.StatsSample{}, s.ctx.Err()
	}
}

// Close implements docker.StatsStream.
func (s *StatsStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		close(s.done)
	}
	return nil
}

// Closed reports whether Close was called.
func (s *StatsStream) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}
