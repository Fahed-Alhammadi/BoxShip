package store

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestBrandAssetsCRUD(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()
	got, err := s.GetBrandAssets(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	admin, err := s.CreateUser(ctx, "admin", "x", true)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	logo := BrandAssetRow{Kind: "logo", Data: []byte("png-1"), SHA256: "aa", Width: 64, Height: 32, UpdatedAt: at, UpdatedBy: admin.ID}
	if err := s.PutBrandAsset(ctx, logo); err != nil {
		t.Fatal(err)
	}
	fav := BrandAssetRow{Kind: "favicon", Data: []byte("png-2"), SHA256: "bb", Width: 32, Height: 32, UpdatedAt: at}
	if err := s.PutBrandAsset(ctx, fav); err != nil {
		t.Fatal(err)
	}
	// Replace the logo.
	logo.Data, logo.SHA256, logo.Width = []byte("png-3"), "cc", 128
	if err := s.PutBrandAsset(ctx, logo); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetBrandAssets(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v %v", got, err)
	}
	if got[0].Kind != "favicon" || got[0].UpdatedBy != 0 || !bytes.Equal(got[0].Data, []byte("png-2")) {
		t.Errorf("favicon %+v", got[0])
	}
	if got[1].Kind != "logo" || got[1].SHA256 != "cc" || got[1].Width != 128 || got[1].Height != 32 ||
		!got[1].UpdatedAt.Equal(at) || got[1].UpdatedBy != admin.ID || !bytes.Equal(got[1].Data, []byte("png-3")) {
		t.Errorf("logo %+v", got[1])
	}
	// The kind CHECK holds.
	if err := s.PutBrandAsset(ctx, BrandAssetRow{Kind: "banner", Data: []byte("x"), UpdatedAt: at}); err == nil {
		t.Error("unknown kind stored")
	}
	if err := s.DeleteBrandAsset(ctx, "logo"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBrandAsset(ctx, "logo"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	got, _ = s.GetBrandAssets(ctx)
	if len(got) != 1 || got[0].Kind != "favicon" {
		t.Fatalf("after delete %v", got)
	}
}
