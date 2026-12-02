package store

import (
	"context"
	"testing"
	"time"
)

func TestAutoUpdates(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	if err := s.SetAuto(ctx, "local", AutoContainer, "web", 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAuto(ctx, "local", AutoContainer, "web", 0); err != nil {
		t.Fatalf("second set: %v", err)
	}
	if err := s.SetAuto(ctx, "local", AutoStack, "blog", 0); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_800_000_000, 0).UTC()
	if err := s.AutoFailed(ctx, "local", AutoContainer, "web", "sha256:abc", at); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Autos(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Target != "web" || rows[0].FailedKey != "sha256:abc" || rows[0].FailedAt == nil || !rows[0].FailedAt.Equal(at) ||
		rows[1].Kind != AutoStack || rows[1].FailedAt != nil {
		t.Fatalf("rows %+v", rows)
	}
	if err := s.AutoFailed(ctx, "local", AutoContainer, "web", "", at); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearAuto(ctx, "local", AutoStack, "blog"); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.Autos(ctx, "local")
	if len(rows) != 1 || rows[0].FailedKey != "" || rows[0].FailedAt != nil {
		t.Fatalf("after clear %+v", rows)
	}
}
