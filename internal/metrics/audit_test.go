package metrics

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/fahed-alhammadi/boxship/internal/docker/dockertest"
	"github.com/fahed-alhammadi/boxship/internal/hostprobe/probetest"
	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/settings"
)

// Security review regressions.

// Slow or hostile hosts cannot take the slots of a healthy one: every
// host is sampled at once with its own deadline, and the healthy host gets
// a row every tick after its baseline.
func TestSlowHostsDoNotStarveOthers(t *testing.T) {
	e := b1NewEnv(t)
	e.settings(func(s *settings.Server) { s.MetricsIntervalSeconds = 1 }) // host deadline 500 ms
	var slowIDs []string
	for i := range 8 {
		p := &probetest.FakeProbe{Delay: 10 * time.Second}
		p.SetCounters(b1Steps(b1Counters(1000, 500, 8000, 0, 0))...)
		id := fmt.Sprintf("%012d", i+1)
		slowIDs = append(slowIDs, id)
		e.addHost(id, p, &dockertest.FakeAPI{})
	}
	e.addHost("ffffffffffff", &b1Rising{}, &dockertest.FakeAPI{})
	for tick := range 4 {
		start := time.Now()
		e.tick()
		if d := time.Since(start); d > 5*time.Second { // slow hosts take 10 s; CI under -race is slow
			t.Fatalf("tick %d took %v", tick, d)
		}
		if n := len(e.hostRows("ffffffffffff")); n != tick {
			t.Fatalf("tick %d: good host has %d rows", tick, n)
		}
		e.clock.Add(time.Second)
	}
	e.c.mu.Lock()
	defer e.c.mu.Unlock()
	for _, id := range slowIDs {
		if !e.c.missed[id] {
			t.Fatalf("%s not marked as missed", id)
		}
	}
	if e.c.missed["ffffffffffff"] {
		t.Fatal("good host marked as missed")
	}
}

// Notes keep printable characters only: no format, bidi, separator,
// invisible or tag characters.
func TestCleanNoteDropsInvisibleCharacters(t *testing.T) {
	bad := []rune{0x200f, 0x2028, 0x2029, 0x061c, 0x200b, 0xfeff, 0xe0041, 0x202e, 0x2066, 0x00ad, 0x1b, 0x7f, 0x85, 0xfffd}
	in := "disk usage could not be measured: ok" + string(bad) + " fine"
	out := cleanNote(in)
	for _, r := range out {
		if !unicode.IsPrint(r) || r == 0xfffd {
			t.Fatalf("kept %U in %q", r, out)
		}
	}
	if !strings.HasPrefix(out, "disk usage could not be measured: ok") || !strings.HasSuffix(out, "fine") {
		t.Fatalf("text lost: %q", out)
	}
	if got := cleanNote("GPU é ü 日本"); got != "GPU é ü 日本" {
		t.Fatalf("printable text changed: %q", got)
	}
}

// One user may hold at most MaxLivePerUser live views of a host.
func TestLivePerUserCap(t *testing.T) {
	e, _ := b1LiveEnv(t)
	var cancels []func()
	defer func() {
		for _, c := range cancels {
			c()
		}
	}()
	for i := range MaxLivePerUser {
		_, c, err := e.c.LiveUser(hosts.LocalID, 7)
		if err != nil {
			t.Fatalf("view %d: %v", i, err)
		}
		cancels = append(cancels, c)
	}
	if _, _, err := e.c.LiveUser(hosts.LocalID, 7); !errors.Is(err, ErrBusy) {
		t.Fatalf("ninth view: %v", err)
	}
	// Another user, and the same user on another host, still get one.
	_, c, err := e.c.LiveUser(hosts.LocalID, 8)
	if err != nil {
		t.Fatalf("other user: %v", err)
	}
	cancels = append(cancels, c)
	_, c, err = e.c.LiveUser("aaaaaaaaaaaa", 7)
	if err != nil {
		t.Fatalf("other host: %v", err)
	}
	cancels = append(cancels, c)
	// A view that ends frees its slot.
	cancels[0]()
	_, c, err = e.c.LiveUser(hosts.LocalID, 7)
	if err != nil {
		t.Fatalf("after one ended: %v", err)
	}
	cancels = append(cancels, c)
	// Live (no user) is only bound by the host and total caps.
	for range MaxLivePerHost - MaxLivePerUser - 1 {
		_, c, err := e.c.LiveUser(hosts.LocalID, 0)
		if err != nil {
			t.Fatal(err)
		}
		cancels = append(cancels, c)
	}
	if _, _, err := e.c.LiveUser(hosts.LocalID, 0); !errors.Is(err, ErrBusy) {
		t.Fatalf("host cap: %v", err)
	}
}
