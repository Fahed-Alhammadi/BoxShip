package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"
)

func b2Hash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func b2AgentHost(t *testing.T, s *Store, id, name string) {
	t.Helper()
	if _, err := s.CreateHost(context.Background(), id, name); err != nil {
		t.Fatal(err)
	}
}

func TestEnrolAgentPinsKeyAndClearsToken(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b2AgentHost(t, s, "aaaaaaaaaaaa", "nas")
	now := time.Now().UTC()
	if err := s.SetJoinToken(ctx, "aaaaaaaaaaaa", b2Hash("tok"), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	h, err := s.HostByID(ctx, "aaaaaaaaaaaa")
	if err != nil || h.JoinTokenExpiresAt == nil || h.HasKey {
		t.Fatalf("pending host %+v %v", h, err)
	}
	if got, err := s.HostByJoinToken(ctx, b2Hash("tok")); err != nil || got.ID != "aaaaaaaaaaaa" {
		t.Fatalf("by token %+v %v", got, err)
	}
	pub := bytes.Repeat([]byte{7}, 32)
	h, err = s.EnrolAgent(ctx, b2Hash("tok"), pub, now)
	if err != nil {
		t.Fatal(err)
	}
	if h.ID != "aaaaaaaaaaaa" || !h.HasKey || !bytes.Equal(h.AgentPublicKey, pub) || h.JoinTokenExpiresAt != nil || h.EnrolledAt == nil {
		t.Fatalf("enrolled %+v", h)
	}
	// Single use.
	if _, err := s.EnrolAgent(ctx, b2Hash("tok"), bytes.Repeat([]byte{8}, 32), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second use: %v", err)
	}
	if _, err := s.HostByJoinToken(ctx, b2Hash("tok")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("token still there: %v", err)
	}
	got, err := s.HostByAgentKey(ctx, pub)
	if err != nil || got.ID != "aaaaaaaaaaaa" {
		t.Fatalf("by key %+v %v", got, err)
	}
	if _, err := s.HostByAgentKey(ctx, bytes.Repeat([]byte{9}, 32)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
}

func TestEnrolAgentExpiredUnknownAndKeyReuse(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b2AgentHost(t, s, "aaaaaaaaaaaa", "a")
	b2AgentHost(t, s, "bbbbbbbbbbbb", "b")
	now := time.Now().UTC()
	_ = s.SetJoinToken(ctx, "aaaaaaaaaaaa", b2Hash("a"), now.Add(time.Hour))
	_ = s.SetJoinToken(ctx, "bbbbbbbbbbbb", b2Hash("b"), now.Add(time.Hour))
	if _, err := s.EnrolAgent(ctx, b2Hash("a"), []byte("k"), now.Add(2*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := s.EnrolAgent(ctx, b2Hash("nope"), []byte("k"), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	pub := bytes.Repeat([]byte{1}, 32)
	if _, err := s.EnrolAgent(ctx, b2Hash("a"), pub, now); err != nil {
		t.Fatal(err)
	}
	// The same key cannot be pinned for a second host.
	if _, err := s.EnrolAgent(ctx, b2Hash("b"), pub, now); !errors.Is(err, ErrConflict) {
		t.Fatalf("key reuse: %v", err)
	}
	// ... and host b's token is still usable with another key.
	if _, err := s.EnrolAgent(ctx, b2Hash("b"), bytes.Repeat([]byte{2}, 32), now); err != nil {
		t.Fatalf("b after conflict: %v", err)
	}
	// The local host never gets a token.
	if err := s.SetJoinToken(ctx, LocalHostID, b2Hash("l"), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("local token: %v", err)
	}
	if err := s.SetJoinToken(ctx, "zzzzzzzzzzzz", b2Hash("z"), now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown host token: %v", err)
	}
}

func TestEnrolAgentConcurrentSameToken(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b2AgentHost(t, s, "aaaaaaaaaaaa", "nas")
	now := time.Now().UTC()
	_ = s.SetJoinToken(ctx, "aaaaaaaaaaaa", b2Hash("tok"), now.Add(time.Hour))
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.EnrolAgent(ctx, b2Hash("tok"), bytes.Repeat([]byte{byte(i + 1)}, 32), now)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ErrNotFound) {
			t.Fatalf("unexpected: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d agents enrolled with one token", ok)
	}
}

func TestRepairRevokesKeyAndFirstAddr(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b2AgentHost(t, s, "aaaaaaaaaaaa", "nas")
	now := time.Now().UTC()
	_ = s.SetJoinToken(ctx, "aaaaaaaaaaaa", b2Hash("t1"), now.Add(time.Hour))
	pub := bytes.Repeat([]byte{1}, 32)
	if _, err := s.EnrolAgent(ctx, b2Hash("t1"), pub, now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAgentConnect(ctx, "aaaaaaaaaaaa", "0.3.0", "nas-1", "198.51.100.1", now); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAgentConnect(ctx, "aaaaaaaaaaaa", "0.3.1", "nas-1", "198.51.100.2", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	h, _ := s.HostByID(ctx, "aaaaaaaaaaaa")
	if h.FirstAddr != "198.51.100.1" || h.LastAddr != "198.51.100.2" || h.AgentVersion != "0.3.1" || h.AgentHostname != "nas-1" ||
		h.LastSeenAt == nil || !h.LastSeenAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("after connects %+v", h)
	}
	if err := s.RecordAgentSeen(ctx, "aaaaaaaaaaaa", now.Add(2*time.Minute), "agent 1.0.0 / server 0.3.0: update"); err != nil {
		t.Fatal(err)
	}
	h, _ = s.HostByID(ctx, "aaaaaaaaaaaa")
	if h.LastError == "" || !h.LastSeenAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("after seen %+v", h)
	}
	// Re-pair: new token, key revoked, first address and error cleared.
	if err := s.SetJoinToken(ctx, "aaaaaaaaaaaa", b2Hash("t2"), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	h, _ = s.HostByID(ctx, "aaaaaaaaaaaa")
	if h.HasKey || h.FirstAddr != "" || h.LastError != "" || h.EnrolledAt != nil || h.JoinTokenExpiresAt == nil {
		t.Fatalf("after re-pair %+v", h)
	}
	if _, err := s.HostByAgentKey(ctx, pub); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old key still pinned: %v", err)
	}
	// A clean disconnect clears the error.
	_ = s.RecordAgentSeen(ctx, "aaaaaaaaaaaa", now, "x")
	_ = s.RecordAgentSeen(ctx, "aaaaaaaaaaaa", now, "")
	if h, _ = s.HostByID(ctx, "aaaaaaaaaaaa"); h.LastError != "" {
		t.Fatalf("error not cleared: %q", h.LastError)
	}
}

func TestHostAccessListsUsersAndTeams(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	b2AgentHost(t, s, "aaaaaaaaaaaa", "nas")
	bob := mustUser(t, s, "bob", false)
	amy := mustUser(t, s, "amy", false)
	cid := mustUser(t, s, "cid", false)
	mustExec(t, s, `INSERT INTO host_users VALUES ('aaaaaaaaaaaa', ?)`, bob.ID)
	ops := addTeam(t, s, "ops")
	empty := addTeam(t, s, "empty")
	addTeam(t, s, "unrelated")
	mustExec(t, s, `INSERT INTO team_members VALUES (?, ?), (?, ?)`, ops, cid.ID, ops, amy.ID)
	mustExec(t, s, `INSERT INTO host_teams VALUES ('aaaaaaaaaaaa', ?), ('aaaaaaaaaaaa', ?)`, ops, empty)
	users, teams, err := s.HostAccess(ctx, "aaaaaaaaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || users[0].Username != "bob" {
		t.Fatalf("users %+v", users)
	}
	if len(teams) != 2 || teams[0].Name != "empty" || len(teams[0].Members) != 0 ||
		teams[1].Name != "ops" || len(teams[1].Members) != 2 || teams[1].Members[0].Username != "amy" {
		t.Fatalf("teams %+v", teams)
	}
	users, teams, err = s.HostAccess(ctx, LocalHostID)
	if err != nil || users == nil || teams == nil || len(users)+len(teams) != 0 {
		t.Fatalf("local %+v %+v %v", users, teams, err)
	}
}
