package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/store"
)

// Authenticator data flags (WebAuthn §6.1).
const (
	pkFlagUP = 0x01 // user present
	pkFlagUV = 0x04 // user verified
	pkFlagBE = 0x08 // backup eligible
	pkFlagAT = 0x40 // attested credential data follows
)

var b64 = base64.RawURLEncoding

// softAuth is a software authenticator holding one ES256 passkey: it
// answers the options the server hands out the way a browser and a
// platform authenticator do (attestation "none"), so the tests run real
// ceremonies through the real verification.
type softAuth struct {
	t          *testing.T
	key        *ecdsa.PrivateKey
	credID     []byte
	userHandle []byte // learned at registration
	origin     string // what the browser puts in clientDataJSON
	rpID       string // what the authenticator hashes; "" = as the options say
	flags      byte
	counter    uint32
}

func newSoftAuth(t *testing.T, origin string) *softAuth {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &softAuth{t: t, key: key, credID: id, origin: origin, flags: pkFlagUP | pkFlagUV}
}

func (a *softAuth) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin, "crossOrigin": false})
	return b
}

func (a *softAuth) authData(rpID string, flags byte, attested []byte) []byte {
	if a.rpID != "" {
		rpID = a.rpID
	}
	h := sha256.Sum256([]byte(rpID))
	out := append(h[:], flags)
	out = binary.BigEndian.AppendUint32(out, a.counter)
	return append(out, attested...)
}

// create answers PublicKeyCredentialCreationOptions (JSON) with what
// PublicKeyCredential.toJSON() gives after navigator.credentials.create.
func (a *softAuth) create(options json.RawMessage) string {
	a.t.Helper()
	var o struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		a.t.Fatalf("creation options %s: %v", options, err)
	}
	handle, err := b64.DecodeString(o.User.ID)
	if err != nil {
		a.t.Fatalf("user.id %q: %v", o.User.ID, err)
	}
	a.userHandle = handle
	pub, err := webauthncbor.Marshal(map[int]any{
		1: 2, 3: -7, -1: 1, // EC2, ES256, P-256
		-2: a.key.X.FillBytes(make([]byte, 32)), -3: a.key.Y.FillBytes(make([]byte, 32)),
	})
	if err != nil {
		a.t.Fatal(err)
	}
	attested := make([]byte, 16) // AAGUID: zeros
	attested = binary.BigEndian.AppendUint16(attested, uint16(len(a.credID)))
	attested = append(append(attested, a.credID...), pub...)
	att, err := webauthncbor.Marshal(map[string]any{
		"fmt": "none", "attStmt": map[string]any{}, "authData": a.authData(o.RP.ID, a.flags|pkFlagAT, attested),
	})
	if err != nil {
		a.t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", o.Challenge)),
			"attestationObject": b64.EncodeToString(att),
			"transports":        []string{"internal", "hybrid"},
		},
	})
	return string(out)
}

// get answers PublicKeyCredentialRequestOptions (JSON) with what
// PublicKeyCredential.toJSON() gives after navigator.credentials.get.
func (a *softAuth) get(options json.RawMessage) string {
	a.t.Helper()
	var o struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
	}
	if err := json.Unmarshal(options, &o); err != nil {
		a.t.Fatalf("request options %s: %v", options, err)
	}
	clientData := a.clientData("webauthn.get", o.Challenge)
	authData := a.authData(o.RPID, a.flags, nil)
	cdh := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(append([]byte{}, authData...), cdh[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		a.t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(clientData),
			"authenticatorData": b64.EncodeToString(authData),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(a.userHandle),
		},
	})
	return string(out)
}

// pkEnv is a b4Env opened at http://localhost:8080 (where passkeys work
// without HTTPS), with bob signed in.
type pkEnv struct {
	*b4Env
	host   string
	origin string
	bob    session
	admin  session
}

func newPkEnv(t *testing.T, mutate func(*Deps)) *pkEnv {
	t.Helper()
	e := &pkEnv{b4Env: b4NewEnv(t, mutate), host: "localhost:8080", origin: "http://localhost:8080"}
	e.bob, _ = b4Login(t, e.b4Env, "bob")
	e.admin, _ = b4Login(t, e.b4Env, "admin")
	return e
}

// req sends a request to the env's host: with the session's cookie and
// CSRF token, or (s == nil) as the sign-in page does.
func (e *pkEnv) req(s *session, method, path, body string) *httptest.ResponseRecorder {
	return pkRequest(e.h, e.host, s, method, path, body, nil)
}

func pkRequest(h http.Handler, host string, s *session, method, path, body string, hdr map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(body))
	req.RemoteAddr = "192.0.2.1:5555"
	req.Header.Set("X-Requested-With", "boxship")
	if s != nil {
		req.Header.Set(csrfHeader, s.csrf)
		req.AddCookie(s.cookie)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type pkBegin struct {
	ChallengeID string          `json:"challengeId"`
	PublicKey   json.RawMessage `json:"publicKey"`
}

func pkDecode[T any](t *testing.T, rec *httptest.ResponseRecorder, code int) T {
	t.Helper()
	var out T
	if rec.Code != code {
		t.Fatalf("status %d, want %d: %s", rec.Code, code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	return out
}

// pkWantError checks the status and the exact {"error"} text.
func pkWantError(t *testing.T, rec *httptest.ResponseRecorder, code int, msg string) {
	t.Helper()
	var body struct{ Error, Field string }
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != code || body.Error != msg {
		t.Fatalf("want %d %q, got %d %s", code, msg, rec.Code, rec.Body)
	}
}

func pkCreds(code string) string {
	b, _ := json.Marshal(map[string]string{"password": testPassword, "code": code})
	return string(b)
}

func pkFinishBody(challengeID, name, credential string) string {
	m := map[string]any{"challengeId": challengeID, "credential": json.RawMessage(credential)}
	if name != "" {
		m["name"] = name
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// beginRegister starts a registration for s (code "" when two-factor is off).
func (e *pkEnv) beginRegister(t *testing.T, s session, code string) pkBegin {
	t.Helper()
	rec := e.req(&s, "POST", "/api/account/passkeys/begin", pkCreds(code))
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the challenge may be cached")
	}
	return pkDecode[pkBegin](t, rec, 200)
}

// register adds a's passkey to the account of s and returns it.
func (e *pkEnv) register(t *testing.T, s session, a *softAuth, name string) passkeyJSON {
	t.Helper()
	b := e.beginRegister(t, s, "")
	rec := e.req(&s, "POST", "/api/account/passkeys/finish", pkFinishBody(b.ChallengeID, name, a.create(b.PublicKey)))
	return pkDecode[passkeyJSON](t, rec, 201)
}

func (e *pkEnv) beginLogin(t *testing.T) pkBegin {
	t.Helper()
	return pkDecode[pkBegin](t, e.req(nil, "POST", "/api/auth/passkey/begin", ""), 200)
}

// signIn runs a whole passkey sign-in with a.
func (e *pkEnv) signIn(t *testing.T, a *softAuth) *httptest.ResponseRecorder {
	t.Helper()
	b := e.beginLogin(t)
	return e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b.ChallengeID, "", a.get(b.PublicKey)))
}

func (e *pkEnv) passkeys(t *testing.T, s session) []passkeyJSON {
	t.Helper()
	return pkDecode[[]passkeyJSON](t, e.req(&s, "GET", "/api/account/passkeys", ""), 200)
}

func (e *pkEnv) logged(text string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return strings.Contains(e.log.String(), text)
}

func TestPasskeyRegisterAndSignIn(t *testing.T) {
	e := newPkEnv(t, nil)
	ctx := context.Background()
	if list := e.passkeys(t, e.bob); list == nil || len(list) != 0 {
		t.Fatalf("list before: %v", list)
	}
	first, last := "Bob", "Builder"
	if err := e.st.SetUserProfile(ctx, e.bobID, store.Profile{FirstName: &first, LastName: &last}); err != nil {
		t.Fatal(err)
	}

	// The options a browser gets for navigator.credentials.create.
	b := e.beginRegister(t, e.bob, "")
	var opts struct {
		RP   struct{ ID, Name string }
		User struct{ ID, Name, DisplayName string }
		// Challenge and ids are base64url, as parseCreationOptionsFromJSON wants.
		Challenge              string
		Timeout                int
		Attestation            string
		PubKeyCredParams       []struct{ Type string }
		ExcludeCredentials     []struct{ ID string }
		AuthenticatorSelection struct {
			ResidentKey        string
			RequireResidentKey bool
			UserVerification   string
		}
	}
	if err := json.Unmarshal(b.PublicKey, &opts); err != nil {
		t.Fatal(err)
	}
	handle, err := b64.DecodeString(opts.User.ID)
	if err != nil || len(handle) != 32 {
		t.Fatalf("user handle %q: %v", opts.User.ID, err)
	}
	if challenge, err := b64.DecodeString(opts.Challenge); err != nil || len(challenge) < 32 {
		t.Fatalf("challenge %q: %v", opts.Challenge, err)
	}
	sel := opts.AuthenticatorSelection
	if opts.RP.ID != "localhost" || opts.RP.Name != "BoxShip" || opts.User.Name != "bob" || opts.User.DisplayName != "Bob Builder" ||
		opts.Attestation != "none" || sel.ResidentKey != "required" || !sel.RequireResidentKey || sel.UserVerification != "required" ||
		opts.Timeout != 300000 || len(opts.PubKeyCredParams) == 0 || len(opts.ExcludeCredentials) != 0 || len(b.ChallengeID) < 40 {
		t.Fatalf("creation options: %s", b.PublicKey)
	}

	phone := newSoftAuth(t, e.origin)
	rec := e.req(&e.bob, "POST", "/api/account/passkeys/finish", pkFinishBody(b.ChallengeID, "  Phone  ", phone.create(b.PublicKey)))
	added := pkDecode[passkeyJSON](t, rec, 201)
	if added.ID == 0 || added.Name != "Phone" || !added.CreatedAt.Equal(e.clock()) || added.LastUsedAt != nil {
		t.Fatalf("added %+v", added)
	}
	if !strings.Contains(rec.Body.String(), `"lastUsedAt":null`) || strings.Contains(rec.Body.String(), "credential") {
		t.Fatalf("passkey JSON: %s", rec.Body)
	}
	if !e.logged(`msg="passkey added"`) {
		t.Error("adding a passkey was not logged")
	}
	stored, _ := e.st.ListPasskeys(ctx, e.bobID)
	if len(stored) != 1 || string(stored[0].CredentialID) != string(phone.credID) || stored[0].Transports != "internal,hybrid" {
		t.Fatalf("stored %+v", stored)
	}

	// A second registration excludes the first passkey and keeps the handle.
	b2 := e.beginRegister(t, e.bob, "")
	if !strings.Contains(string(b2.PublicKey), `"excludeCredentials":[{"type":"public-key","id":"`+b64.EncodeToString(phone.credID)+`"`) ||
		!strings.Contains(string(b2.PublicKey), `"id":"`+opts.User.ID+`"`) {
		t.Fatalf("second creation options: %s", b2.PublicKey)
	}

	// Sign in: no user name, no password, no cookie on the way in.
	e.advance(time.Minute)
	lb := e.beginLogin(t)
	var req struct {
		Challenge, RPID, UserVerification string
		Timeout                           int
		AllowCredentials                  []any
	}
	if err := json.Unmarshal(lb.PublicKey, &req); err != nil {
		t.Fatal(err)
	}
	if req.RPID != "localhost" || req.UserVerification != "required" || len(req.AllowCredentials) != 0 || req.Timeout != 300000 {
		t.Fatalf("request options: %s", lb.PublicKey)
	}
	rec = e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(lb.ChallengeID, "", phone.get(lb.PublicKey)))
	out := pkDecode[sessionJSON](t, rec, 200)
	if out.User.ID != e.bobID || out.User.Username != "bob" || out.CSRFToken == "" || out.User.FirstName != "Bob" {
		t.Fatalf("session %s", rec.Body)
	}
	// The same body shape as a password sign-in.
	var viaPassword, viaPasskey map[string]any
	_ = json.Unmarshal(login(e.h, "bob", testPassword, nil).Body.Bytes(), &viaPassword)
	_ = json.Unmarshal(rec.Body.Bytes(), &viaPasskey)
	if len(viaPasskey) != len(viaPassword) || len(viaPasskey["user"].(map[string]any)) != len(viaPassword["user"].(map[string]any)) {
		t.Fatalf("passkey sign-in answers %s", rec.Body)
	}
	cookie := sessionCookie(t, rec)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Secure {
		t.Fatalf("cookie %+v", cookie)
	}
	s := session{cookie: cookie, csrf: out.CSRFToken}
	if code, me := b4Me(t, e.b4Env, s); code != 200 || me.Username != "bob" {
		t.Fatalf("me with the passkey session: %d %+v", code, me)
	}
	if !e.logged(`msg="signed in with a passkey"`) || !e.logged("passkey=Phone") {
		t.Error("the sign-in was not logged as a passkey sign-in")
	}
	list := e.passkeys(t, s)
	if len(list) != 1 || list[0].LastUsedAt == nil || !list[0].LastUsedAt.Equal(e.clock()) {
		t.Fatalf("list after sign-in %+v", list)
	}
}

func TestPasskeySignInSkipsTwoFactor(t *testing.T) {
	e := newPkEnv(t, nil)
	secret, _ := b4Enable2FA(t, e.b4Env, e.bob)

	// Adding a passkey now needs a code too.
	b4WantField(t, e.req(&e.bob, "POST", "/api/account/passkeys/begin", pkCreds("")), 400, "code")
	b4WantField(t, e.req(&e.bob, "POST", "/api/account/passkeys/begin", pkCreds("000000")), 400, "code")
	wrong, _ := json.Marshal(map[string]string{"password": "not the password", "code": e.b4Code(secret)})
	b4WantField(t, e.req(&e.bob, "POST", "/api/account/passkeys/begin", string(wrong)), 400, "password")
	key := newSoftAuth(t, e.origin)
	b := e.beginRegister(t, e.bob, e.b4Code(secret))
	added := pkDecode[passkeyJSON](t, e.req(&e.bob, "POST", "/api/account/passkeys/finish", pkFinishBody(b.ChallengeID, "Key", key.create(b.PublicKey))), 201)

	// The password alone still stops at the code step …
	if s, challenge := b4Login(t, e.b4Env, "bob"); challenge == "" || s.cookie != nil {
		t.Fatal("password sign-in did not ask for a code")
	}
	// … the passkey is a whole sign-in.
	rec := e.signIn(t, key)
	out := pkDecode[sessionJSON](t, rec, 200)
	if !out.User.TwoFactorEnabled || out.User.Username != "bob" {
		t.Fatalf("session %s", rec.Body)
	}
	s := session{cookie: sessionCookie(t, rec), csrf: out.CSRFToken}
	if code, _ := b4Me(t, e.b4Env, s); code != 200 {
		t.Fatalf("me: %d", code)
	}

	// Removing it needs the password and a code.
	path := "/api/account/passkeys/" + b4Itoa(added.ID) + "/remove"
	e.advance(30 * time.Second)
	b4WantField(t, e.req(&s, "POST", path, pkCreds("")), 400, "code")
	if rec := e.req(&s, "POST", path, pkCreds(e.b4Code(secret))); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
}

func TestPasskeySignInRefusals(t *testing.T) {
	e := newPkEnv(t, nil)
	key := newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	refused := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		pkWantError(t, rec, 401, "this passkey was not accepted")
		e.advance(time.Minute) // stay under the sign-in attempts per address (attempts.go)
		for _, c := range rec.Result().Cookies() {
			if c.Name == sessionCookieName {
				t.Fatalf("%s: a cookie was set", what)
			}
		}
	}

	// Another site's page relays the ceremony: the browser signs its origin.
	evil := *key
	evil.origin = "https://localhost.example.net"
	refused("wrong origin", e.signIn(t, &evil))
	evil.origin = "http://localhost:9090" // the same host on another port is another origin
	refused("wrong port", e.signIn(t, &evil))
	// A passkey made for another relying party.
	other := *key
	other.rpID = "example.net"
	refused("wrong relying party", e.signIn(t, &other))

	// The authenticator did not verify the user (no PIN, no biometrics).
	noUV := *key
	noUV.flags = pkFlagUP
	refused("user not verified", e.signIn(t, &noUV))

	// A passkey this server never saw, with a made-up or a real user handle.
	stranger := newSoftAuth(t, e.origin)
	stranger.userHandle = make([]byte, 32)
	refused("unknown user handle", e.signIn(t, stranger))
	stranger.userHandle = key.userHandle
	refused("unknown credential", e.signIn(t, stranger))
	// The right credential id signed with another key.
	forged := newSoftAuth(t, e.origin)
	forged.credID, forged.userHandle = key.credID, key.userHandle
	refused("bad signature", e.signIn(t, forged))
	// A registered passkey claiming another account.
	admKey := newSoftAuth(t, e.origin)
	e.register(t, e.admin, admKey, "Admin key")
	swapped := *key
	swapped.userHandle = admKey.userHandle
	refused("another user's handle", e.signIn(t, &swapped))

	// An answer to a challenge the server did not hand out, or to none.
	b := e.beginLogin(t)
	answer := key.get(b.PublicKey)
	refused("made-up challenge id", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody("nope", "", answer)))
	refused("no challenge id", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody("", "", answer)))
	b2 := e.beginLogin(t)
	refused("answer to another challenge", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b2.ChallengeID, "", answer)))
	// Not a credential at all.
	b3 := e.beginLogin(t)
	refused("garbage", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b3.ChallengeID, "", `{"id":"x"}`)))
	// A registration challenge is not a sign-in challenge.
	rb := e.beginRegister(t, e.bob, "")
	refused("registration challenge", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(rb.ChallengeID, "", answer)))

	// Replay: the same answer works once.
	b = e.beginLogin(t)
	answer = key.get(b.PublicKey)
	if rec := e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b.ChallengeID, "", answer)); rec.Code != 200 {
		t.Fatalf("first use: %d %s", rec.Code, rec.Body)
	}
	refused("replay", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b.ChallengeID, "", answer)))

	// Expiry: five minutes, on the server's clock.
	b = e.beginLogin(t)
	answer = key.get(b.PublicKey)
	e.advance(passkeyCeremonyTTL)
	refused("expired", e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b.ChallengeID, "", answer)))
	b = e.beginLogin(t)
	e.advance(passkeyCeremonyTTL - time.Second)
	if rec := e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b.ChallengeID, "", key.get(b.PublicKey))); rec.Code != 200 {
		t.Fatalf("just before expiry: %d %s", rec.Code, rec.Body)
	}

	// Both public routes need the header a cross-site form cannot set.
	for _, path := range []string{"/api/auth/passkey/begin", "/api/auth/passkey/finish"} {
		if rec := pkRequest(e.h, e.host, nil, "POST", path, `{}`, map[string]string{"X-Requested-With": ""}); rec.Code != 403 {
			t.Fatalf("%s without X-Requested-With: %d", path, rec.Code)
		}
	}
	// A removed passkey stops working; so does every passkey of a deleted user.
	list := e.passkeys(t, e.bob)
	if rec := e.req(&e.bob, "POST", "/api/account/passkeys/"+b4Itoa(list[0].ID)+"/remove", pkCreds("")); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	refused("removed passkey", e.signIn(t, key))
	carol := newSoftAuth(t, e.origin)
	e.register(t, e.bob, carol, "Second")
	if rec := e.signIn(t, carol); rec.Code != 200 {
		t.Fatalf("new passkey: %d %s", rec.Code, rec.Body)
	}
	if err := e.st.DeleteUser(context.Background(), e.bobID); err != nil {
		t.Fatal(err)
	}
	refused("deleted user", e.signIn(t, carol))
}

func TestPasskeyRegistrationRefusals(t *testing.T) {
	e := newPkEnv(t, nil)
	const notAdded = "this passkey could not be added"
	finish := func(s session, challengeID, name, credential string) *httptest.ResponseRecorder {
		return e.req(&s, "POST", "/api/account/passkeys/finish", pkFinishBody(challengeID, name, credential))
	}

	// Starting needs the current password.
	wrong, _ := json.Marshal(map[string]string{"password": "not the password"})
	b4WantField(t, e.req(&e.bob, "POST", "/api/account/passkeys/begin", string(wrong)), 400, "password")

	// Wrong origin, wrong relying party, user not verified.
	for name, change := range map[string]func(*softAuth){
		"origin":        func(a *softAuth) { a.origin = "https://localhost.example.net" },
		"relying party": func(a *softAuth) { a.rpID = "example.net" },
		"not verified":  func(a *softAuth) { a.flags = pkFlagUP },
	} {
		a := newSoftAuth(t, e.origin)
		change(a)
		b := e.beginRegister(t, e.bob, "")
		pkWantError(t, finish(e.bob, b.ChallengeID, "Key", a.create(b.PublicKey)), 400, notAdded)
		t.Log("refused:", name)
	}

	// A bad name is a field error and does not use the challenge up.
	a := newSoftAuth(t, e.origin)
	b := e.beginRegister(t, e.bob, "")
	answer := a.create(b.PublicKey)
	for _, name := range []string{"", "   ", strings.Repeat("n", 65), "two\nlines"} {
		b4WantField(t, finish(e.bob, b.ChallengeID, name, answer), 400, "name")
	}
	// Another user cannot finish bob's registration (and it is used up by the try).
	pkWantError(t, finish(e.admin, b.ChallengeID, "Key", answer), 400, notAdded)
	pkWantError(t, finish(e.bob, b.ChallengeID, "Key", answer), 400, notAdded)

	// A sign-in challenge is not a registration challenge.
	lb := e.beginLogin(t)
	pkWantError(t, finish(e.bob, lb.ChallengeID, "Key", answer), 400, notAdded)

	// Replay and expiry.
	b = e.beginRegister(t, e.bob, "")
	answer = a.create(b.PublicKey)
	if rec := finish(e.bob, b.ChallengeID, strings.Repeat("é", 64), answer); rec.Code != 201 {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	pkWantError(t, finish(e.bob, b.ChallengeID, "Again", answer), 400, notAdded)
	a2 := newSoftAuth(t, e.origin)
	b = e.beginRegister(t, e.bob, "")
	e.advance(passkeyCeremonyTTL)
	pkWantError(t, finish(e.bob, b.ChallengeID, "Late", a2.create(b.PublicKey)), 400, notAdded)

	// The same credential cannot be added twice, by anyone.
	b = e.beginRegister(t, e.bob, "")
	pkWantError(t, finish(e.bob, b.ChallengeID, "Twice", a.create(b.PublicKey)), 400, notAdded)
	ab := e.beginRegister(t, e.admin, "")
	pkWantError(t, finish(e.admin, ab.ChallengeID, "Stolen id", a.create(ab.PublicKey)), 400, notAdded)

	if list := e.passkeys(t, e.bob); len(list) != 1 {
		t.Fatalf("bob has %d passkeys, want 1", len(list))
	}
	if list := e.passkeys(t, e.admin); len(list) != 0 {
		t.Fatalf("admin has %d passkeys, want 0", len(list))
	}

	// Account routes need a session and its CSRF token.
	noCSRF := e.bob
	noCSRF.csrf = ""
	if rec := e.req(&noCSRF, "POST", "/api/account/passkeys/begin", pkCreds("")); rec.Code != 403 {
		t.Fatalf("begin without CSRF token: %d", rec.Code)
	}
	for _, r := range [][2]string{{"GET", "/api/account/passkeys"}, {"POST", "/api/account/passkeys/begin"}, {"POST", "/api/account/passkeys/finish"}} {
		if rec := e.req(nil, r[0], r[1], `{}`); rec.Code != 401 {
			t.Fatalf("%s %s signed out: %d", r[0], r[1], rec.Code)
		}
	}
}

func TestPasskeyLimitOfTen(t *testing.T) {
	e := newPkEnv(t, nil)
	ctx := context.Background()
	add := func(n int) {
		t.Helper()
		_, err := e.st.AddPasskey(ctx, store.Passkey{UserID: e.bobID, CredentialID: []byte{byte(n)}, PublicKey: []byte{1},
			AAGUID: make([]byte, 16), Name: "key", CreatedAt: e.clock()}, maxPasskeys)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := range 9 {
		add(i)
	}
	// The tenth through the API; a second ceremony started before it is refused at the end.
	early := e.beginRegister(t, e.bob, "")
	e.register(t, e.bob, newSoftAuth(t, e.origin), "Tenth")
	const limit = "you already have 10 passkeys; remove one first"
	pkWantError(t, e.req(&e.bob, "POST", "/api/account/passkeys/finish",
		pkFinishBody(early.ChallengeID, "Eleventh", newSoftAuth(t, e.origin).create(early.PublicKey))), 409, limit)
	// At the limit, starting is refused before the password is even looked at.
	wrong, _ := json.Marshal(map[string]string{"password": "not the password"})
	pkWantError(t, e.req(&e.bob, "POST", "/api/account/passkeys/begin", string(wrong)), 409, limit)
	if list := e.passkeys(t, e.bob); len(list) != 10 {
		t.Fatalf("%d passkeys", len(list))
	}
	// The limit is per user.
	e.register(t, e.admin, newSoftAuth(t, e.origin), "Admin key")
}

func TestPasskeyRenameAndRemove(t *testing.T) {
	e := newPkEnv(t, nil)
	key := newSoftAuth(t, e.origin)
	p := e.register(t, e.bob, key, "Key")
	path := "/api/account/passkeys/" + b4Itoa(p.ID)

	renamed := pkDecode[passkeyJSON](t, e.req(&e.bob, "PATCH", path, `{"name":" Work laptop "}`), 200)
	if renamed.ID != p.ID || renamed.Name != "Work laptop" || !renamed.CreatedAt.Equal(p.CreatedAt) {
		t.Fatalf("renamed %+v", renamed)
	}
	b4WantField(t, e.req(&e.bob, "PATCH", path, `{"name":""}`), 400, "name")
	b4WantField(t, e.req(&e.bob, "PATCH", path, `{"name":"`+strings.Repeat("x", 65)+`"}`), 400, "name")
	// Another user's passkey, or none, is unknown.
	for _, rec := range []*httptest.ResponseRecorder{
		e.req(&e.admin, "PATCH", path, `{"name":"Mine"}`),
		e.req(&e.admin, "POST", path+"/remove", pkCreds("")),
		e.req(&e.bob, "PATCH", "/api/account/passkeys/999", `{"name":"x"}`),
		e.req(&e.bob, "POST", "/api/account/passkeys/999/remove", pkCreds("")),
		e.req(&e.bob, "POST", "/api/account/passkeys/abc/remove", pkCreds("")),
	} {
		pkWantError(t, rec, 404, "unknown passkey")
	}

	// Removing needs the current password; a wrong one keeps the browser signed in.
	wrong, _ := json.Marshal(map[string]string{"password": "not the password"})
	b4WantField(t, e.req(&e.bob, "POST", path+"/remove", string(wrong)), 400, "password")
	b4WantField(t, e.req(&e.bob, "POST", path+"/remove", `{}`), 400, "password")
	if list := e.passkeys(t, e.bob); len(list) != 1 || list[0].Name != "Work laptop" {
		t.Fatalf("list %+v", list)
	}
	if rec := e.req(&e.bob, "POST", path+"/remove", pkCreds("")); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if list := e.passkeys(t, e.bob); len(list) != 0 {
		t.Fatalf("list after removal %+v", list)
	}
	if !e.logged(`msg="passkey removed"`) {
		t.Error("removal was not logged")
	}
	// The session that removed it is still signed in, and the password still works.
	if code, _ := b4Me(t, e.b4Env, e.bob); code != 200 {
		t.Fatalf("me: %d", code)
	}
	if rec := login(e.h, "bob", testPassword, nil); rec.Code != 200 {
		t.Fatalf("password sign-in: %d", rec.Code)
	}
}

func TestPasswordChangeKeepsPasskeys(t *testing.T) {
	e := newPkEnv(t, nil)
	key := newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	rec := e.req(&e.bob, "POST", "/api/account/password", `{"current":"`+testPassword+`","new":"another long password"}`)
	if rec.Code != 200 {
		t.Fatalf("change password: %d %s", rec.Code, rec.Body)
	}
	if rec := e.signIn(t, key); rec.Code != 200 {
		t.Fatalf("passkey after a password change: %d %s", rec.Code, rec.Body)
	}
}

func TestAdminRemovesPasskeys(t *testing.T) {
	e := newPkEnv(t, nil)
	key, key2 := newSoftAuth(t, e.origin), newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	e.register(t, e.bob, key2, "Second")
	admKey := newSoftAuth(t, e.origin)
	e.register(t, e.admin, admKey, "Admin key")
	path := "/api/users/" + b4Itoa(e.bobID)

	// The admin's view of the user carries the count.
	if u := pkDecode[adminUserJSON](t, e.req(&e.admin, "GET", path, ""), 200); u.Passkeys != 2 {
		t.Fatalf("passkeys %d", u.Passkeys)
	}
	for _, u := range pkDecode[[]adminUserJSON](t, e.req(&e.admin, "GET", "/api/users", ""), 200) {
		if want := map[string]int{"admin": 1, "bob": 2}[u.Username]; u.Passkeys != want {
			t.Fatalf("%s: passkeys %d, want %d", u.Username, u.Passkeys, want)
		}
	}

	// Not for other users, not for one's own account, not for a stale view.
	if rec := e.req(&e.bob, "DELETE", "/api/users/"+b4Itoa(e.admID)+"/passkeys", ""); rec.Code != 403 {
		t.Fatalf("non-admin: %d", rec.Code)
	}
	pkWantError(t, e.req(&e.admin, "DELETE", "/api/users/"+b4Itoa(e.admID)+"/passkeys", ""), 409,
		"use Account → Passkeys to remove your own passkeys")
	if rec := e.req(&e.admin, "DELETE", path+"/passkeys?expectUsername=carol", ""); rec.Code != 409 {
		t.Fatalf("stale name: %d %s", rec.Code, rec.Body)
	}
	pkWantError(t, e.req(&e.admin, "DELETE", "/api/users/999/passkeys", ""), 404, "unknown user")
	if n := passkeyCount(t, e.st, e.bobID); n != 2 {
		t.Fatalf("%d passkeys after the refusals", n)
	}

	if rec := e.req(&e.admin, "DELETE", path+"/passkeys?expectUsername=bob", ""); rec.Code != 204 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if !e.logged(`msg="passkeys removed by an administrator"`) || !e.logged("passkeys=2") {
		t.Error("removal was not logged")
	}
	// Bob is signed out everywhere and his passkeys no longer work …
	if code, _ := b4Me(t, e.b4Env, e.bob); code != 401 {
		t.Fatalf("bob's session after the removal: %d", code)
	}
	pkWantError(t, e.signIn(t, key), 401, "this passkey was not accepted")
	pkWantError(t, e.signIn(t, key2), 401, "this passkey was not accepted")
	if u := pkDecode[adminUserJSON](t, e.req(&e.admin, "GET", path, ""), 200); u.Passkeys != 0 {
		t.Fatalf("passkeys %d", u.Passkeys)
	}
	// … his password does, and he can add a passkey again; the admin's own are untouched.
	bob, _ := b4Login(t, e.b4Env, "bob")
	e.register(t, bob, newSoftAuth(t, e.origin), "New")
	if rec := e.signIn(t, admKey); rec.Code != 200 {
		t.Fatalf("admin's passkey: %d %s", rec.Code, rec.Body)
	}
	// Removing none is fine too.
	if rec := e.req(&e.admin, "DELETE", path+"/passkeys", ""); rec.Code != 204 {
		t.Fatalf("second removal: %d", rec.Code)
	}
}

func TestPasskeyAvailability(t *testing.T) {
	e := newEmailEnv(t, nil)
	options := func(host string, hdr map[string]string) bool {
		t.Helper()
		rec := pkRequest(e.h, host, nil, "GET", "/api/auth/options", "", hdr)
		out := pkDecode[map[string]bool](t, rec, 200)
		if _, ok := out["forgotPassword"]; !ok || len(out) != 2 {
			t.Fatalf("options: %s", rec.Body)
		}
		// The routes agree with the flag.
		begin := pkRequest(e.h, host, nil, "POST", "/api/auth/passkey/begin", "", hdr)
		reg := pkRequest(e.h, host, &e.admin, "POST", "/api/account/passkeys/begin", pkCreds(""), hdr)
		want := 200
		if !out["passkeys"] {
			want = 409
			pkWantError(t, begin, 409, msgPasskeysUnavailable)
		}
		if begin.Code != want || reg.Code != want {
			t.Fatalf("%s %v: flag %v, sign-in begin %d, registration begin %d", host, hdr, out["passkeys"], begin.Code, reg.Code)
		}
		return out["passkeys"]
	}
	https := map[string]string{"X-Forwarded-Proto": "https"}
	for _, c := range []struct {
		host string
		hdr  map[string]string
		want bool
	}{
		{"boxship.example.com", nil, false}, // plain HTTP
		{"boxship.example.com:8080", nil, false},
		{"boxship.example.com", https, true}, // behind a TLS-terminating proxy
		{"boxship.example.com:8443", https, true},
		{"localhost", nil, true}, // localhost needs no HTTPS
		{"localhost:8080", nil, true},
		{"app.localhost:8080", nil, true},
		{"nas", https, false},                 // a bare name is not a domain
		{"192.168.1.20:8080", nil, false},     // an IP address is never a relying party …
		{"192.168.1.20", https, false},        // … not even over HTTPS
		{"127.0.0.1:8080", nil, false},        // nor the loopback address
		{"[::1]:8080", https, false},          // nor IPv6
		{"[2001:db8::1]", https, false},       //
		{"notlocalhost:8080", nil, false},     //
		{"localhost.example.com", nil, false}, //
	} {
		if got := options(c.host, c.hdr); got != c.want {
			t.Errorf("passkeys at %s %v = %v, want %v", c.host, c.hdr, got, c.want)
		}
	}

	// The public address in Settings → Email decides once it is set,
	// whatever address the request came to.
	e.enable(t, "") // publicUrl https://boxship.example.com
	if !options("192.168.1.20:8080", nil) || !options("boxship.example.com", https) {
		t.Error("public address set to an https:// name, but passkeys are off")
	}
	b := pkDecode[pkBegin](t, pkRequest(e.h, "192.168.1.20:8080", nil, "POST", "/api/auth/passkey/begin", "", nil), 200)
	if !strings.Contains(string(b.PublicKey), `"rpId":"boxship.example.com"`) {
		t.Fatalf("relying party: %s", b.PublicKey)
	}
	for url, want := range map[string]bool{
		"http://boxship.example.com":   false,
		"https://192.168.1.20":         false,
		"http://localhost:8080":        true,
		"https://BoxShip.Example.com/": true,
	} {
		e.enable(t, `{"publicUrl":"`+url+`"}`)
		if got := options("boxship.example.com", https); got != want {
			t.Errorf("public address %s: passkeys = %v, want %v", url, got, want)
		}
	}
}

func TestRelyingParty(t *testing.T) {
	for _, c := range []struct{ scheme, host, id, origin string }{
		{"https", "boxship.example.com", "boxship.example.com", "https://boxship.example.com"},
		{"https", "BoxShip.Example.com:443", "boxship.example.com", "https://boxship.example.com"},
		{"https", "boxship.example.com:8443", "boxship.example.com", "https://boxship.example.com:8443"},
		{"http", "localhost:80", "localhost", "http://localhost"},
		{"http", "localhost:443", "localhost", "http://localhost:443"},
		{"https", "localhost:8443", "localhost", "https://localhost:8443"},
	} {
		rp, ok := newRelyingParty(c.scheme, c.host)
		if !ok || rp.ID != c.id || rp.Origin != c.origin {
			t.Errorf("newRelyingParty(%s, %s) = %+v, %v", c.scheme, c.host, rp, ok)
		}
	}
	for _, bad := range [][2]string{{"http", "example.com"}, {"https", ""}, {"https", "10.0.0.1"}, {"https", "[::1]"},
		{"https", "exa mple.com"}, {"https", "example.com/x"}, {"ftp", "example.com"}} {
		if rp, ok := newRelyingParty(bad[0], bad[1]); ok {
			t.Errorf("newRelyingParty(%s, %s) = %+v", bad[0], bad[1], rp)
		}
	}
}

// With BOXSHIP_SECURE_COOKIES=always the operator says every request is
// HTTPS; BoxShip's own TLS is HTTPS too.
func TestPasskeysOverOwnHTTPS(t *testing.T) {
	e := newPkEnv(t, func(d *Deps) { d.Cfg.SecureCookies = config.SecureAlways })
	e.host, e.origin = "boxship.example.com", "https://boxship.example.com"
	key := newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	rec := e.signIn(t, key)
	if rec.Code != 200 || !sessionCookie(t, rec).Secure {
		t.Fatalf("sign-in: %d %s", rec.Code, rec.Body)
	}
	// A passkey is bound to the host name: the same server under another name refuses it.
	e.host = "other.example.com"
	b := e.beginLogin(t)
	pkWantError(t, e.req(nil, "POST", "/api/auth/passkey/finish", pkFinishBody(b.ChallengeID, "", key.get(b.PublicKey))), 401, msgPasskeyRefused)
}

func TestPasskeySignInLimited(t *testing.T) {
	e := newPkEnv(t, func(d *Deps) { d.Limiter = &auth.LoginLimiter{Max: 3, Window: time.Hour} })
	key := newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	stranger := newSoftAuth(t, e.origin)
	stranger.userHandle = key.userHandle
	for range 3 {
		pkWantError(t, e.signIn(t, stranger), 401, msgPasskeyRefused)
	}
	// Limited: even the real passkey waits, from this address …
	if rec := e.signIn(t, key); rec.Code != 429 {
		t.Fatalf("after 3 failures: %d %s", rec.Code, rec.Body)
	}
	// … while another address signs in, and the password of the same user is not locked.
	b := pkDecode[pkBegin](t, e.req(nil, "POST", "/api/auth/passkey/begin", ""), 200)
	req := httptest.NewRequest("POST", "http://"+e.host+"/api/auth/passkey/finish",
		strings.NewReader(pkFinishBody(b.ChallengeID, "", key.get(b.PublicKey))))
	req.RemoteAddr = "198.51.100.9:4000"
	req.Header.Set("X-Requested-With", "boxship")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("other address: %d %s", rec.Code, rec.Body)
	}
	if rec := login(e.h, "bob", testPassword, nil); rec.Code != 200 {
		t.Fatalf("password sign-in: %d %s", rec.Code, rec.Body)
	}
}

func TestPasskeyCounterMustMoveForward(t *testing.T) {
	e := newPkEnv(t, nil)
	key := newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	key.counter = 5
	if rec := e.signIn(t, key); rec.Code != 200 {
		t.Fatalf("counter 5: %d %s", rec.Code, rec.Body)
	}
	for _, c := range []uint32{5, 3, 0} {
		key.counter = c
		pkWantError(t, e.signIn(t, key), 401, msgPasskeyRefused)
	}
	if !e.logged("signature counter went backwards") {
		t.Error("the regressing counter was not logged")
	}
	key.counter = 6
	if rec := e.signIn(t, key); rec.Code != 200 {
		t.Fatalf("counter 6: %d %s", rec.Code, rec.Body)
	}
	list, _ := e.st.ListPasskeys(context.Background(), e.bobID)
	if list[0].SignCount != 6 {
		t.Fatalf("stored counter %d", list[0].SignCount)
	}
	// A synced passkey never counts (always 0) and keeps working.
	synced := newSoftAuth(t, e.origin)
	synced.flags |= pkFlagBE
	e.register(t, e.bob, synced, "Synced")
	for range 2 {
		if rec := e.signIn(t, synced); rec.Code != 200 {
			t.Fatalf("synced passkey: %d %s", rec.Code, rec.Body)
		}
	}
}

// A user whose password an administrator set signs in with a passkey into
// the same restricted session as with the password.
func TestPasskeySignInKeepsMustChangePassword(t *testing.T) {
	e := newPkEnv(t, nil)
	key := newSoftAuth(t, e.origin)
	e.register(t, e.bob, key, "Key")
	hash, _ := auth.HashPassword(testPassword)
	if err := e.st.SetPassword(context.Background(), e.bobID, hash, true); err != nil {
		t.Fatal(err)
	}
	rec := e.signIn(t, key)
	out := pkDecode[sessionJSON](t, rec, 200)
	if !out.User.MustChangePassword {
		t.Fatalf("session %s", rec.Body)
	}
	s := session{cookie: sessionCookie(t, rec), csrf: out.CSRFToken}
	rec = e.req(&s, "GET", "/api/account/passkeys", "")
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "password_change_required") {
		t.Fatalf("restricted session reads passkeys: %d %s", rec.Code, rec.Body)
	}
	if rec := e.req(&s, "POST", "/api/account/passkeys/begin", pkCreds("")); rec.Code != 403 {
		t.Fatalf("restricted session adds a passkey: %d", rec.Code)
	}
}

func TestPasskeyCeremonyTable(t *testing.T) {
	var p passkeyState
	now := time.Unix(1_800_000_000, 0)
	add := func(owner string, perOwner int) string {
		t.Helper()
		id, err := p.add(now, &passkeyCeremony{owner: owner}, perOwner)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	// One owner keeps only their newest few.
	ids := []string{add("a", 3), add("a", 3), add("a", 3), add("a", 3)}
	if _, ok := p.take(now, ids[0]); ok {
		t.Fatal("the oldest ceremony survived a fourth")
	}
	other := add("b", 3)
	for _, id := range ids[1:] {
		if _, ok := p.take(now, id); !ok {
			t.Fatal("a newer ceremony was dropped")
		}
		if _, ok := p.take(now, id); ok {
			t.Fatal("a ceremony was taken twice")
		}
	}
	for _, bad := range []string{"", "nope", strings.Repeat("x", 129)} {
		if _, ok := p.take(now, bad); ok {
			t.Fatalf("took %q", bad)
		}
	}
	// Expired ones are refused, and swept when the next one is added.
	if _, ok := p.take(now.Add(passkeyCeremonyTTL), other); ok {
		t.Fatal("took an expired ceremony")
	}
	for i := range maxPasskeyCeremonies {
		add(fmt.Sprint("owner", i), 3)
	}
	if _, err := p.add(now, &passkeyCeremony{owner: "late"}, 3); err != errPasskeyCeremoniesFull {
		t.Fatalf("beyond the cap: %v", err)
	}
	if p.len() != maxPasskeyCeremonies {
		t.Fatalf("%d entries", p.len())
	}
	now = now.Add(passkeyCeremonyTTL)
	add("late", 3)
	if p.len() != 1 {
		t.Fatalf("%d entries after the sweep, want 1", p.len())
	}
}

func passkeyCount(t *testing.T, st *store.Store, userID int64) int {
	t.Helper()
	keys, err := st.ListPasskeys(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}
