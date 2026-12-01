package settings

import (
	"context"
	"testing"
	"time"
)

func TestUpdatesDefaultsAndHelpers(t *testing.T) {
	d := Defaults()
	if !d.UpdatesCheckEnabled || d.UpdatesCheckHours != 6 || d.UpdatesHubThroughEngine ||
		d.UpdatesHealthSeconds != 60 || d.UpdatesStableSeconds != 10 || d.UpdatesKeepRollbackDays != 7 ||
		!d.SelfUpdateDownload || d.SelfUpdateHealthSeconds != 120 {
		t.Fatalf("defaults %+v", d)
	}
	if d.UpdatesInterval() != 6*time.Hour || d.UpdatesHealth() != time.Minute || d.UpdatesStable() != 10*time.Second ||
		d.UpdatesKeepRollback() != 7*24*time.Hour || d.SelfUpdateHealth() != 2*time.Minute {
		t.Fatalf("helpers %v %v %v %v %v", d.UpdatesInterval(), d.UpdatesHealth(), d.UpdatesStable(),
			d.UpdatesKeepRollback(), d.SelfUpdateHealth())
	}
	d.UpdatesKeepRollbackDays = 0
	if d.UpdatesKeepRollback() != 0 {
		t.Fatal("0 must mean remove at once")
	}
	for name, want := range map[string][2]int{
		"updatesCheckHours": {1, 168}, "updatesHealthSeconds": {10, 600}, "updatesStableSeconds": {0, 120},
		"updatesKeepRollbackDays": {0, 90}, "selfUpdateHealthSeconds": {30, 600},
	} {
		if Bounds[name] != want {
			t.Errorf("bounds %s = %v, want %v", name, Bounds[name], want)
		}
	}
}

func TestUpdatesSettingsRoundTrip(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := Defaults()
	v.UpdatesCheckEnabled = false
	v.UpdatesHubThroughEngine = true
	v.SelfUpdateDownload = false
	v.UpdatesCheckHours = 168
	v.UpdatesKeepRollbackDays = 0
	if err := s.Update(ctx, v); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.GetSettings(ctx, "server.")
	if rows["server.updatesCheckEnabled"] != "false" || rows["server.updatesHubThroughEngine"] != "true" ||
		rows["server.updatesCheckHours"] != "168" || rows["server.selfUpdateDownload"] != "false" {
		t.Fatalf("stored rows %v", rows)
	}
	s2, _ := New(ctx, st, nil)
	if s2.Get() != v {
		t.Fatalf("reloaded %+v, want %+v", s2.Get(), v)
	}
	bad := v
	bad.SelfUpdateHealthSeconds = 29
	if fe, ok := s.Update(ctx, bad).(*FieldError); !ok || fe.Field != "selfUpdateHealthSeconds" {
		t.Fatalf("got %v", fe)
	}
	if s.Get() != v {
		t.Fatal("invalid update applied")
	}
}

// TestOldM5RowsStillLoad: a database written by a Milestone 5 server (only
// its keys) gets the Milestone 6 defaults and keeps its own values.
func TestOldM5RowsStillLoad(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutSettings(ctx, map[string]string{
		"server.sessionTtlHours": "24", "server.logLevel": `"warn"`,
		"server.stackDeployTimeoutMinutes": "30", "server.fetchPrivateNetworks": "true",
		"server.metricsEnabled": "false", "server.metricsIntervalSeconds": "120",
	}); err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.SessionTTLHours, want.LogLevel, want.StackDeployTimeoutMinutes, want.FetchPrivateNetworks = 24, "warn", 30, true
	want.MetricsEnabled, want.MetricsIntervalSeconds = false, 120
	if s.Get() != want {
		t.Fatalf("got %+v, want %+v", s.Get(), want)
	}
	// Corrupt Milestone 6 rows fall back to their defaults.
	if err := st.PutSettings(ctx, map[string]string{"server.updatesCheckHours": "0", "server.selfUpdateDownload": `"no"`}); err != nil {
		t.Fatal(err)
	}
	s2, _ := New(ctx, st, nil)
	if s2.Get().UpdatesCheckHours != 6 || !s2.Get().SelfUpdateDownload {
		t.Fatalf("corrupt rows not replaced: %+v", s2.Get())
	}
}
