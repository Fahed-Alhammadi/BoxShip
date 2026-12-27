package server

// Users API (admin). Lock-out rules: the store never lets the last admin
// go (store.ErrLastAdmin → 409), and an admin cannot demote, delete or
// reset the password, two-factor sign-in or passkeys of their own account
// here; the Account page does that with the current password.
//
// Stale clients: whole-list replacements carry the version of the list
// they replace (409 when it changed), and user-scoped changes may carry
// ?expectUsername= so an id reused after a deletion, or a renamed user, is
// never changed by mistake (409).

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/fahed-alhammadi/boxship/internal/auth"
	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// maxUsersBody caps users and teams request bodies.
const maxUsersBody = 64 << 10

// Messages of the guards (the UI shows them as they are).
const (
	msgLastAdmin       = "BoxShip needs at least one administrator"
	msgSelfRole        = "ask another administrator to change your role"
	msgSelfDelete      = "delete your own account from Account settings"
	msgSelfPassword    = "use Account → Change password to change your own password"
	msgSelfTwoFactor   = "use Account → Two-factor authentication to change your own sign-in"
	msgBadUsername     = "username must be 1–64 letters, digits, _ . @ or -, starting with a letter or digit"
	msgStale           = "changed by someone else; reload"
	msgUserChanged     = "this user was renamed or replaced by someone else; reload"
	msgVersionRequired = "version is required: send the version of the list you changed"
	msgBadPersonName   = "at most 64 characters, without line breaks or other control characters"
	msgBadEmail        = "enter an email address like name@example.com"
)

// profileInput is the optional first name, last name and email of a
// request; nil means the field was not sent.
type profileInput struct {
	FirstName *string `json:"firstName"`
	LastName  *string `json:"lastName"`
	Email     *string `json:"email"`
}

// check trims the fields and validates them; on failure it writes a 400
// field error and returns false.
func (p *profileInput) check(w http.ResponseWriter) bool {
	for _, f := range []struct {
		field string
		v     *string
		ok    func(string) bool
		msg   string
	}{
		{"firstName", p.FirstName, validate.PersonName, msgBadPersonName},
		{"lastName", p.LastName, validate.PersonName, msgBadPersonName},
		{"email", p.Email, validate.Email, msgBadEmail},
	} {
		if f.v == nil {
			continue
		}
		*f.v = strings.TrimSpace(*f.v)
		if !f.ok(*f.v) {
			writeFieldError(w, f.field, f.msg)
			return false
		}
	}
	return true
}

// any reports whether the request carried one of the fields.
func (p profileInput) any() bool { return p.FirstName != nil || p.LastName != nil || p.Email != nil }

// userForm is what the forms about a user change, for form_base.go.
type userForm struct {
	Username  string `json:"username"`
	IsAdmin   bool   `json:"isAdmin"`
	FirstName string `json:"firstName"`
	LastName  string `json:"lastName"`
	Email     string `json:"email"`
}

// with is f after a request that sent these fields (nil = not sent).
func (f userForm) with(username *string, isAdmin *bool, p profileInput) userForm {
	if isAdmin != nil {
		f.IsAdmin = *isAdmin
	}
	for _, c := range []struct{ to, from *string }{
		{&f.Username, username}, {&f.FirstName, p.FirstName}, {&f.LastName, p.LastName}, {&f.Email, p.Email},
	} {
		if c.from != nil {
			*c.to = *c.from
		}
	}
	return f
}

func (p profileInput) store() store.Profile {
	return store.Profile{FirstName: p.FirstName, LastName: p.LastName, Email: p.Email}
}

// value is *v, or "" for a field that was not sent.
func value(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// adminUserJSON is a user as admins see it (never the password hash).
type adminUserJSON struct {
	ID                 int64     `json:"id"`
	Username           string    `json:"username"`
	IsAdmin            bool      `json:"isAdmin"`
	MustChangePassword bool      `json:"mustChangePassword"`
	TwoFactorEnabled   bool      `json:"twoFactorEnabled"`
	Passkeys           int       `json:"passkeys"`  // how many passkeys the user can sign in with
	FirstName          string    `json:"firstName"` // "" when not set, as lastName and email
	LastName           string    `json:"lastName"`
	Email              string    `json:"email"`
	CreatedAt          time.Time `json:"createdAt"`
	TeamIDs            []int64   `json:"teamIds"`
	HostIDs            []string  `json:"hostIds"` // direct grants
	// HostsVersion is the version of HostIDs, sent back with PUT …/hosts.
	HostsVersion string `json:"hostsVersion"`
}

func newAdminUserJSON(u store.UserListing) adminUserJSON {
	return adminUserJSON{
		ID: u.ID, Username: u.Username, IsAdmin: u.IsAdmin, MustChangePassword: u.MustChangePassword,
		TwoFactorEnabled: u.TwoFactorEnabled, CreatedAt: u.CreatedAt, TeamIDs: u.TeamIDs, HostIDs: u.HostIDs,
		FirstName: u.FirstName, LastName: u.LastName, Email: u.Email, Passkeys: u.Passkeys,
		HostsVersion: store.ListVersion(u.HostIDs),
	}
}

// numericIDParam reads a positive int64 path parameter; anything else answers
// 404 "unknown <what>".
func numericIDParam(w http.ResponseWriter, r *http.Request, name, what string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "unknown "+what)
		return 0, false
	}
	return id, true
}

// writeUserStoreError maps store errors of the users and teams API.
func (s *server) writeUserStoreError(w http.ResponseWriter, err error, what string) {
	var unknown *store.UnknownIDError
	switch {
	case errors.Is(err, store.ErrLastAdmin):
		writeError(w, http.StatusConflict, msgLastAdmin)
	case errors.Is(err, store.ErrStale):
		writeError(w, http.StatusConflict, msgStale)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "unknown "+what)
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "a "+what+" with that name already exists")
	case errors.As(err, &unknown):
		writeError(w, http.StatusBadRequest, unknown.Error())
	default:
		s.Logger.Error("users and teams", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

// writeListError answers an *store.UnknownIDError from replacing a list
// as a field error on the first unknown entry; other errors as
// writeUserStoreError.
func (s *server) writeListError(w http.ResponseWriter, err error, what, field string, ids []string) {
	var unknown *store.UnknownIDError
	if errors.As(err, &unknown) {
		for i, id := range ids {
			if id == unknown.ID {
				writeFieldError(w, field+"["+strconv.Itoa(i)+"]", unknown.Error())
				return
			}
		}
	}
	s.writeUserStoreError(w, err, what)
}

// checkGrantHostIDs validates a hostIds list; on failure it writes a 400 field
// error and returns false.
func checkGrantHostIDs(w http.ResponseWriter, ids *[]string) bool {
	if ids == nil {
		writeFieldError(w, "hostIds", "hostIds is required")
		return false
	}
	if len(*ids) > validate.MaxIDList {
		writeFieldError(w, "hostIds", "at most "+strconv.Itoa(validate.MaxIDList)+" hosts")
		return false
	}
	for i, id := range *ids {
		if !validate.HostID(id) {
			writeFieldError(w, "hostIds["+strconv.Itoa(i)+"]", "unknown host")
			return false
		}
	}
	return true
}

// checkListVersion requires the version of a whole-list replacement.
func checkListVersion(w http.ResponseWriter, version string) bool {
	if version == "" || len(version) > 64 {
		writeFieldError(w, "version", msgVersionRequired)
		return false
	}
	return true
}

// adminName is the signed-in admin's name for the audit log.
func adminName(r *http.Request) string {
	u, _ := currentUser(r.Context())
	return u.Username
}

// isCurrentUser reports whether id is the signed-in user.
func isCurrentUser(r *http.Request, id int64) bool {
	u, ok := currentUser(r.Context())
	return ok && u.ID == id
}

// targetUser loads user id for a change and, when the request carries
// ?expectUsername=, refuses with 409 unless it is that user's name: the
// client's view is stale (renamed, or deleted and the id reused). On
// failure the response is written and ok is false.
func (s *server) targetUser(w http.ResponseWriter, r *http.Request, id int64) (store.User, bool) {
	u, err := s.Store.UserByID(r.Context(), id)
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return store.User{}, false
	}
	if want := r.URL.Query().Get("expectUsername"); want != "" && want != u.Username {
		writeError(w, http.StatusConflict, msgUserChanged)
		return store.User{}, false
	}
	return u, true
}

// writeUser answers 200 (or status) with the current state of user id.
func (s *server) writeUser(w http.ResponseWriter, r *http.Request, status int, id int64) {
	u, err := s.Store.UserListingByID(r.Context(), id)
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	writeJSON(w, status, newAdminUserJSON(u))
}

func (s *server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListUsers(r.Context())
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	out := make([]adminUserJSON, len(list))
	for i, u := range list {
		out[i] = newAdminUserJSON(u)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	s.writeUser(w, r, http.StatusOK, id)
}

func (s *server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"isAdmin"`
		profileInput
	}
	if !decodeJSON(w, r, maxUsersBody, &req) {
		return
	}
	if !validate.Username(req.Username) {
		writeFieldError(w, "username", msgBadUsername)
		return
	}
	if err := validate.Password(req.Password); err != nil {
		writeFieldError(w, "password", err.Error())
		return
	}
	if !req.profileInput.check(w) {
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	u, err := s.Store.CreateUserWithProfile(r.Context(), req.Username, hash, req.IsAdmin,
		value(req.FirstName), value(req.LastName), value(req.Email))
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	s.Logger.Info("user created", "userId", u.ID, "user", u.Username, "admin", u.IsAdmin, "by", adminName(r))
	s.mailWelcome(u)
	s.writeUser(w, r, http.StatusCreated, u.ID)
}

func (s *server) handlePatchUser(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	var req struct {
		Username *string `json:"username"`
		IsAdmin  *bool   `json:"isAdmin"`
		profileInput
		Base formBase `json:"base"` // optional: form_base.go
	}
	if !decodeJSON(w, r, maxUsersBody, &req) {
		return
	}
	if req.Username != nil && !validate.Username(*req.Username) {
		writeFieldError(w, "username", msgBadUsername)
		return
	}
	if !req.profileInput.check(w) {
		return
	}
	if req.IsAdmin != nil && !*req.IsAdmin && isCurrentUser(r, id) {
		writeError(w, http.StatusConflict, msgSelfRole)
		return
	}
	s.formMu.Lock()
	defer s.formMu.Unlock()
	before, ok := s.targetUser(w, r, id)
	if !ok {
		return
	}
	stored := userForm{before.Username, before.IsAdmin, before.FirstName, before.LastName, before.Email}
	if !s.checkBase(w, req.Base, stored, stored.with(req.Username, req.IsAdmin, req.profileInput)) {
		return
	}
	// A demotion ends the user's sessions in the same transaction, so
	// nothing opened with admin rights (a console in a protected
	// container) lingers.
	if err := s.Store.UpdateUser(r.Context(), id, req.Username, req.IsAdmin); err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	if req.Username != nil && *req.Username != before.Username {
		s.Logger.Info("user renamed", "userId", id, "user", before.Username, "to", *req.Username, "by", adminName(r))
	}
	if req.IsAdmin != nil && *req.IsAdmin != before.IsAdmin {
		s.Logger.Info("user role changed", "userId", id, "user", before.Username, "admin", *req.IsAdmin, "by", adminName(r))
	}
	if req.profileInput.any() {
		if err := s.Store.SetUserProfile(r.Context(), id, req.profileInput.store()); err != nil {
			s.writeUserStoreError(w, err, "user")
			return
		}
		if req.Email != nil && *req.Email != before.Email {
			// The email is where a password reset link goes: worth a line.
			s.Logger.Info("user email changed by an administrator", "userId", id, "user", before.Username, "by", adminName(r))
		}
	}
	s.writeUser(w, r, http.StatusOK, id)
}

func (s *server) handleSetUserPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, maxUsersBody, &req) {
		return
	}
	if isCurrentUser(r, id) {
		writeError(w, http.StatusConflict, msgSelfPassword)
		return
	}
	if err := validate.Password(req.Password); err != nil {
		writeFieldError(w, "password", err.Error())
		return
	}
	target, ok := s.targetUser(w, r, id)
	if !ok {
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	if err := s.Store.SetPasswordRevokeSessions(r.Context(), id, hash, true); err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	s.Logger.Info("user password set by an administrator", "userId", id, "user", target.Username, "by", adminName(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleResetUser2FA(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	if isCurrentUser(r, id) {
		writeError(w, http.StatusConflict, msgSelfTwoFactor)
		return
	}
	target, ok := s.targetUser(w, r, id)
	if !ok {
		return
	}
	// Also ends the user's sessions, in the same transaction.
	if err := s.Store.DisableTOTP(r.Context(), id, true); err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	s.Logger.Info("two-factor sign-in turned off by an administrator", "userId", id, "user", target.Username, "by", adminName(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	if isCurrentUser(r, id) {
		writeError(w, http.StatusConflict, msgSelfDelete)
		return
	}
	target, ok := s.targetUser(w, r, id)
	if !ok {
		return
	}
	// Sessions, grants, memberships, recovery codes and passkeys go with the row.
	if err := s.Store.DeleteUser(r.Context(), id); err != nil {
		s.writeUserStoreError(w, err, "user")
		return
	}
	s.Logger.Info("user deleted", "userId", id, "user", target.Username, "by", adminName(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleSetUserHosts(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "userID", "user")
	if !ok {
		return
	}
	var req struct {
		HostIDs *[]string `json:"hostIds"`
		Version string    `json:"version"`
	}
	if !decodeJSON(w, r, maxUsersBody, &req) || !checkGrantHostIDs(w, req.HostIDs) || !checkListVersion(w, req.Version) {
		return
	}
	target, ok := s.targetUser(w, r, id)
	if !ok {
		return
	}
	if err := s.Store.SetUserHosts(r.Context(), id, *req.HostIDs, req.Version); err != nil {
		s.writeListError(w, err, "user", "hostIds", *req.HostIDs)
		return
	}
	s.Logger.Info("user host access set", "userId", id, "user", target.Username, "hosts", len(*req.HostIDs), "by", adminName(r))
	s.writeUser(w, r, http.StatusOK, id)
}
