package server

// Settings → Email (1.5): the SMTP relay BoxShip sends its emails through,
// and which emails it sends. Stored as settings rows "email.<name>" (JSON
// values, missing rows mean the default) and applied without a restart.
// The relay password is sealed with the secret box and never leaves the
// server: the API only says whether one is stored.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/mail"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const (
	emailPrefix      = "email."
	emailPasswordKey = emailPrefix + "password" // base64 of the sealed password, "" = none
	// emailAAD binds the sealed relay password to its purpose.
	emailAAD = "email-smtp"

	// mailSendTimeout bounds one background mail (dial plus conversation).
	mailSendTimeout = 2*mail.Timeout + 5*time.Second
	// maxBackgroundMail bounds mail work waiting in the background; more
	// is dropped with a warning (a relay that hangs must not pile up
	// goroutines).
	maxBackgroundMail = 64

	hostOfflineMinMinutes = 1
	hostOfflineMaxMinutes = 1440
)

// emailSettings are the email settings. JSON names are the API's and, with
// the "email." prefix, the database keys.
type emailSettings struct {
	Enabled     bool   `json:"enabled"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Security    string `json:"security"` // starttls, tls or none
	Username    string `json:"username"` // "" = no sign-in
	FromAddress string `json:"fromAddress"`
	FromName    string `json:"fromName"`
	// PublicURL is the address people open BoxShip at (links in emails).
	PublicURL string `json:"publicUrl"`

	NotifyUpdateFailed    bool `json:"notifyUpdateFailed"`    // an automatic update failed
	NotifyUpdateSucceeded bool `json:"notifyUpdateSucceeded"` // an automatic update worked
	NotifyHostOffline     bool `json:"notifyHostOffline"`     // an agent host stays offline
	HostOfflineMinutes    int  `json:"hostOfflineMinutes"`    // … for this long
	WelcomeEmail          bool `json:"welcomeEmail"`          // to a user an administrator created
	ForgotPassword        bool `json:"forgotPassword"`        // "Forgot password?" on the sign-in page
}

func defaultEmailSettings() emailSettings {
	return emailSettings{
		Port: 587, Security: mail.SecuritySTARTTLS,
		NotifyUpdateFailed: true, NotifyHostOffline: true, HostOfflineMinutes: 5,
		WelcomeEmail: true, ForgotPassword: true,
	}
}

// forgotAvailable: a reset link can be mailed and opened.
func (v emailSettings) forgotAvailable() bool {
	return v.Enabled && v.ForgotPassword && v.PublicURL != ""
}

// emailState caches the settings (read on first use, replaced on every
// change) and counts the mail work running in the background.
type emailState struct {
	mu     sync.Mutex
	loaded bool
	v      emailSettings
	sealed []byte // the sealed relay password, nil = none

	pending atomic.Int32
	// wg lets tests wait for the background work.
	wg sync.WaitGroup
}

// emailSettings returns the current email settings and the sealed relay
// password. A database error is logged and answered with the defaults
// (email off), and tried again next time.
func (s *server) emailSettings(ctx context.Context) (emailSettings, []byte) {
	st := &s.emailState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.loaded {
		return st.v, st.sealed
	}
	v := defaultEmailSettings()
	if s.Store == nil {
		return v, nil
	}
	rows, err := s.Store.GetSettings(ctx, emailPrefix)
	if err != nil {
		s.Logger.Error("load email settings", "err", err)
		return v, nil
	}
	var sealed []byte
	for k, raw := range rows {
		if k == emailPasswordKey {
			if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) > 0 {
				sealed = b
			}
			continue
		}
		// One field at a time, so a row this version cannot read leaves
		// the others as they are.
		name, _ := json.Marshal(k[len(emailPrefix):])
		next := v
		if err := json.Unmarshal([]byte(`{`+string(name)+`:`+raw+`}`), &next); err != nil {
			s.Logger.Warn("email setting ignored", "key", k, "err", err)
			continue
		}
		v = next
	}
	st.v, st.sealed, st.loaded = v, sealed, true
	return v, sealed
}

// saveEmailSettings stores v and the sealed password (nil = none) and
// makes them the current ones.
func (s *server) saveEmailSettings(ctx context.Context, v emailSettings, sealed []byte) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	rows := map[string]string{emailPasswordKey: base64.StdEncoding.EncodeToString(sealed)}
	for k, f := range fields {
		rows[emailPrefix+k] = string(f)
	}
	st := &s.emailState
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := s.Store.PutSettings(ctx, rows); err != nil {
		return err
	}
	st.v, st.sealed, st.loaded = v, sealed, true
	return nil
}

// errEmailPassword: the stored relay password does not open (the secret
// key changed, or there is none).
var errEmailPassword = errors.New("the stored mail password cannot be read: enter it again in Settings → Email")

// mailConfig is the relay configuration of v with the password opened.
func (s *server) mailConfig(v emailSettings, sealed []byte) (mail.Config, error) {
	cfg := mail.Config{
		Host: v.Host, Port: v.Port, Security: v.Security, Username: v.Username,
		FromAddress: v.FromAddress, FromName: v.FromName,
	}
	if len(sealed) > 0 {
		if s.Secrets == nil {
			return mail.Config{}, errEmailPassword
		}
		pw, err := s.Secrets.Open(sealed, []byte(emailAAD))
		if err != nil {
			return mail.Config{}, errEmailPassword
		}
		cfg.Password = string(pw)
	}
	return cfg, nil
}

// mailer is the configured sender.
func (s *server) mailer() mail.Sender {
	if s.Mail != nil {
		return s.Mail
	}
	return &mail.SMTP{}
}

// background runs fn on its own goroutine unless too much mail work is
// already waiting (then it reports false). Mail never holds up or fails a
// request.
func (s *server) background(what string, fn func(ctx context.Context)) bool {
	st := &s.emailState
	if st.pending.Add(1) > maxBackgroundMail {
		st.pending.Add(-1)
		s.Logger.Warn("email not sent: too much mail is already waiting", "what", what)
		return false
	}
	st.wg.Add(1)
	go func() {
		defer st.wg.Done()
		defer st.pending.Add(-1)
		defer func() {
			if p := recover(); p != nil {
				s.Logger.Error("email work panicked", "what", what, "panic", p)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), mailSendTimeout)
		defer cancel()
		fn(ctx)
	}()
	return true
}

// deliver sends one mail to each recipient (each sees only their own
// address, and has its own timeout) and logs the outcome; it reports
// whether all were accepted. Nothing is sent while email is off.
func (s *server) deliver(ctx context.Context, what string, to []string, subject, body string) bool {
	return len(to) > 0 && len(s.deliverEach(ctx, what, to, subject, body)) == 0
}

// deliverEach is deliver; it returns the recipients whose mail was not
// accepted.
func (s *server) deliverEach(ctx context.Context, what string, to []string, subject, body string) (failed []string) {
	v, sealed := s.emailSettings(ctx)
	if !v.Enabled {
		return to
	}
	cfg, err := s.mailConfig(v, sealed)
	if err != nil {
		s.Logger.Warn("email not sent", "what", what, "err", err)
		return to
	}
	for _, addr := range to {
		// A relay that is slow for one recipient must not use up the time
		// of the next.
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mailSendTimeout)
		err := s.mailer().Send(sctx, cfg, mail.Message{To: addr, Subject: subject, Body: body})
		cancel()
		if err != nil {
			s.Logger.Warn("email not sent", "what", what, "to", addr, "err", err)
			failed = append(failed, addr)
			continue
		}
		s.Logger.Info("email sent", "what", what, "to", addr)
	}
	return failed
}

// sendMail delivers in the background.
func (s *server) sendMail(what string, to []string, subject, body string) {
	if len(to) == 0 {
		return
	}
	s.background(what, func(ctx context.Context) { s.deliver(ctx, what, to, subject, body) })
}

// mailAdmins sends a notification to every administrator with an email
// address, in the background.
func (s *server) mailAdmins(what, subject, body string) {
	s.background(what, func(ctx context.Context) {
		to, err := s.Store.AdminEmails(ctx)
		if err != nil {
			s.Logger.Warn("email not sent", "what", what, "err", err)
			return
		}
		s.deliver(ctx, what, to, subject, body)
	})
}

// mailSignature ends every mail.
const mailSignature = "\n\nBoxShip\n"

// emailRoutes adds Settings → Email (admin only).
func (s *server) emailRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(requireAdmin)
		r.Get("/settings/email", s.handleGetEmailSettings)
		r.Put("/settings/email", s.handlePutEmailSettings)        // the GET fields + password? ("" clears it)
		r.Post("/settings/email/test", s.handleTestEmailSettings) // {to}
	})
}

// emailSettingsJSON is the API shape: the settings and whether a relay
// password is stored (never the password).
type emailSettingsJSON struct {
	emailSettings
	HasPassword bool `json:"hasPassword"`
	// PasswordVersion changes whenever a password is stored ("" = none). It
	// says nothing about the password; a form sends it back in base.
	PasswordVersion string `json:"passwordVersion"`
}

func newEmailSettingsJSON(v emailSettings, sealed []byte) emailSettingsJSON {
	return emailSettingsJSON{emailSettings: v, HasPassword: len(sealed) > 0, PasswordVersion: sealedVersion(sealed)}
}

func (s *server) handleGetEmailSettings(w http.ResponseWriter, r *http.Request) {
	v, sealed := s.emailSettings(r.Context())
	writeJSON(w, http.StatusOK, newEmailSettingsJSON(v, sealed))
}

// checkEmailSettings validates v; "" field means valid.
func checkEmailSettings(v *emailSettings) (field, msg string) {
	switch {
	case v.Host != "" && !validate.MailHost(v.Host):
		return "host", "enter a host name or IP address, like smtp.example.com"
	case v.Port < 1 || v.Port > 65535:
		return "port", "port must be between 1 and 65535"
	case !mail.ValidSecurity(v.Security):
		return "security", "security must be starttls, tls or none"
	case !validate.MailText(v.Username, validate.MaxEmail):
		return "username", "at most 254 characters, without line breaks"
	case !validate.Email(v.FromAddress):
		return "fromAddress", msgBadEmail
	case !validate.MailText(v.FromName, validate.MaxPersonName):
		return "fromName", "at most 64 characters, without line breaks"
	case v.HostOfflineMinutes < hostOfflineMinMinutes || v.HostOfflineMinutes > hostOfflineMaxMinutes:
		return "hostOfflineMinutes", "must be between 1 and 1440 minutes"
	}
	url, err := validate.PublicURL(v.PublicURL)
	if err != nil {
		return "publicUrl", err.Error()
	}
	v.PublicURL = url
	switch {
	case v.Enabled && v.Host == "":
		return "host", "enter the mail server to turn email on"
	case v.Enabled && v.FromAddress == "":
		return "fromAddress", "enter the sender address to turn email on"
	}
	return "", ""
}

func (s *server) handlePutEmailSettings(w http.ResponseWriter, r *http.Request) {
	// Read before the lock: a slow client must not hold up others.
	var raw json.RawMessage
	if !decodeJSON(w, r, maxSmallBody, &raw) {
		return
	}
	s.formMu.Lock()
	defer s.formMu.Unlock()
	old, sealed := s.emailSettings(r.Context())
	// Fields the body leaves out keep their current value.
	body := struct {
		emailSettings
		// Password: absent keeps the stored one, "" clears it.
		Password *string `json:"password"`
		// HasPassword and PasswordVersion are accepted so the GET answer can
		// be sent back as it is; they change nothing.
		HasPassword     *bool    `json:"hasPassword"`
		PasswordVersion *string  `json:"passwordVersion"`
		Base            formBase `json:"base"` // optional: form_base.go
	}{emailSettings: old}
	if !decodeJSONFrom(w, bytes.NewReader(raw), maxSmallBody, &body) {
		return
	}
	v := body.emailSettings
	field, msg := checkEmailSettings(&v)
	// Before the other refusals: they would talk about values the user has
	// not seen.
	changed, err := body.Base.changed(old, v)
	if err != nil {
		s.Logger.Error("compare email settings", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if body.Password != nil {
		changed = body.Base.withPassword(changed, *body.Password, sealed, map[string]string{"host": old.Host, "username": old.Username})
	}
	if refuseChanged(w, changed) {
		return
	}
	if field != "" {
		writeFieldError(w, field, msg)
		return
	}
	switch {
	case body.Password != nil && *body.Password == "":
		sealed = nil
	case body.Password != nil:
		if !validate.MailText(*body.Password, validate.MaxPasswordBytes) {
			writeFieldError(w, "password", "at most 1024 bytes, without line breaks")
			return
		}
		if s.Secrets == nil {
			s.Logger.Error("email settings: no secret key to seal the password with")
			writeError(w, http.StatusServiceUnavailable, "the server's secret key is not loaded")
			return
		}
		sealed = s.Secrets.Seal([]byte(*body.Password), []byte(emailAAD))
	case len(sealed) > 0 && (v.Host != old.Host || v.Username != old.Username):
		// The stored password was entered for another server or account:
		// it is never sent anywhere else without being typed again.
		writeFieldError(w, "password", "enter the password again: the mail server or user name changed")
		return
	}
	if len(sealed) > 0 && v.Username == "" {
		writeFieldError(w, "username", "enter the user name the password belongs to, or clear the password")
		return
	}
	if mail.PasswordInClear(mail.Config{Host: v.Host, Security: v.Security, Username: v.Username}) {
		writeFieldError(w, "security", mail.ErrPasswordInClear.Error())
		return
	}
	if err := s.saveEmailSettings(r.Context(), v, sealed); err != nil {
		s.Logger.Error("save email settings", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("email settings changed", "settings", v, "hasPassword", len(sealed) > 0, "by", adminName(r))
	writeJSON(w, http.StatusOK, newEmailSettingsJSON(v, sealed))
}

// handleTestEmailSettings: {to} → 204 when the relay accepted a test
// message sent with the saved settings, 502 with the relay's error.
func (s *server) handleTestEmailSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To string `json:"to"`
	}
	if !decodeJSON(w, r, maxSmallBody, &body) {
		return
	}
	if body.To == "" || !validate.Email(body.To) {
		writeFieldError(w, "to", msgBadEmail)
		return
	}
	v, sealed := s.emailSettings(r.Context())
	if !v.Enabled {
		writeError(w, http.StatusConflict, "email is off: turn it on and save first")
		return
	}
	cfg, err := s.mailConfig(v, sealed)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mailSendTimeout)
	defer cancel()
	msg := mail.Message{To: body.To, Subject: "BoxShip test email",
		Body: "This is a test email from BoxShip. The mail settings work." + mailSignature}
	if err := s.mailer().Send(ctx, cfg, msg); err != nil {
		s.Logger.Warn("test email not sent", "to", body.To, "err", err, "by", adminName(r))
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.Logger.Info("test email sent", "to", body.To, "by", adminName(r))
	w.WriteHeader(http.StatusNoContent)
}
