package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRollbacksReplaceAndExpire(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	t0 := time.Unix(1_800_000_000, 0).UTC()
	r := RollbackRow{HostID: "local", Kind: RollbackContainer, Target: "web", ImageRef: "docker.io/library/nginx:1",
		OldImageID: "sha256:old", NewImageID: "sha256:new", NewDigest: "sha256:d1",
		RollbackTag: "boxship-rollback:c.web", CreatedAt: t0}
	id1, err := s.PutRollback(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.RollbackFor(ctx, "local", RollbackContainer, "web", "")
	if err != nil || got.ID != id1 || got.OldImageID != "sha256:old" || !got.CreatedAt.Equal(t0) || got.RollbackTag != r.RollbackTag {
		t.Fatalf("got %+v %v", got, err)
	}
	// Same (host, kind, target, service): replaced.
	r2 := r
	r2.OldImageID, r2.NewImageID, r2.CreatedAt = "sha256:new", "sha256:newer", t0.Add(time.Hour)
	id2, err := s.PutRollback(ctx, r2)
	if err != nil || id2 == id1 {
		t.Fatalf("replace: %d %v", id2, err)
	}
	if all, err := s.Rollbacks(ctx, "local"); err != nil || len(all) != 1 || all[0].ID != id2 {
		t.Fatalf("old record still there: %+v %v", all, err)
	}
	// Stack services are separate records.
	for _, svc := range []string{"app", "db"} {
		if _, err := s.PutRollback(ctx, RollbackRow{HostID: "local", Kind: RollbackStack, Target: "blog", Service: svc,
			ImageRef: "x:1", OldImageID: "o", NewImageID: "n", NewDigest: "d", RollbackTag: "t." + svc, CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.Rollbacks(ctx, "local")
	if len(all) != 3 || all[0].Kind != RollbackContainer || all[1].Service != "app" || all[2].Service != "db" {
		t.Fatalf("rollbacks %+v", all)
	}
	tags, _ := s.RollbackTags(ctx, "local")
	if len(tags) != 3 || !tags["t.app"] || !tags["boxship-rollback:c.web"] {
		t.Fatalf("tags %v", tags)
	}
	exp, err := s.ExpiredRollbacks(ctx, t0.Add(time.Minute).Unix())
	if err != nil || len(exp) != 2 {
		t.Fatalf("expired %+v %v", exp, err)
	}
	if err := s.DeleteRollback(ctx, id2); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRollback(ctx, id2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
	if _, err := s.PutRollback(ctx, RollbackRow{HostID: "local", Kind: "volume", Target: "x", CreatedAt: t0}); err == nil {
		t.Fatal("bad kind accepted")
	}
}
