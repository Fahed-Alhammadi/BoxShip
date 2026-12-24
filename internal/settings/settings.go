// Package settings holds BoxShip's server settings (Settings → Server):
// behaviour and limits stored in the database and applied without a restart.
// Missing rows mean "use the default", so no migration is needed.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Server is the set of server settings. JSON names are the API's and, with
// the "server." prefix, the database keys.
type Server struct {
	SessionTTLHours       int    `json:"sessionTtlHours"`
	SessionMaxDays        int    `json:"sessionMaxDays"` // sign in again this long after signing in, however often used
	LoginMaxFailures      int    `json:"loginMaxFailures"`
	LoginWindowMinutes    int    `json:"loginWindowMinutes"`
	LogLevel              string `json:"logLevel"`
	UploadLimitMB         int    `json:"uploadLimitMb"`
	VolumeDownloadLimitMB int    `json:"volumeDownloadLimitMb"`
	ConsoleIdleMinutes    int    `json:"consoleIdleMinutes"` // 0 = never
	AgentJoinTokenHours   int    `json:"agentJoinTokenHours"`

	// Milestone 4: stacks and app templates.
	StackDeployTimeoutMinutes int    `json:"stackDeployTimeoutMinutes"`
	StackFileLimitKB          int    `json:"stackFileLimitKb"` // compose and .env each; Adopt and Git fetches too
	TemplatesURL              string `json:"templatesUrl"`     // "" = built-in list only
	TemplateCacheMinutes      int    `json:"templateCacheMinutes"`
	FetchPrivateNetworks      bool   `json:"fetchPrivateNetworks"` // template and Git addresses on private networks

	// Milestone 5: metrics history and live dashboards.
	MetricsEnabled              bool `json:"metricsEnabled"`              // keep metrics history
	MetricsIntervalSeconds      int  `json:"metricsIntervalSeconds"`      // one sample per interval
	MetricsRetentionHours       int  `json:"metricsRetentionHours"`       // history kept this long
	MetricsMaxContainersPerHost int  `json:"metricsMaxContainersPerHost"` // 0 = host only
	MetricsLiveSeconds          int  `json:"metricsLiveSeconds"`          // live view refresh
	MetricsDiskMinutes          int  `json:"metricsDiskMinutes"`          // 0 = no disk helper

	// Milestone 6: image updates and BoxShip updates.
	UpdatesCheckEnabled     bool `json:"updatesCheckEnabled"`     // background digest checks
	UpdatesCheckHours       int  `json:"updatesCheckHours"`       // time between two checks
	UpdatesHubThroughEngine bool `json:"updatesHubThroughEngine"` // ask Docker Hub through each host's engine (counts as pulls)
	UpdatesHealthSeconds    int  `json:"updatesHealthSeconds"`    // wait for an updated container to run or be healthy
	UpdatesStableSeconds    int  `json:"updatesStableSeconds"`    // without a health check, it must keep running this long
	UpdatesKeepRollbackDays int  `json:"updatesKeepRollbackDays"` // 0 = remove the previous image after a successful update
	SelfUpdateDownload      bool `json:"selfUpdateDownload"`      // download new BoxShip versions in the background
	SelfUpdateHealthSeconds int  `json:"selfUpdateHealthSeconds"` // wait for the new BoxShip to be healthy
}

// Defaults returns the built-in values (also the 0.1.0 behaviour).
func Defaults() Server {
	return Server{
		SessionTTLHours:       168,
		SessionMaxDays:        30,
		LoginMaxFailures:      5,
		LoginWindowMinutes:    15,
		LogLevel:              "info",
		UploadLimitMB:         2048,
		VolumeDownloadLimitMB: 10,
		ConsoleIdleMinutes:    30,
		AgentJoinTokenHours:   24,

		StackDeployTimeoutMinutes: 15,
		StackFileLimitKB:          512,
		TemplatesURL:              "",
		TemplateCacheMinutes:      60,
		FetchPrivateNetworks:      false,

		MetricsEnabled:              true,
		MetricsIntervalSeconds:      60,
		MetricsRetentionHours:       24,
		MetricsMaxContainersPerHost: 100,
		MetricsLiveSeconds:          2,
		MetricsDiskMinutes:          10,

		UpdatesCheckEnabled:     true,
		UpdatesCheckHours:       6,
		UpdatesHubThroughEngine: false,
		UpdatesHealthSeconds:    60,
		UpdatesStableSeconds:    10,
		UpdatesKeepRollbackDays: 7,
		SelfUpdateDownload:      true,
		SelfUpdateHealthSeconds: 120,
	}
}

// LogLevels are the accepted LogLevel values.
var LogLevels = []string{"debug", "info", "warn", "error"}

// Bounds are the inclusive [min, max] of each numeric field, by JSON name.
var Bounds = map[string][2]int{
	"sessionTtlHours":       {1, 720},
	"sessionMaxDays":        {1, 365},
	"loginMaxFailures":      {3, 100},
	"loginWindowMinutes":    {1, 1440},
	"uploadLimitMb":         {1, 65536},
	"volumeDownloadLimitMb": {1, 1024},
	"consoleIdleMinutes":    {0, 1440},
	"agentJoinTokenHours":   {1, 168},

	"stackDeployTimeoutMinutes": {1, 120},
	"stackFileLimitKb":          {16, 4096},
	"templateCacheMinutes":      {0, 1440},

	"metricsIntervalSeconds":      {15, 600},
	"metricsRetentionHours":       {1, 168},
	"metricsMaxContainersPerHost": {0, 500},
	"metricsLiveSeconds":          {1, 30},
	"metricsDiskMinutes":          {0, 1440},

	"updatesCheckHours":       {1, 168},
	"updatesHealthSeconds":    {10, 600},
	"updatesStableSeconds":    {0, 120},
	"updatesKeepRollbackDays": {0, 90},
	"selfUpdateHealthSeconds": {30, 600},
}

// FieldError names the invalid field (JSON name) and why.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"error"`
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

// ints maps JSON names to the numeric fields of s.
func (s *Server) ints() map[string]*int {
	return map[string]*int{
		"sessionTtlHours":       &s.SessionTTLHours,
		"sessionMaxDays":        &s.SessionMaxDays,
		"loginMaxFailures":      &s.LoginMaxFailures,
		"loginWindowMinutes":    &s.LoginWindowMinutes,
		"uploadLimitMb":         &s.UploadLimitMB,
		"volumeDownloadLimitMb": &s.VolumeDownloadLimitMB,
		"consoleIdleMinutes":    &s.ConsoleIdleMinutes,
		"agentJoinTokenHours":   &s.AgentJoinTokenHours,

		"stackDeployTimeoutMinutes": &s.StackDeployTimeoutMinutes,
		"stackFileLimitKb":          &s.StackFileLimitKB,
		"templateCacheMinutes":      &s.TemplateCacheMinutes,

		"metricsIntervalSeconds":      &s.MetricsIntervalSeconds,
		"metricsRetentionHours":       &s.MetricsRetentionHours,
		"metricsMaxContainersPerHost": &s.MetricsMaxContainersPerHost,
		"metricsLiveSeconds":          &s.MetricsLiveSeconds,
		"metricsDiskMinutes":          &s.MetricsDiskMinutes,

		"updatesCheckHours":       &s.UpdatesCheckHours,
		"updatesHealthSeconds":    &s.UpdatesHealthSeconds,
		"updatesStableSeconds":    &s.UpdatesStableSeconds,
		"updatesKeepRollbackDays": &s.UpdatesKeepRollbackDays,
		"selfUpdateHealthSeconds": &s.SelfUpdateHealthSeconds,
	}
}

// strings maps JSON names to the string fields of s; each has a check in
// stringChecks.
func (s *Server) strings() map[string]*string {
	return map[string]*string{
		"logLevel":     &s.LogLevel,
		"templatesUrl": &s.TemplatesURL,
	}
}

// stringChecks validate the string fields; the error text is shown under
// the field.
var stringChecks = map[string]func(string) error{
	"logLevel": func(v string) error {
		if _, ok := parseLevel(v); !ok {
			return errors.New("log level must be debug, info, warn or error")
		}
		return nil
	},
	"templatesUrl": func(v string) error {
		if err := validate.TemplatesURL(v); err != nil {
			return fmt.Errorf("templates address %w", err)
		}
		return nil
	},
}

// bools maps JSON names to the boolean fields of s.
func (s *Server) bools() map[string]*bool {
	return map[string]*bool{
		"fetchPrivateNetworks": &s.FetchPrivateNetworks,
		"metricsEnabled":       &s.MetricsEnabled,

		"updatesCheckEnabled":     &s.UpdatesCheckEnabled,
		"updatesHubThroughEngine": &s.UpdatesHubThroughEngine,
		"selfUpdateDownload":      &s.SelfUpdateDownload,
	}
}

// fieldOrder fixes the order fields are validated and reported in. Validate
// checks only the fields listed here: every key of ints() and strings() must
// be in it (TestEveryIntFieldIsValidated).
var fieldOrder = []string{
	"sessionTtlHours", "sessionMaxDays", "loginMaxFailures", "loginWindowMinutes", "logLevel",
	"uploadLimitMb", "volumeDownloadLimitMb", "consoleIdleMinutes", "agentJoinTokenHours",
	"stackDeployTimeoutMinutes", "stackFileLimitKb", "templatesUrl", "templateCacheMinutes",
	"metricsIntervalSeconds", "metricsRetentionHours", "metricsMaxContainersPerHost",
	"metricsLiveSeconds", "metricsDiskMinutes",
	"updatesCheckHours", "updatesHealthSeconds", "updatesStableSeconds", "updatesKeepRollbackDays",
	"selfUpdateHealthSeconds",
}

// Validate returns the first out-of-bounds field, or nil.
func (s Server) Validate() *FieldError {
	ints, strs := s.ints(), s.strings()
	for _, name := range fieldOrder {
		if p, ok := strs[name]; ok {
			if err := stringChecks[name](*p); err != nil {
				return &FieldError{Field: name, Message: err.Error()}
			}
			continue
		}
		b := Bounds[name]
		if v := *ints[name]; v < b[0] || v > b[1] {
			return &FieldError{Field: name, Message: fmt.Sprintf("must be between %d and %d", b[0], b[1])}
		}
	}
	return nil
}

// SessionTTL is the session length.
func (s Server) SessionTTL() time.Duration { return time.Duration(s.SessionTTLHours) * time.Hour }

// SessionMaxAge is the longest a session lasts from sign-in.
func (s Server) SessionMaxAge() time.Duration {
	return time.Duration(s.SessionMaxDays) * 24 * time.Hour
}

// LoginWindow is the failed-login counting window.
func (s Server) LoginWindow() time.Duration {
	return time.Duration(s.LoginWindowMinutes) * time.Minute
}

// UploadLimitBytes is the upload body cap.
func (s Server) UploadLimitBytes() int64 { return int64(s.UploadLimitMB) << 20 }

// VolumeDownloadLimitBytes is the volume file download cap.
func (s Server) VolumeDownloadLimitBytes() int64 { return int64(s.VolumeDownloadLimitMB) << 20 }

// AgentJoinTokenTTL is how long a new agent join token stays valid.
func (s Server) AgentJoinTokenTTL() time.Duration {
	return time.Duration(s.AgentJoinTokenHours) * time.Hour
}

// StackDeployTimeout bounds one stack operation (deploy, stop, remove…).
func (s Server) StackDeployTimeout() time.Duration {
	return time.Duration(s.StackDeployTimeoutMinutes) * time.Minute
}

// StackFileLimitBytes caps compose.yaml and .env (each), and the files read
// for Adopt or fetched from Git.
func (s Server) StackFileLimitBytes() int64 { return int64(s.StackFileLimitKB) << 10 }

// TemplateCacheTTL is how long a fetched template list is reused; 0 means
// fetch every time.
func (s Server) TemplateCacheTTL() time.Duration {
	return time.Duration(s.TemplateCacheMinutes) * time.Minute
}

// MetricsInterval is the time between two history samples.
func (s Server) MetricsInterval() time.Duration {
	return time.Duration(s.MetricsIntervalSeconds) * time.Second
}

// MetricsRetention is how long history is kept.
func (s Server) MetricsRetention() time.Duration {
	return time.Duration(s.MetricsRetentionHours) * time.Hour
}

// MetricsLive is the refresh period of the live host view.
func (s Server) MetricsLive() time.Duration {
	return time.Duration(s.MetricsLiveSeconds) * time.Second
}

// MetricsDiskEvery is how often the disk helper runs; 0 means never.
func (s Server) MetricsDiskEvery() time.Duration {
	return time.Duration(s.MetricsDiskMinutes) * time.Minute
}

// UpdatesInterval is the time between two background image update checks.
func (s Server) UpdatesInterval() time.Duration {
	return time.Duration(s.UpdatesCheckHours) * time.Hour
}

// UpdatesHealth is how long an updated container may take to run (and be
// healthy) before the update is rolled back.
func (s Server) UpdatesHealth() time.Duration {
	return time.Duration(s.UpdatesHealthSeconds) * time.Second
}

// UpdatesStable is how long an updated container without a health check
// must keep running; 0 means running once is enough.
func (s Server) UpdatesStable() time.Duration {
	return time.Duration(s.UpdatesStableSeconds) * time.Second
}

// UpdatesKeepRollback is how long the previous image is kept for a manual
// rollback; 0 means it is removed right after a successful update.
func (s Server) UpdatesKeepRollback() time.Duration {
	return time.Duration(s.UpdatesKeepRollbackDays) * 24 * time.Hour
}

// SelfUpdateHealth is how long a new BoxShip container may take to be
// healthy before the updater restores the old one.
func (s Server) SelfUpdateHealth() time.Duration {
	return time.Duration(s.SelfUpdateHealthSeconds) * time.Second
}

// LogValue is how the settings appear in the log: the templates address may
// carry a token, so only its host is written.
func (s Server) LogValue() slog.Value {
	type plain Server // without this method
	if s.TemplatesURL != "" {
		host := "(set)"
		if u, err := url.Parse(s.TemplatesURL); err == nil && u.Host != "" {
			host = u.Host
		}
		s.TemplatesURL = host
	}
	return slog.AnyValue(plain(s))
}

func parseLevel(s string) (slog.Level, bool) {
	switch s {
	case "debug":
		return slog.LevelDebug, true
	case "info":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	}
	return 0, false
}

const keyPrefix = "server."

// Service holds the current settings. Get is lock-free; Update persists and
// swaps them, and sets the log level.
type Service struct {
	st     *store.Store // nil: memory only (tests)
	level  *slog.LevelVar
	cur    atomic.Pointer[Server]
	update sync.Mutex
}

// New loads the settings from st (nil: memory only, defaults). Rows that are
// unknown or invalid are logged and replaced by the default. level (may be
// nil) is set to the loaded log level.
func New(ctx context.Context, st *store.Store, level *slog.LevelVar) (*Service, error) {
	s := &Service{st: st, level: level}
	v := Defaults()
	if st != nil {
		rows, err := st.GetSettings(ctx, keyPrefix)
		if err != nil {
			return nil, err
		}
		v = fromRows(rows)
	}
	s.apply(v)
	return s, nil
}

// fromRows overlays valid rows on the defaults. Each row is a JSON value
// (a number, string or boolean by field).
func fromRows(rows map[string]string) Server {
	v := Defaults()
	def := Defaults()
	ints, strs, bools := v.ints(), v.strings(), v.bools()
	for key, raw := range rows {
		name := key[len(keyPrefix):]
		bad := func() {
			// Without the value: the templates address may carry a token.
			slog.Warn("ignoring invalid server setting, using the default", "key", key)
		}
		if p, ok := strs[name]; ok {
			var sv string
			if json.Unmarshal([]byte(raw), &sv) != nil || stringChecks[name](sv) != nil {
				bad()
				continue
			}
			*p = sv
			continue
		}
		if p, ok := bools[name]; ok {
			var b bool
			if json.Unmarshal([]byte(raw), &b) != nil {
				bad()
				continue
			}
			*p = b
			continue
		}
		p, ok := ints[name]
		if !ok {
			slog.Warn("ignoring unknown server setting", "key", key)
			continue
		}
		var n int
		if json.Unmarshal([]byte(raw), &n) != nil {
			bad()
			continue
		}
		*p = n
		if fe := v.Validate(); fe != nil && fe.Field == name {
			bad()
			*p = *def.ints()[name]
		}
	}
	return v
}

func (s *Service) apply(v Server) {
	s.cur.Store(&v)
	if s.level != nil {
		lv, _ := parseLevel(v.LogLevel)
		s.level.Set(lv)
	}
}

// Get returns the current settings.
func (s *Service) Get() Server { return *s.cur.Load() }

// Update validates v, stores it and applies it. A *FieldError is returned for
// invalid input.
func (s *Service) Update(ctx context.Context, v Server) error {
	if fe := v.Validate(); fe != nil {
		return fe
	}
	s.update.Lock()
	defer s.update.Unlock()
	if s.st != nil {
		rows := map[string]string{}
		for name, p := range v.ints() {
			rows[keyPrefix+name] = fmt.Sprint(*p)
		}
		for name, p := range v.strings() {
			b, _ := json.Marshal(*p)
			rows[keyPrefix+name] = string(b)
		}
		for name, p := range v.bools() {
			rows[keyPrefix+name] = fmt.Sprint(*p)
		}
		if err := s.st.PutSettings(ctx, rows); err != nil {
			return err
		}
	}
	s.apply(v)
	return nil
}
