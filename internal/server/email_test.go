package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/mail"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/updates"
)

// fakeMailer is the mail.Sender of the server tests: it records what it
// was asked to send, or fails with err.
type fakeMailer struct {
	mu   sync.Mutex
	sent []sentMail
	err  error
	// refuse are addresses whose mail fails; ttl is the time the last Send had.
	refuse map[string]bool
	ttl    time.Duration
}

type sentMail struct {
	cfg mail.Config
	mail.Message
}

func (f *fakeMailer) Send(ctx context.Context, cfg mail.Config, msg mail.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if at, ok := ctx.Deadline(); ok {
		f.ttl = time.Until(at)
	}
	if f.err != nil {
		return f.err
	}
	if f.refuse[msg.To] {
		return errors.New("mailbox unavailable")
	}
	f.sent = append(f.sent, sentMail{cfg, msg})
	return nil
}

// emailEnv is a b4Env (admin, bob, secret box, clock, captured log) with a
// fake mailer.
type emailEnv struct {
	*b4Env
	mailer *fakeMailer
	admin  session
}

func newEmailEnv(t *testing.T, mutate func(*Deps)) *emailEnv {
	t.Helper()
	e := &emailEnv{mailer: &fakeMailer{}}
	e.b4Env = b4NewEnv(t, func(d *Deps) {
		d.Mail = e.mailer
		if mutate != nil {
			mutate(d)
		}
	})
	e.admin, _ = b4Login(t, e.b4Env, "admin")
	return e
}

// mails waits for the background mail work and returns what was sent
// since the last call.
func (e *emailEnv) mails() []sentMail {
	e.srv.emailState.wg.Wait()
	e.mailer.mu.Lock()
	defer e.mailer.mu.Unlock()
	out := e.mailer.sent
	e.mailer.sent = nil
	return out
}

const emailOn = `{"enabled":true,"host":"smtp.example.com","username":"mailer","password":"relay-secret-1",
	"fromAddress":"boxship@example.com","fromName":"BoxShip","publicUrl":"https://boxship.example.com/"}`

// enable turns email on with emailOn, then applies extra (a JSON object).
func (e *emailEnv) enable(t *testing.T, extra string) {
	t.Helper()
	for _, body := range []string{emailOn, extra} {
		if body == "" {
			continue
		}
		if rec := e.admin.do(e.h, "PUT", "/api/settings/email", body); rec.Code != 200 {
			t.Fatalf("PUT %s: %d %s", body, rec.Code, rec.Body)
		}
	}
}

// setEmail gives a user an email address directly.
func (e *emailEnv) setEmail(t *testing.T, id int64, email string) {
	t.Helper()
	if err := e.st.SetUserProfile(context.Background(), id, store.Profile{Email: &email}); err != nil {
		t.Fatal(err)
	}
}

func TestEmailSettingsAdminOnly(t *testing.T) {
	e := newEmailEnv(t, nil)
	bob, _ := b4Login(t, e.b4Env, "bob")
	for _, c := range [][3]string{
		{"GET", "/api/settings/email", ""},
		{"PUT", "/api/settings/email", `{}`},
		{"POST", "/api/settings/email/test", `{"to":"a@example.com"}`},
	} {
		if rec := bob.do(e.h, c[0], c[1], c[2]); rec.Code != 403 {
			t.Errorf("%s %s as a user: %d", c[0], c[1], rec.Code)
		}
		if rec := do(e.h, c[0], c[1], c[2], nil); rec.Code != 401 {
			t.Errorf("%s %s signed out: %d", c[0], c[1], rec.Code)
		}
	}
	if rec := do(e.h, "PUT", "/api/settings/email", `{}`, nil, e.admin.cookie); rec.Code != 403 {
		t.Errorf("PUT without CSRF token: %d", rec.Code)
	}
}

func TestEmailSettingsDefaultsAndRoundTrip(t *testing.T) {
	e := newEmailEnv(t, nil)
	rec := e.admin.do(e.h, "GET", "/api/settings/email", "")
	want := `{"enabled":false,"host":"","port":587,"security":"starttls","username":"","fromAddress":"","fromName":"",` +
		`"publicUrl":"","notifyUpdateFailed":true,"notifyUpdateSucceeded":false,"notifyHostOffline":true,` +
		`"hostOfflineMinutes":5,"welcomeEmail":true,"forgotPassword":true,"hasPassword":false,"passwordVersion":""}`
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("defaults: %d %s", rec.Code, rec.Body)
	}

	rec = e.admin.do(e.h, "PUT", "/api/settings/email", emailOn)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "relay-secret-1") || strings.Contains(rec.Body.String(), `"password"`) {
		t.Fatalf("the password came back: %s", rec.Body)
	}
	var got emailSettingsJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if !got.Enabled || !got.HasPassword || got.Host != "smtp.example.com" || got.PublicURL != "https://boxship.example.com" || got.Port != 587 {
		t.Fatalf("after PUT %+v", got)
	}
	// The GET answer can be sent back as it is (hasPassword included), and
	// a body without "password" keeps the stored one.
	rec = e.admin.do(e.h, "GET", "/api/settings/email", "")
	if rec2 := e.admin.do(e.h, "PUT", "/api/settings/email", rec.Body.String()); rec2.Code != 200 || rec2.Body.String() != rec.Body.String() {
		t.Fatalf("round trip: %d %s", rec2.Code, rec2.Body)
	}
	// Left-out fields keep their value.
	rec = e.admin.do(e.h, "PUT", "/api/settings/email", `{"notifyUpdateSucceeded":true,"hostOfflineMinutes":30}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || !got.Enabled || !got.NotifyUpdateSucceeded || got.HostOfflineMinutes != 30 || !got.HasPassword {
		t.Fatalf("partial PUT: %d %+v", rec.Code, got)
	}

	// The password is sealed at rest, never logged, and a new server reads
	// everything back (no restart needed to apply, none lost by one).
	rows, err := e.st.GetSettings(context.Background(), "email.")
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range rows {
		if strings.Contains(v, "relay-secret-1") {
			t.Fatalf("row %s holds the password in plain text", k)
		}
	}
	if rows["email.host"] != `"smtp.example.com"` || rows["email.password"] == "" {
		t.Fatalf("rows %v", rows)
	}
	if strings.Contains(e.log.String(), "relay-secret-1") {
		t.Fatal("the password was logged")
	}
	if !strings.Contains(e.log.String(), "email settings changed") || !strings.Contains(e.log.String(), "by=admin") {
		t.Fatalf("no audit line:\n%s", e.log)
	}
	srv2 := &server{Deps: e.srv.Deps}
	v, sealed := srv2.emailSettings(context.Background())
	if cfg, err := srv2.mailConfig(v, sealed); err != nil || cfg.Password != "relay-secret-1" || cfg.Username != "mailer" || v.HostOfflineMinutes != 30 {
		t.Fatalf("reloaded %+v %+v %v", v, cfg, err)
	}
	// Without the secret key the password does not open, and says so.
	srv2.Secrets = nil
	if _, err := srv2.mailConfig(v, sealed); !errors.Is(err, errEmailPassword) {
		t.Fatalf("no secret key: %v", err)
	}

	// "" clears the password; a password without a user name is refused.
	rec = e.admin.do(e.h, "PUT", "/api/settings/email", `{"password":""}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got.HasPassword {
		t.Fatalf("clear: %d %+v", rec.Code, got)
	}
	b4WantField(t, e.admin.do(e.h, "PUT", "/api/settings/email", `{"username":"","password":"x"}`), 400, "username")
}

func TestEmailSettingsValidation(t *testing.T) {
	e := newEmailEnv(t, nil)
	for body, field := range map[string]string{
		`{"enabled":true}`:                                      "host",
		`{"enabled":true,"host":"smtp.example.com"}`:            "fromAddress",
		`{"host":"smtp example"}`:                               "host",
		`{"host":"smtp.example.com\r\nX: y"}`:                   "host",
		`{"port":0}`:                                            "port",
		`{"port":70000}`:                                        "port",
		`{"security":"ssl"}`:                                    "security",
		`{"username":"a\nb"}`:                                   "username",
		`{"fromAddress":"not-an-address"}`:                      "fromAddress",
		`{"fromAddress":"a@b.c\r\nBcc: x@y.z"}`:                 "fromAddress",
		`{"fromName":"Box\nShip"}`:                              "fromName",
		`{"publicUrl":"boxship.example.com"}`:                   "publicUrl",
		`{"publicUrl":"https://boxship.example.com/app"}`:       "publicUrl",
		`{"publicUrl":"https://boxship.example.com/?x=1"}`:      "publicUrl",
		`{"hostOfflineMinutes":0}`:                              "hostOfflineMinutes",
		`{"hostOfflineMinutes":1441}`:                           "hostOfflineMinutes",
		`{"username":"u","password":"a\nb"}`:                    "password",
		`{"host":"relay.lan","security":"none","username":"u"}`: "security",
	} {
		b4WantField(t, e.admin.do(e.h, "PUT", "/api/settings/email", body), 400, field)
	}
	if rec := e.admin.do(e.h, "PUT", "/api/settings/email", `{"nope":1}`); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	// Nothing of the refused bodies was stored.
	if rows, _ := e.st.GetSettings(context.Background(), "email."); len(rows) != 0 {
		t.Fatalf("rows %v", rows)
	}
	// A relay on localhost may be used without encryption, and "" is a
	// valid public address.
	if rec := e.admin.do(e.h, "PUT", "/api/settings/email",
		`{"enabled":true,"host":"127.0.0.1","port":25,"security":"none","username":"u","password":"p","fromAddress":"a@b.c","publicUrl":""}`); rec.Code != 200 {
		t.Fatalf("localhost relay: %d %s", rec.Code, rec.Body)
	}
	// The stored password is never sent to another server or account
	// without being typed again.
	b4WantField(t, e.admin.do(e.h, "PUT", "/api/settings/email", `{"host":"localhost"}`), 400, "password")
	b4WantField(t, e.admin.do(e.h, "PUT", "/api/settings/email", `{"username":"other"}`), 400, "password")
	if rec := e.admin.do(e.h, "PUT", "/api/settings/email", `{"host":"localhost","password":"p2"}`); rec.Code != 200 {
		t.Fatalf("host with the password: %d %s", rec.Code, rec.Body)
	}
}

func TestEmailTest(t *testing.T) {
	e := newEmailEnv(t, nil)
	test := func(body string) *httptest.ResponseRecorder {
		return e.admin.do(e.h, "POST", "/api/settings/email/test", body)
	}
	b4WantField(t, test(`{"to":""}`), 400, "to")
	b4WantField(t, test(`{"to":"a@b.c\r\nBcc: x@y.z"}`), 400, "to")
	if rec := test(`{"to":"ada@example.org"}`); rec.Code != 409 {
		t.Fatalf("email off: %d %s", rec.Code, rec.Body)
	}
	e.enable(t, "")
	if rec := test(`{"to":"ada@example.org"}`); rec.Code != 204 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	sent := e.mails()
	if len(sent) != 1 {
		t.Fatalf("%d mails", len(sent))
	}
	m := sent[0]
	wantCfg := mail.Config{Host: "smtp.example.com", Port: 587, Security: "starttls", Username: "mailer", Password: "relay-secret-1",
		FromAddress: "boxship@example.com", FromName: "BoxShip"}
	if m.cfg != wantCfg || m.To != "ada@example.org" || !strings.Contains(m.Subject, "test") || !strings.HasSuffix(m.Body, "\n\nBoxShip\n") {
		t.Fatalf("mail %+v", m)
	}
	// The relay's own words reach the administrator.
	e.mailer.err = errors.New("recipient refused: 550 5.1.1 no such user here")
	rec := test(`{"to":"ada@example.org"}`)
	b3Expect(t, rec, 502, "no such user here")
	if strings.Contains(e.log.String(), "relay-secret-1") {
		t.Fatal("the password was logged")
	}
}

func TestWelcomeEmail(t *testing.T) {
	e := newEmailEnv(t, nil)
	create := func(name, extra string) {
		t.Helper()
		rec := e.admin.do(e.h, "POST", "/api/users", `{"username":"`+name+`","password":"a-long-first-password"`+extra+`}`)
		if rec.Code != 201 {
			t.Fatalf("create %s: %d %s", name, rec.Code, rec.Body)
		}
	}
	// Email off: nothing.
	create("u1", `,"email":"u1@example.com"`)
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("mail while email is off: %+v", got)
	}
	e.enable(t, "")
	create("u2", "") // no address: nothing
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("mail without an address: %+v", got)
	}
	create("u3", `,"email":"u3@example.com","firstName":"Uma"`)
	got := e.mails()
	if len(got) != 1 || got[0].To != "u3@example.com" {
		t.Fatalf("mails %+v", got)
	}
	body := got[0].Body
	for _, want := range []string{"Hello Uma,", "User name: u3", "Sign in: https://boxship.example.com\n", "\n\nBoxShip\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "a-long-first-password") {
		t.Fatal("the welcome mail carries the password")
	}
	// Switched off.
	e.enable(t, `{"welcomeEmail":false}`)
	create("u4", `,"email":"u4@example.com"`)
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("mail with welcome off: %+v", got)
	}
	// A relay failure never fails the request; it is logged.
	e.enable(t, `{"welcomeEmail":true}`)
	e.mailer.err = errors.New("relay down")
	create("u5", `,"email":"u5@example.com"`)
	e.mails()
	if !strings.Contains(e.log.String(), "email not sent") || !strings.Contains(e.log.String(), "relay down") {
		t.Fatalf("no warning:\n%s", e.log)
	}
}

func agentHost(id, name string, st hosts.Status) hosts.Host {
	return hosts.Host{ID: id, Name: name, Kind: hosts.KindAgent, Status: st, Error: "the agent is not connected"}
}

func TestHostOfflineMails(t *testing.T) {
	e := newEmailEnv(t, nil)
	e.setEmail(t, e.admID, "admin@example.com")
	e.setEmail(t, e.bobID, "bob@example.com") // not an administrator: never mailed
	e.enable(t, `{"hostOfflineMinutes":10}`)
	ctx := context.Background()
	const a, b = "aaaaaaaaaaaa", "bbbbbbbbbbbb"
	local := hosts.Host{ID: hosts.LocalID, Name: "local", Kind: hosts.KindLocal, Status: hosts.Unreachable}
	check := func(list ...hosts.Host) []sentMail {
		t.Helper()
		e.srv.checkHosts(ctx, append(list, local), e.clock())
		return e.mails()
	}
	none := func(what string, got []sentMail) {
		t.Helper()
		if len(got) != 0 {
			t.Fatalf("%s: %+v", what, got)
		}
	}

	// The server just started and nothing is connected yet: no mail, the
	// delay starts now. A pending host never counts.
	none("at start", check(agentHost(a, "nas", hosts.Offline), agentHost(b, "pi", hosts.Pending)))
	e.advance(9 * time.Minute)
	none("before the delay", check(agentHost(a, "nas", hosts.Unreachable), agentHost(b, "pi", hosts.Pending)))
	// A flap: back for a moment, then down again. The delay starts over.
	none("back before any mail", check(agentHost(a, "nas", hosts.Online), agentHost(b, "pi", hosts.Pending)))
	none("down again", check(agentHost(a, "nas", hosts.Offline), agentHost(b, "pi", hosts.Pending)))
	e.advance(9 * time.Minute)
	none("flap does not add up", check(agentHost(a, "nas", hosts.Offline), agentHost(b, "pi", hosts.Pending)))
	since := e.clock().Add(-9 * time.Minute)
	e.advance(time.Minute)
	got := check(agentHost(a, "nas", hosts.Offline), agentHost(b, "pi", hosts.Pending))
	if len(got) != 1 || got[0].To != "admin@example.com" || got[0].Subject != "BoxShip: host nas is offline" {
		t.Fatalf("offline mail %+v", got)
	}
	for _, want := range []string{`"nas"`, mailTime(since), "Status: the agent is not connected", "Host: https://boxship.example.com/hosts/" + a, "\n\nBoxShip\n"} {
		if !strings.Contains(got[0].Body, want) {
			t.Errorf("body lacks %q:\n%s", want, got[0].Body)
		}
	}
	// One mail only, however long it stays down, also while refused.
	e.advance(time.Hour)
	none("still offline", check(agentHost(a, "nas", hosts.Offline)))
	none("refused", check(agentHost(a, "nas", hosts.Refused)))
	// A failed read of the hosts (empty list) forgets nothing.
	none("empty list", check())
	// Back online: one mail, then silence.
	got = check(agentHost(a, "nas", hosts.Online))
	if len(got) != 1 || got[0].Subject != "BoxShip: host nas is back online" || !strings.Contains(got[0].Body, mailTime(since)) {
		t.Fatalf("back online mail %+v", got)
	}
	none("online", check(agentHost(a, "nas", hosts.Online)))

	// A removed host is forgotten: no "back online" for a new host, and a
	// local host is never mailed about (it was unreachable all along).
	none("down", check(agentHost(a, "nas", hosts.Offline), agentHost(b, "pi", hosts.Online)))
	e.advance(11 * time.Minute)
	if got := check(agentHost(a, "nas", hosts.Offline), agentHost(b, "pi", hosts.Online)); len(got) != 1 {
		t.Fatalf("second outage: %+v", got)
	}
	none("removed", check(agentHost(b, "pi", hosts.Online)))
	none("re-added", check(agentHost(a, "nas", hosts.Online), agentHost(b, "pi", hosts.Online)))

	// Notifications off: the outage is still timed, nothing is sent.
	e.enable(t, `{"notifyHostOffline":false}`)
	none("off", check(agentHost(b, "pi", hosts.Offline)))
	e.advance(time.Hour)
	none("off, after the delay", check(agentHost(b, "pi", hosts.Offline)))
	none("off, back", check(agentHost(b, "pi", hosts.Online)))

	// Many hosts: one pass, one mail per host, no goroutine left waiting.
	e.enable(t, `{"notifyHostOffline":true,"hostOfflineMinutes":1}`)
	var many []hosts.Host
	for i := 0; i < 40; i++ {
		id := "h" + strings.Repeat(string(rune('a'+i%26)), 10) + string(rune('a'+i/26))
		many = append(many, agentHost(id, "host-"+id, hosts.Offline))
	}
	none("many, at first", check(many...))
	e.advance(2 * time.Minute)
	if got := check(many...); len(got) != 40 {
		t.Fatalf("%d mails for 40 hosts", len(got))
	}
}

func TestAutoUpdateMails(t *testing.T) {
	h := hosts.Host{ID: "aaaaaaaaaaaa", Name: "nas"}
	job := updates.Job{Kind: updates.JobHostAll, Status: updates.JobFailed, Items: []updates.JobItem{
		{Kind: updates.JobContainer, Target: "web", Status: updates.JobDone},
		{Kind: updates.JobContainer, Target: "db", Status: updates.JobRolledBack, Error: "the new container did not become healthy"},
		{Kind: updates.JobStack, Target: "blog", Status: updates.JobFailed, Error: "pull failed"},
		{Kind: updates.JobContainer, Target: "busy", Status: updates.JobFailed, Error: "the container is busy"},
		{Kind: updates.JobContainer, Target: "later", Status: updates.JobSkipped},
	}}
	notTried := map[string]bool{"container/busy": true}
	v := defaultEmailSettings()
	v.Enabled, v.PublicURL = true, "https://boxship.example.com"

	subject, body, ok := autoUpdateMail(v, h, job, notTried)
	if !ok || subject != "BoxShip: automatic update failed on nas" {
		t.Fatalf("%v %q", ok, subject)
	}
	for _, want := range []string{
		`host "nas"`, "- container db: the new container did not become healthy (the previous version is running again)",
		"- stack blog: pull failed", "Updated:\n- container web", "Updates: https://boxship.example.com/hosts/aaaaaaaaaaaa/updates", "\n\nBoxShip\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "busy") || strings.Contains(body, "later") {
		t.Fatalf("items that never ran are reported:\n%s", body)
	}

	// Failures off, successes on: the mail is about what was updated.
	v.NotifyUpdateFailed, v.NotifyUpdateSucceeded = false, true
	subject, body, ok = autoUpdateMail(v, h, job, notTried)
	if !ok || subject != "BoxShip: automatic update done on nas" || !strings.Contains(body, "- container web") || strings.Contains(body, "pull failed") {
		t.Fatalf("%v %q\n%s", ok, subject, body)
	}
	// Both off, or nothing to tell: no mail.
	v.NotifyUpdateSucceeded = false
	if _, _, ok := autoUpdateMail(v, h, job, notTried); ok {
		t.Fatal("mail with both switches off")
	}
	v.NotifyUpdateFailed, v.NotifyUpdateSucceeded = true, true
	onlyBusy := updates.Job{Items: job.Items[3:]}
	if _, _, ok := autoUpdateMail(v, h, onlyBusy, notTried); ok {
		t.Fatal("mail about items that never ran")
	}
	// The default: failures only.
	v = defaultEmailSettings()
	done := updates.Job{Status: updates.JobDone, Items: job.Items[:1]}
	if _, _, ok := autoUpdateMail(v, h, done, nil); ok {
		t.Fatal("success mail by default")
	}
	if _, body, ok := autoUpdateMail(v, h, job, nil); !ok || strings.Contains(body, "Updates: ") {
		t.Fatalf("failure mail by default, without a link when no address is set: %v\n%s", ok, body)
	}

	// Through the server: every administrator with an address, nobody else,
	// and nothing while email is off.
	e := newEmailEnv(t, nil)
	e.setEmail(t, e.admID, "admin@example.com")
	e.setEmail(t, e.bobID, "bob@example.com")
	if _, err := e.st.CreateUserWithProfile(context.Background(), "root2", "h", true, "", "", "root2@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateUserWithProfile(context.Background(), "root3", "h", true, "", "", ""); err != nil {
		t.Fatal(err)
	}
	e.srv.mailAutoUpdateResult(h, job, notTried)
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("mail while email is off: %+v", got)
	}
	e.enable(t, "")
	e.srv.mailAutoUpdateResult(h, job, notTried)
	got := e.mails()
	if len(got) != 2 || got[0].To != "admin@example.com" || got[1].To != "root2@example.com" || got[0].Subject != "BoxShip: automatic update failed on nas" {
		t.Fatalf("mails %+v", got)
	}
	e.srv.mailAutoUpdateResult(h, done, nil)
	if got := e.mails(); len(got) != 0 {
		t.Fatalf("success mail by default: %+v", got)
	}
	e.enable(t, `{"notifyUpdateSucceeded":true}`)
	e.srv.mailAutoUpdateResult(h, done, nil)
	if got := e.mails(); len(got) != 2 || got[0].Subject != "BoxShip: automatic update done on nas" {
		t.Fatalf("success mails %+v", got)
	}
}

// The outage that takes a host offline often stops the mail too: the
// "offline" mail is tried again, only for those who did not get it.
func TestHostOfflineMailIsRetried(t *testing.T) {
	e := newEmailEnv(t, nil)
	ctx := context.Background()
	e.setEmail(t, e.admID, "admin@example.com")
	if _, err := e.st.CreateUserWithProfile(ctx, "root2", "h", true, "", "", "root2@example.com"); err != nil {
		t.Fatal(err)
	}
	e.enable(t, `{"hostOfflineMinutes":1}`)
	const a = "aaaaaaaaaaaa"
	pass := func(st hosts.Status) string {
		t.Helper()
		e.srv.checkHosts(ctx, []hosts.Host{agentHost(a, "nas", st)}, e.clock())
		var to []string
		for _, m := range e.mails() {
			to = append(to, m.To)
		}
		return strings.Join(to, ",")
	}
	pass(hosts.Offline)
	e.advance(2 * time.Minute)
	e.mailer.err = errors.New("relay down")
	if got := pass(hosts.Offline); got != "" {
		t.Fatalf("sent %q", got)
	}
	if got := pass(hosts.Offline); got != "" { // at once: too early for a second try
		t.Fatalf("sent %q", got)
	}
	e.mailer.err, e.mailer.refuse = nil, map[string]bool{"root2@example.com": true}
	e.advance(31 * time.Second)
	if got := pass(hosts.Offline); got != "admin@example.com" {
		t.Fatalf("second try: %q", got)
	}
	e.mailer.refuse = nil
	e.advance(61 * time.Second)
	if got := pass(hosts.Offline); got != "root2@example.com" {
		t.Fatalf("third try: %q", got)
	}
	e.advance(time.Hour)
	if got := pass(hosts.Offline); got != "" {
		t.Fatalf("sent again: %q", got)
	}
	if got := pass(hosts.Online); strings.Count(got, "@") != 2 {
		t.Fatalf("back online: %q", got)
	}

	// Nobody was told: no "back online" either, and the tries end.
	e.mailer.err = errors.New("relay down")
	pass(hosts.Offline)
	for range hostMailTries + 5 {
		e.advance(time.Hour)
		pass(hosts.Offline)
	}
	e.mailer.err = nil
	e.advance(time.Hour)
	if got := pass(hosts.Offline) + pass(hosts.Online); got != "" {
		t.Fatalf("sent %q", got)
	}
}

// Each recipient has the whole time of a mail.
func TestDeliverTimeoutPerRecipient(t *testing.T) {
	e := newEmailEnv(t, nil)
	e.enable(t, "")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second) // the others used it up
	defer cancel()
	if !e.srv.deliver(ctx, "test", []string{"a@example.com"}, "s", "b") || e.mailer.ttl < mailSendTimeout/2 {
		t.Fatalf("time left for the recipient: %s", e.mailer.ttl)
	}
}
