package settings

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestDefaultsWhenEmpty(t *testing.T) {
	s, err := New(context.Background(), openStore(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Get() != Defaults() {
		t.Fatalf("got %+v", s.Get())
	}
	if Defaults().Validate() != nil {
		t.Fatal("defaults invalid")
	}
}

func TestValidateBounds(t *testing.T) {
	set := func(name string, n int) Server {
		v := Defaults()
		*v.ints()[name] = n
		return v
	}
	for name, b := range Bounds {
		for _, c := range []struct {
			n  int
			ok bool
		}{{b[0] - 1, false}, {b[0], true}, {b[1], true}, {b[1] + 1, false}} {
			fe := set(name, c.n).Validate()
			if c.ok && fe != nil {
				t.Errorf("%s=%d rejected: %v", name, c.n, fe)
			}
			if !c.ok && (fe == nil || fe.Field != name) {
				t.Errorf("%s=%d: got %v, want error on %s", name, c.n, fe, name)
			}
		}
	}
	v := Defaults()
	v.LogLevel = "trace"
	if fe := v.Validate(); fe == nil || fe.Field != "logLevel" {
		t.Errorf("bad log level: %v", fe)
	}
}

func TestUpdatePersistsAndAppliesLogLevel(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	var lv slog.LevelVar
	s, err := New(ctx, st, &lv)
	if err != nil {
		t.Fatal(err)
	}
	if lv.Level() != slog.LevelInfo {
		t.Fatalf("initial level %v", lv.Level())
	}
	v := Defaults()
	v.LogLevel = "debug"
	v.SessionTTLHours = 1
	if err := s.Update(ctx, v); err != nil {
		t.Fatal(err)
	}
	if lv.Level() != slog.LevelDebug || s.Get().SessionTTLHours != 1 {
		t.Fatalf("not applied: %v %+v", lv.Level(), s.Get())
	}
	// A new service on the same store sees the stored values.
	s2, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Get() != v {
		t.Fatalf("reloaded %+v, want %+v", s2.Get(), v)
	}
	// Invalid input is refused and changes nothing.
	bad := v
	bad.UploadLimitMB = 0
	err = s.Update(ctx, bad)
	if fe, ok := err.(*FieldError); !ok || fe.Field != "uploadLimitMb" {
		t.Fatalf("got %v", err)
	}
	if s.Get() != v {
		t.Fatal("invalid update applied")
	}
}

func TestCorruptRowFallsBackToDefault(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutSettings(ctx, map[string]string{
		"server.sessionTtlHours":  "not json",
		"server.uploadLimitMb":    "999999",
		"server.logLevel":         `"loud"`,
		"server.loginMaxFailures": "7",
		"server.unknownThing":     "1",
	}); err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.LoginMaxFailures = 7
	if s.Get() != want {
		t.Fatalf("got %+v, want %+v", s.Get(), want)
	}
}

func TestAgentJoinTokenHours(t *testing.T) {
	if b, ok := Bounds["agentJoinTokenHours"]; !ok || b != [2]int{1, 168} {
		t.Fatalf("bounds %v %v", b, ok)
	}
	d := Defaults()
	if d.AgentJoinTokenHours != 24 || d.AgentJoinTokenTTL() != 24*time.Hour {
		t.Fatalf("default %d %v", d.AgentJoinTokenHours, d.AgentJoinTokenTTL())
	}
	st := openStore(t)
	ctx := context.Background()
	s, _ := New(ctx, st, nil)
	v := Defaults()
	v.AgentJoinTokenHours = 2
	if err := s.Update(ctx, v); err != nil {
		t.Fatal(err)
	}
	s2, _ := New(ctx, st, nil)
	if s2.Get().AgentJoinTokenTTL() != 2*time.Hour {
		t.Fatalf("reloaded %+v", s2.Get())
	}
}

func TestMemoryOnly(t *testing.T) {
	s, err := New(context.Background(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := Defaults()
	v.ConsoleIdleMinutes = 0
	if err := s.Update(context.Background(), v); err != nil || s.Get().ConsoleIdleMinutes != 0 {
		t.Fatalf("%v %+v", err, s.Get())
	}
}

func TestMilestone4Defaults(t *testing.T) {
	d := Defaults()
	if d.StackDeployTimeoutMinutes != 15 || d.StackFileLimitKB != 512 || d.TemplatesURL != "" ||
		d.TemplateCacheMinutes != 60 || d.FetchPrivateNetworks {
		t.Fatalf("defaults %+v", d)
	}
	if d.StackDeployTimeout() != 15*time.Minute || d.StackFileLimitBytes() != 512<<10 || d.TemplateCacheTTL() != time.Hour {
		t.Fatalf("helpers %v %v %v", d.StackDeployTimeout(), d.StackFileLimitBytes(), d.TemplateCacheTTL())
	}
	for name, want := range map[string][2]int{
		"stackDeployTimeoutMinutes": {1, 120}, "stackFileLimitKb": {16, 4096}, "templateCacheMinutes": {0, 1440},
	} {
		if Bounds[name] != want {
			t.Errorf("bounds %s = %v, want %v", name, Bounds[name], want)
		}
	}
}

func TestStringAndBoolSettingsRoundTrip(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := Defaults()
	v.TemplatesURL = "https://templates.example.com/list.json"
	v.FetchPrivateNetworks = true
	v.TemplateCacheMinutes = 0
	v.StackFileLimitKB = 16
	if err := s.Update(ctx, v); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.GetSettings(ctx, "server.")
	if rows["server.templatesUrl"] != `"https://templates.example.com/list.json"` || rows["server.fetchPrivateNetworks"] != "true" {
		t.Fatalf("stored rows %v", rows)
	}
	s2, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Get() != v {
		t.Fatalf("reloaded %+v, want %+v", s2.Get(), v)
	}
	// Back to the defaults: "" and false are stored too.
	if err := s.Update(ctx, Defaults()); err != nil {
		t.Fatal(err)
	}
	s3, _ := New(ctx, st, nil)
	if s3.Get() != Defaults() {
		t.Fatalf("reset %+v", s3.Get())
	}
}

func TestInvalidTemplatesURLRejected(t *testing.T) {
	s, _ := New(context.Background(), nil, nil)
	for _, u := range []string{"http://example.com/t.json", "https://user@example.com/t.json", "https://exa mple.com", "ftp://x"} {
		v := Defaults()
		v.TemplatesURL = u
		err := s.Update(context.Background(), v)
		fe, ok := err.(*FieldError)
		if !ok || fe.Field != "templatesUrl" {
			t.Errorf("%q: got %v", u, err)
		}
	}
	if s.Get() != Defaults() {
		t.Fatal("invalid update applied")
	}
	// A bad stored row falls back to the default.
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutSettings(ctx, map[string]string{
		"server.templatesUrl":         `"http://insecure.example.com"`,
		"server.fetchPrivateNetworks": `"yes"`,
		"server.stackFileLimitKb":     "1",
		"server.templateCacheMinutes": "30",
	}); err != nil {
		t.Fatal(err)
	}
	s2, _ := New(ctx, st, nil)
	want := Defaults()
	want.TemplateCacheMinutes = 30
	if s2.Get() != want {
		t.Fatalf("got %+v, want %+v", s2.Get(), want)
	}
}

// TestOldRowsStillLoad: a database written by a Milestone 3 server (only
// its keys) gets the Milestone 4 defaults and keeps its own values.
func TestOldRowsStillLoad(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutSettings(ctx, map[string]string{
		"server.sessionTtlHours": "24", "server.loginMaxFailures": "5", "server.loginWindowMinutes": "15",
		"server.logLevel": `"warn"`, "server.uploadLimitMb": "100", "server.volumeDownloadLimitMb": "10",
		"server.consoleIdleMinutes": "0", "server.agentJoinTokenHours": "48",
	}); err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.SessionTTLHours, want.LogLevel, want.UploadLimitMB, want.ConsoleIdleMinutes, want.AgentJoinTokenHours = 24, "warn", 100, 0, 48
	if s.Get() != want {
		t.Fatalf("got %+v, want %+v", s.Get(), want)
	}
}

// TestEveryIntFieldIsValidated: Validate checks only the fields in
// fieldOrder, so every numeric and string field must be listed there and
// every numeric field must have bounds.
func TestEveryIntFieldIsValidated(t *testing.T) {
	listed := map[string]bool{}
	for _, name := range fieldOrder {
		if listed[name] {
			t.Errorf("%s listed twice in fieldOrder", name)
		}
		listed[name] = true
	}
	v := Defaults()
	for name := range v.ints() {
		if !listed[name] {
			t.Errorf("int field %s is not in fieldOrder, so it is never validated", name)
		}
		if _, ok := Bounds[name]; !ok {
			t.Errorf("int field %s has no bounds", name)
		}
	}
	for name := range v.strings() {
		if !listed[name] {
			t.Errorf("string field %s is not in fieldOrder", name)
		}
		if stringChecks[name] == nil {
			t.Errorf("string field %s has no check", name)
		}
	}
	for name := range Bounds {
		if _, ok := v.ints()[name]; !ok {
			t.Errorf("bounds for unknown field %s", name)
		}
	}
	for _, name := range fieldOrder {
		_, isInt := v.ints()[name]
		_, isStr := v.strings()[name]
		if !isInt && !isStr {
			t.Errorf("fieldOrder names unknown field %s", name)
		}
	}
}

func TestMetricsDefaultsAndHelpers(t *testing.T) {
	d := Defaults()
	if !d.MetricsEnabled || d.MetricsIntervalSeconds != 60 || d.MetricsRetentionHours != 24 ||
		d.MetricsMaxContainersPerHost != 100 || d.MetricsLiveSeconds != 2 || d.MetricsDiskMinutes != 10 {
		t.Fatalf("defaults %+v", d)
	}
	if d.MetricsInterval() != time.Minute || d.MetricsRetention() != 24*time.Hour ||
		d.MetricsLive() != 2*time.Second || d.MetricsDiskEvery() != 10*time.Minute {
		t.Fatalf("helpers %v %v %v %v", d.MetricsInterval(), d.MetricsRetention(), d.MetricsLive(), d.MetricsDiskEvery())
	}
	d.MetricsDiskMinutes = 0
	if d.MetricsDiskEvery() != 0 {
		t.Fatal("0 must mean off")
	}
	for name, want := range map[string][2]int{
		"metricsIntervalSeconds": {15, 600}, "metricsRetentionHours": {1, 168},
		"metricsMaxContainersPerHost": {0, 500}, "metricsLiveSeconds": {1, 30}, "metricsDiskMinutes": {0, 1440},
	} {
		if Bounds[name] != want {
			t.Errorf("bounds %s = %v, want %v", name, Bounds[name], want)
		}
	}
}

func TestMetricsEnabledRoundTrip(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	v := Defaults()
	v.MetricsEnabled = false
	v.MetricsIntervalSeconds = 15
	v.MetricsMaxContainersPerHost = 0
	if err := s.Update(ctx, v); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.GetSettings(ctx, "server.")
	if rows["server.metricsEnabled"] != "false" || rows["server.metricsIntervalSeconds"] != "15" {
		t.Fatalf("stored rows %v", rows)
	}
	s2, _ := New(ctx, st, nil)
	if s2.Get() != v {
		t.Fatalf("reloaded %+v, want %+v", s2.Get(), v)
	}
	// A corrupt boolean row falls back to the default (on).
	if err := st.PutSettings(ctx, map[string]string{"server.metricsEnabled": `"no"`}); err != nil {
		t.Fatal(err)
	}
	s3, _ := New(ctx, st, nil)
	if !s3.Get().MetricsEnabled {
		t.Fatal("corrupt row not replaced by the default")
	}
}

// TestOldM4RowsStillLoad: a database written by a Milestone 4 server (only
// its keys) gets the Milestone 5 defaults and keeps its own values.
func TestOldM4RowsStillLoad(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutSettings(ctx, map[string]string{
		"server.sessionTtlHours": "24", "server.loginMaxFailures": "5", "server.loginWindowMinutes": "15",
		"server.logLevel": `"warn"`, "server.uploadLimitMb": "100", "server.volumeDownloadLimitMb": "10",
		"server.consoleIdleMinutes": "0", "server.agentJoinTokenHours": "48",
		"server.stackDeployTimeoutMinutes": "30", "server.stackFileLimitKb": "512",
		"server.templatesUrl": `""`, "server.templateCacheMinutes": "60", "server.fetchPrivateNetworks": "true",
	}); err != nil {
		t.Fatal(err)
	}
	s, err := New(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.SessionTTLHours, want.LogLevel, want.UploadLimitMB, want.ConsoleIdleMinutes, want.AgentJoinTokenHours = 24, "warn", 100, 0, 48
	want.StackDeployTimeoutMinutes, want.FetchPrivateNetworks = 30, true
	if s.Get() != want {
		t.Fatalf("got %+v, want %+v", s.Get(), want)
	}
	if !s.Get().MetricsEnabled || s.Get().MetricsIntervalSeconds != 60 {
		t.Fatal("metrics defaults missing")
	}
}

func TestInvalidMetricsRowFallsBack(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutSettings(ctx, map[string]string{
		"server.metricsIntervalSeconds": "5",
		"server.metricsLiveSeconds":     "10",
	}); err != nil {
		t.Fatal(err)
	}
	s, _ := New(ctx, st, nil)
	want := Defaults()
	want.MetricsLiveSeconds = 10
	if s.Get() != want {
		t.Fatalf("got %+v, want %+v", s.Get(), want)
	}
}

// The templates address may carry a token: neither the settings nor a
// refused row put it in the log (auth-access-5).
func TestTemplatesURLNotLogged(t *testing.T) {
	var out bytes.Buffer
	v := Defaults()
	v.TemplatesURL = "https://user:pw@git.example.com/list.json?token=hush"
	slog.New(slog.NewJSONHandler(&out, nil)).Info("server settings changed", "settings", v)
	if s := out.String(); strings.Contains(s, "hush") || strings.Contains(s, "pw") ||
		!strings.Contains(s, `"templatesUrl":"git.example.com"`) || !strings.Contains(s, `"sessionTtlHours":168`) {
		t.Fatalf("logged %s", s)
	}
	out.Reset()
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(old)
	if got := fromRows(map[string]string{"server.templatesUrl": `"ftp://git.example.com/?token=hush"`}); got.TemplatesURL != "" {
		t.Fatalf("accepted %q", got.TemplatesURL)
	}
	if s := out.String(); strings.Contains(s, "hush") || !strings.Contains(s, "templatesUrl") {
		t.Fatalf("logged %s", s)
	}
}
