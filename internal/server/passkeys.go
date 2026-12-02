package server

// Passkeys (WebAuthn, 1.5): signing in with a passkey instead of a password,
// and the signed-in user's own passkeys. The ceremonies are verified by
// github.com/go-webauthn/webauthn; this file decides who the relying party
// is, keeps the challenges, and stores what was verified.
//
// A passkey sign-in asks the authenticator to verify the user (PIN,
// fingerprint, face), so it is a complete sign-in: no password and no
// two-factor code follow. Passkeys are discoverable: nobody types a user
// name, the authenticator says which account it holds a key for.

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/fahed-alhammadi/boxship/internal/config"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const (
	// maxPasskeys is the most passkeys one user can hold.
	maxPasskeys = 10
	// passkeyCeremonyTTL is how long a started sign-in or registration
	// waits for the authenticator's answer.
	passkeyCeremonyTTL = 5 * time.Minute
	// maxPasskeyCeremonies bounds the ceremonies waiting for an answer;
	// beyond it new ones are refused until some expire.
	maxPasskeyCeremonies = 1000
	// A user (registration) or client group (sign-in) holds at most this
	// many; a new one replaces their oldest, so nobody fills the table for
	// everyone else.
	maxPasskeyCeremoniesPerUser   = 3
	maxPasskeyCeremoniesPerClient = 10
	// maxPasskeyBody caps the finish requests (an attestation can carry
	// certificates).
	maxPasskeyBody = 64 << 10

	// msgPasskeyRefused answers every failed passkey sign-in: unknown
	// credential, bad signature and expired challenge alike.
	msgPasskeyRefused      = "this passkey was not accepted"
	msgPasskeyNotAdded     = "this passkey could not be added"
	msgPasskeysUnavailable = "passkeys need HTTPS (or localhost) and a host name instead of an IP address; open BoxShip at its https:// address"
	msgPasskeyLimit        = "you already have 10 passkeys; remove one first"
	msgBadPasskeyName      = "enter a name of 1 to 64 characters, without line breaks or other control characters"
	msgSelfPasskeys        = "use Account → Passkeys to remove your own passkeys"
)

// passkeyLimitKey keys failed passkey sign-ins per client group (limitIP)
// in the login limiter. No user name is known before a passkey is
// accepted, so there is nothing else to count against (see loginLimitKey
// for the other key families).
func passkeyLimitKey(clientGroup string) string { return "passkey|" + clientGroup }

// passkeyRoutes adds the public sign-in pair (they need the
// X-Requested-With header, like POST /auth/login) and the signed-in user's
// own passkeys. The admin's removal is in routes_users.go.
func (s *server) passkeyRoutes(r chi.Router) {
	r.Post("/auth/passkey/begin", s.handlePasskeyLoginBegin)              // public: → {challengeId, publicKey}
	r.Post("/auth/passkey/finish", s.handlePasskeyLoginFinish)            // public: {challengeId, credential} → as POST /auth/login
	r.Get("/account/passkeys", s.handleListPasskeys)                      // → [{id, name, createdAt, lastUsedAt}]
	r.Post("/account/passkeys/begin", s.handlePasskeyRegisterBegin)       // {password, code} → {challengeId, publicKey}
	r.Post("/account/passkeys/finish", s.handlePasskeyRegisterFinish)     // {challengeId, name, credential} → 201 passkey
	r.Patch("/account/passkeys/{passkeyID}", s.handleRenamePasskey)       // {name} → passkey
	r.Post("/account/passkeys/{passkeyID}/remove", s.handleRemovePasskey) // {password, code} → 204
}

// relyingParty is who BoxShip is to an authenticator: the host name
// passkeys are bound to and the one origin their ceremonies may come from.
type relyingParty struct {
	ID     string // host name, e.g. "boxship.example.com"
	Origin string // e.g. "https://boxship.example.com:8443"
}

// relyingParty works out the relying party for a request: the public
// address from Settings → Email when one is set, else the address the
// request came to (HTTPS decided as for the session cookie: own TLS, or
// X-Forwarded-Proto from the reverse proxy). ok is false when passkeys
// cannot work there: browsers offer them only over HTTPS or on localhost,
// and never for an IP address.
func (s *server) relyingParty(r *http.Request) (rp relyingParty, ok bool) {
	if v, _ := s.emailSettings(r.Context()); v.PublicURL != "" {
		u, err := url.Parse(v.PublicURL)
		if err != nil {
			return relyingParty{}, false
		}
		return newRelyingParty(u.Scheme, u.Host)
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || s.Cfg.SecureCookies == config.SecureAlways {
		scheme = "https"
	}
	return newRelyingParty(scheme, r.Host)
}

// newRelyingParty builds the relying party of scheme://host, where host
// may carry a port. The origin is spelled as browsers spell it: lower
// case, without the scheme's default port.
func newRelyingParty(scheme, host string) (relyingParty, bool) {
	host = strings.ToLower(host)
	name, port := host, ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		name, port = h, p
	}
	if _, err := netip.ParseAddr(strings.Trim(name, "[]")); err == nil {
		return relyingParty{}, false // an IP address cannot be a relying party
	}
	if protocol.ValidateRPID(name) != nil {
		return relyingParty{}, false
	}
	if scheme != "https" && name != "localhost" && !strings.HasSuffix(name, ".localhost") {
		return relyingParty{}, false
	}
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	origin := scheme + "://" + name
	if port != "" {
		origin += ":" + port
	}
	return relyingParty{ID: name, Origin: origin}, true
}

// webauthn is the verifier for this relying party: discoverable
// credentials, user verification required, no attestation asked for.
func (rp relyingParty) webauthn() (*webauthn.WebAuthn, error) {
	timeout := webauthn.TimeoutConfig{Timeout: passkeyCeremonyTTL, TimeoutUVD: passkeyCeremonyTTL}
	return webauthn.New(&webauthn.Config{
		RPID:                  rp.ID,
		RPDisplayName:         "BoxShip",
		RPOrigins:             []string{rp.Origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		},
		// The browser's own time limit. The server's is the ceremony
		// table below, on the server's clock.
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
}

// passkeyCeremony is a started sign-in or registration: everything the
// finish step checks the authenticator's answer against. None of it comes
// back from the browser; the browser only holds the ceremony's id.
type passkeyCeremony struct {
	register bool
	userID   int64  // registration: whose passkey this becomes
	owner    string // who holds it, for the per-owner cap
	rp       relyingParty
	session  webauthn.SessionData
	created  time.Time
	expires  time.Time
}

// errPasskeyCeremoniesFull: maxPasskeyCeremonies are waiting.
var errPasskeyCeremoniesFull = errors.New("too many passkey ceremonies in progress")

// passkeyState holds the ceremonies waiting for their answer, in memory
// (a restart only means starting again), keyed by the SHA-256 of their
// random id. The zero value is ready to use.
type passkeyState struct {
	mu      sync.Mutex
	entries map[[32]byte]*passkeyCeremony
	seq     int64 // orders entries created at the same instant
}

// add stores c for passkeyCeremonyTTL and returns its id. Expired entries
// are swept first; when c.owner already holds perOwner, their oldest goes.
func (p *passkeyState) add(now time.Time, c *passkeyCeremony, perOwner int) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := base64.RawURLEncoding.EncodeToString(raw[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.entries == nil {
		p.entries = make(map[[32]byte]*passkeyCeremony)
	}
	var mine [][32]byte
	for k, e := range p.entries {
		switch {
		case !now.Before(e.expires):
			delete(p.entries, k)
		case e.owner == c.owner:
			mine = append(mine, k)
		}
	}
	for len(mine) >= perOwner {
		oldest := 0
		for i, k := range mine {
			if p.entries[k].created.Before(p.entries[mine[oldest]].created) {
				oldest = i
			}
		}
		delete(p.entries, mine[oldest])
		mine = append(mine[:oldest], mine[oldest+1:]...)
	}
	if len(p.entries) >= maxPasskeyCeremonies {
		return "", errPasskeyCeremoniesFull
	}
	p.seq++
	c.created, c.expires = now.Add(time.Duration(p.seq)), now.Add(passkeyCeremonyTTL)
	p.entries[sha256.Sum256([]byte(id))] = c
	return id, nil
}

// take returns the ceremony with that id and removes it: an id works once,
// whatever the outcome. ok is false for an unknown, used or expired id.
func (p *passkeyState) take(now time.Time, id string) (*passkeyCeremony, bool) {
	if id == "" || len(id) > 128 {
		return nil, false
	}
	key := sha256.Sum256([]byte(id))
	p.mu.Lock()
	defer p.mu.Unlock()
	c, found := p.entries[key]
	if !found {
		return nil, false
	}
	delete(p.entries, key)
	if !now.Before(c.expires) {
		return nil, false
	}
	return c, true
}

// len is the number of stored ceremonies, expired ones included (tests).
func (p *passkeyState) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

// passkeyUser is a user as the WebAuthn library sees one.
type passkeyUser struct {
	user   store.User
	handle []byte
	keys   []store.Passkey
}

func (u passkeyUser) WebAuthnID() []byte   { return u.handle }
func (u passkeyUser) WebAuthnName() string { return u.user.Username }
func (u passkeyUser) WebAuthnDisplayName() string {
	if name := u.user.FullName(); name != "" {
		return name
	}
	return u.user.Username
}

func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential {
	out := make([]webauthn.Credential, len(u.keys))
	for i, k := range u.keys {
		// Every stored passkey was created with the user present and
		// verified; the backup flags are as last seen.
		flags := protocol.FlagUserPresent | protocol.FlagUserVerified
		if k.BackupEligible {
			flags |= protocol.FlagBackupEligible
		}
		if k.BackupState {
			flags |= protocol.FlagBackupState
		}
		var transports []protocol.AuthenticatorTransport
		for _, t := range strings.Split(k.Transports, ",") {
			if t != "" {
				transports = append(transports, protocol.AuthenticatorTransport(t))
			}
		}
		out[i] = webauthn.Credential{
			ID: k.CredentialID, PublicKey: k.PublicKey, Transport: transports,
			Flags:         webauthn.NewCredentialFlags(flags),
			Authenticator: webauthn.Authenticator{AAGUID: k.AAGUID, SignCount: k.SignCount},
		}
	}
	return out
}

// passkeyTransports keeps what the browser said about how to reach the
// authenticator, as stored text: at most 8 short lower-case tokens (it is
// client input and is only ever echoed back as a hint).
func passkeyTransports(in []protocol.AuthenticatorTransport) string {
	var out []string
	for _, t := range in {
		ok := len(t) > 0 && len(t) <= 32
		for _, c := range []byte(t) {
			ok = ok && (c >= 'a' && c <= 'z' || c == '-')
		}
		if ok && len(out) < 8 {
			out = append(out, string(t))
		}
	}
	return strings.Join(out, ",")
}

// passkeyReason is why the library refused a ceremony, for the log (never
// for the client).
func passkeyReason(err error) string {
	var pe *protocol.Error
	if errors.As(err, &pe) {
		return strings.TrimSpace(pe.Type + ": " + pe.Details + " " + pe.DevInfo)
	}
	return err.Error()
}

// passkeyJSON is a passkey as its owner sees it.
type passkeyJSON struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"` // null = never used
}

func newPasskeyJSON(p store.Passkey) passkeyJSON {
	out := passkeyJSON{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt}
	if !p.LastUsedAt.IsZero() {
		out.LastUsedAt = &p.LastUsedAt
	}
	return out
}

// passkeysAvailable answers 409 and returns false when passkeys cannot
// work at the address of this request.
func (s *server) passkeysAvailable(w http.ResponseWriter, r *http.Request) (relyingParty, *webauthn.WebAuthn, bool) {
	rp, ok := s.relyingParty(r)
	if !ok {
		writeError(w, http.StatusConflict, msgPasskeysUnavailable)
		return relyingParty{}, nil, false
	}
	wa, err := rp.webauthn()
	if err != nil {
		s.Logger.Error("passkeys: relying party", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return relyingParty{}, nil, false
	}
	return rp, wa, true
}

// startPasskeyCeremony stores c and answers {challengeId, publicKey}.
func (s *server) startPasskeyCeremony(w http.ResponseWriter, c *passkeyCeremony, perOwner int, publicKey any) {
	id, err := s.passkeyState.add(s.now(), c, perOwner)
	if errors.Is(err, errPasskeyCeremoniesFull) {
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "server busy, try again shortly")
		return
	}
	if err != nil {
		s.Logger.Error("passkeys: start ceremony", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	noStore(w)
	writeJSON(w, http.StatusOK, map[string]any{"challengeId": id, "publicKey": publicKey})
}

// handlePasskeyLoginBegin: no body → {challengeId, publicKey}, the options
// for navigator.credentials.get. No user is named: any passkey of this
// BoxShip may answer.
func (s *server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	if !requestedWith(w, r) {
		return
	}
	rp, wa, ok := s.passkeysAvailable(w, r)
	if !ok {
		return
	}
	assertion, session, err := wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		s.Logger.Error("passkey sign-in: begin", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.startPasskeyCeremony(w, &passkeyCeremony{
		owner: "client|" + limitIP(r, s.Cfg.TrustedProxies), rp: rp, session: *session,
	}, maxPasskeyCeremoniesPerClient, assertion.Response)
}

// handlePasskeyLoginFinish: {challengeId, credential} → a session, exactly
// as a password sign-in answers. Every refusal is the same 401 and counts
// against the client's address.
func (s *server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !requestedWith(w, r) {
		return
	}
	var body struct {
		ChallengeID string          `json:"challengeId"`
		Credential  json.RawMessage `json:"credential"`
	}
	if !decodeJSON(w, r, maxPasskeyBody, &body) {
		return
	}
	client := limitIP(r, s.Cfg.TrustedProxies)
	key := passkeyLimitKey(client)
	if !s.Limiter.Acquire(key) {
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	defer s.Limiter.Release(key)
	if ok, after := s.loginAttempts.Allow(client); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(int(after/time.Second)+1))
		writeError(w, http.StatusTooManyRequests, "too many sign-in attempts from your address, try again shortly")
		return
	}
	refuse := func(reason string) {
		s.Limiter.Fail(key)
		s.Logger.Debug("passkey sign-in refused", "reason", reason, "client", clientIP(r, s.Cfg.TrustedProxies))
		writeError(w, http.StatusUnauthorized, msgPasskeyRefused)
	}

	c, ok := s.passkeyState.take(s.now(), body.ChallengeID)
	if !ok || c.register {
		refuse("unknown, used or expired challenge")
		return
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body.Credential)
	if err != nil {
		refuse(passkeyReason(err))
		return
	}
	wa, err := c.rp.webauthn()
	if err != nil {
		s.Logger.Error("passkey sign-in: relying party", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	// The library hands us the user handle the authenticator returned; the
	// account and its passkeys come from the database.
	var found passkeyUser
	var dbErr error
	_, credential, err := wa.ValidatePasskeyLogin(func(_, userHandle []byte) (webauthn.User, error) {
		u, err := s.Store.UserByPasskeyHandle(r.Context(), userHandle)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				dbErr = err
			}
			return nil, err
		}
		keys, err := s.Store.ListPasskeys(r.Context(), u.ID)
		if err != nil {
			dbErr = err
			return nil, err
		}
		found = passkeyUser{user: u, handle: userHandle, keys: keys}
		return found, nil
	}, c.session, parsed)
	if dbErr != nil {
		s.Logger.Error("passkey sign-in: look up", "err", dbErr)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err != nil {
		refuse(passkeyReason(err))
		return
	}
	// Belt and braces: the library checked this because the ceremony
	// required it, and a passkey sign-in replaces password and code only
	// because the authenticator verified the user.
	if !parsed.Response.AuthenticatorData.Flags.HasUserVerified() {
		refuse("user not verified")
		return
	}
	var used store.Passkey
	for _, k := range found.keys {
		if string(k.CredentialID) == string(credential.ID) {
			used = k
		}
	}
	user := found.user
	// A counter that does not move forward means two authenticators hold
	// this key (a copy): refuse, as the library recommends.
	if credential.Authenticator.CloneWarning {
		s.Logger.Warn("passkey refused: its signature counter went backwards, the passkey may have been copied",
			"userId", user.ID, "user", user.Username, "passkey", used.Name, "stored", used.SignCount,
			"got", parsed.Response.AuthenticatorData.Counter)
		refuse("signature counter did not move forward")
		return
	}
	moved, err := s.Store.UsePasskey(r.Context(), used.ID, credential.Authenticator.SignCount, credential.Flags.BackupState, s.now())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Error("passkey sign-in: record use", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if err != nil || !moved {
		refuse("passkey removed or used at the same moment")
		return
	}
	s.Limiter.Reset(key)

	token, csrf, err := s.Sessions.Create(r.Context(), user.ID)
	if err != nil {
		s.Logger.Error("passkey sign-in: create session", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("signed in with a passkey", "userId", user.ID, "user", user.Username, "passkey", used.Name,
		"client", clientIP(r, s.Cfg.TrustedProxies))
	s.setSessionCookie(w, r, token, s.sessionMaxAge())
	writeJSON(w, http.StatusOK, newSessionJSON(user, csrf))
}

func (s *server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	keys, err := s.Store.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		s.Logger.Error("passkeys: list", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]passkeyJSON, len(keys))
	for i, k := range keys {
		out[i] = newPasskeyJSON(k)
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePasskeyRegisterBegin: {password, code} (code when two-factor
// sign-in is on) → {challengeId, publicKey}, the options for
// navigator.credentials.create. The password stops a borrowed session from
// planting its own way in.
func (s *server) handlePasskeyRegisterBegin(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body passwordAndCode
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	rp, wa, ok := s.passkeysAvailable(w, r)
	if !ok {
		return
	}
	// Before the password and code, so a recovery code is not spent on a
	// refused request; AddPasskey's count is the authoritative one.
	keys, err := s.Store.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		s.Logger.Error("passkeys: list", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if len(keys) >= maxPasskeys {
		writeError(w, http.StatusConflict, msgPasskeyLimit)
		return
	}
	if !s.verifyAccount(w, r, u, "password", body.Password, u.TwoFactorEnabled, body.Code) {
		return
	}
	var candidate [32]byte
	if _, err := rand.Read(candidate[:]); err != nil {
		s.Logger.Error("passkeys: random user handle", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	handle, err := s.Store.PasskeyHandle(r.Context(), u.ID, candidate[:])
	if err != nil {
		s.Logger.Error("passkeys: user handle", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	pu := passkeyUser{user: u, handle: handle, keys: keys}
	// The exclusion list keeps one authenticator from holding two passkeys
	// of the same account.
	creation, session, err := wa.BeginRegistration(pu,
		webauthn.WithExclusions(webauthn.Credentials(pu.WebAuthnCredentials()).CredentialDescriptors()))
	if err != nil {
		s.Logger.Error("passkeys: begin registration", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.startPasskeyCeremony(w, &passkeyCeremony{
		register: true, userID: u.ID, owner: "user|" + strconv.FormatInt(u.ID, 10), rp: rp, session: *session,
	}, maxPasskeyCeremoniesPerUser, creation.Response)
}

// passkeyName trims and checks a passkey's name; on failure it writes the
// field error and returns false.
func passkeyName(w http.ResponseWriter, name *string) bool {
	*name = strings.TrimSpace(*name)
	if !validate.PasskeyName(*name) {
		writeFieldError(w, "name", msgBadPasskeyName)
		return false
	}
	return true
}

// handlePasskeyRegisterFinish: {challengeId, name, credential} → 201 with
// the new passkey.
func (s *server) handlePasskeyRegisterFinish(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	var body struct {
		ChallengeID string          `json:"challengeId"`
		Name        string          `json:"name"`
		Credential  json.RawMessage `json:"credential"`
	}
	// The name is checked before the challenge is used up, so a refused
	// name can be corrected without touching the authenticator again.
	if !decodeJSON(w, r, maxPasskeyBody, &body) || !passkeyName(w, &body.Name) {
		return
	}
	refuse := func(reason string) {
		s.Logger.Debug("passkey not added", "reason", reason, "userId", u.ID, "user", u.Username)
		writeError(w, http.StatusBadRequest, msgPasskeyNotAdded)
	}
	c, ok := s.passkeyState.take(s.now(), body.ChallengeID)
	if !ok || !c.register || c.userID != u.ID {
		refuse("unknown, used or expired challenge")
		return
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(body.Credential)
	if err != nil {
		refuse(passkeyReason(err))
		return
	}
	wa, err := c.rp.webauthn()
	if err != nil {
		s.Logger.Error("passkeys: relying party", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	pu := passkeyUser{user: u, handle: c.session.UserID}
	credential, err := wa.CreateCredential(pu, c.session, parsed)
	if err != nil {
		refuse(passkeyReason(err))
		return
	}
	if !credential.Flags.UserVerified {
		refuse("user not verified")
		return
	}
	p, err := s.Store.AddPasskey(r.Context(), store.Passkey{
		UserID: u.ID, CredentialID: credential.ID, PublicKey: credential.PublicKey,
		SignCount: credential.Authenticator.SignCount, AAGUID: credential.Authenticator.AAGUID,
		Transports:     passkeyTransports(credential.Transport),
		BackupEligible: credential.Flags.BackupEligible, BackupState: credential.Flags.BackupState,
		Name: body.Name, CreatedAt: s.now(),
	}, maxPasskeys)
	switch {
	case errors.Is(err, store.ErrTooManyPasskeys):
		writeError(w, http.StatusConflict, msgPasskeyLimit)
		return
	case errors.Is(err, store.ErrConflict):
		refuse("the credential is already registered")
		return
	case err != nil:
		s.Logger.Error("passkeys: store", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	s.Logger.Info("passkey added", "userId", u.ID, "user", u.Username, "passkey", p.Name)
	writeJSON(w, http.StatusCreated, newPasskeyJSON(p))
}

// handleRenamePasskey: {name} → the passkey.
func (s *server) handleRenamePasskey(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	id, ok := numericIDParam(w, r, "passkeyID", "passkey")
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, maxAccountBody, &body) || !passkeyName(w, &body.Name) {
		return
	}
	err := s.Store.RenamePasskey(r.Context(), u.ID, id, body.Name)
	if err == nil {
		var p store.Passkey
		if p, err = s.Store.PasskeyByID(r.Context(), u.ID, id); err == nil {
			writeJSON(w, http.StatusOK, newPasskeyJSON(p))
			return
		}
	}
	s.writePasskeyStoreError(w, err)
}

// handleRemovePasskey: {password, code} (code when two-factor sign-in is
// on) → 204. The password stops a borrowed session from locking the owner
// out of a passkey-only habit, and matches how two-factor is turned off.
func (s *server) handleRemovePasskey(w http.ResponseWriter, r *http.Request) {
	u, _ := currentUser(r.Context())
	id, ok := numericIDParam(w, r, "passkeyID", "passkey")
	if !ok {
		return
	}
	var body passwordAndCode
	if !decodeJSON(w, r, maxAccountBody, &body) {
		return
	}
	// Look first, so a recovery code is not spent on an unknown passkey.
	p, err := s.Store.PasskeyByID(r.Context(), u.ID, id)
	if err != nil {
		s.writePasskeyStoreError(w, err)
		return
	}
	if !s.verifyAccount(w, r, u, "password", body.Password, u.TwoFactorEnabled, body.Code) {
		return
	}
	if err := s.Store.DeletePasskey(r.Context(), u.ID, id); err != nil {
		s.writePasskeyStoreError(w, err)
		return
	}
	s.Logger.Info("passkey removed", "userId", u.ID, "user", u.Username, "passkey", p.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) writePasskeyStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown passkey")
		return
	}
	s.Logger.Error("passkeys", "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// handleRemoveUserPasskeys (admin): every passkey of another user goes and
// their sessions end, as the two-factor reset does after a lost device.
func (s *server) handleRemoveUserPasskeys(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	if isCurrentUser(r, id) {
		writeError(w, http.StatusConflict, msgSelfPasskeys)
		return
	}
	target, ok := s.targetUser(w, r, id)
	if !ok {
		return
	}
	n, err := s.Store.DeleteUserPasskeys(r.Context(), id, true)
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	s.Logger.Info("passkeys removed by an administrator", "userId", id, "user", target.Username, "passkeys", n, "by", adminName(r))
	w.WriteHeader(http.StatusNoContent)
}
