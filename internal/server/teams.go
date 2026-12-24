package server

// Teams API (admin): a team's members may use the hosts granted to it.
// Team-scoped changes may carry ?expectName= (409 when the team was renamed
// or its id reused); single-member toggles may carry ?expectUsername= for
// the user.

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/store"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

const (
	msgBadTeamName = "team name must be 1–64 letters, digits, spaces, _ . or -, starting with a letter or digit"
	msgTeamChanged = "this team was renamed or replaced by someone else; reload"
)

type teamJSON struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	MemberIDs []int64   `json:"memberIds"`
	HostIDs   []string  `json:"hostIds"`
	// Versions of MemberIDs and HostIDs, sent back with the PUT that
	// replaces the list.
	MembersVersion string `json:"membersVersion"`
	HostsVersion   string `json:"hostsVersion"`
}

func newTeamJSON(t store.Team) teamJSON {
	return teamJSON{ID: t.ID, Name: t.Name, CreatedAt: t.CreatedAt, MemberIDs: t.MemberIDs, HostIDs: t.HostIDs,
		MembersVersion: store.ListVersion(t.MemberIDs), HostsVersion: store.ListVersion(t.HostIDs)}
}

// writeTeam answers with the current state of team id.
func (s *server) writeTeam(w http.ResponseWriter, r *http.Request, status int, id int64) {
	t, err := s.Store.TeamByID(r.Context(), id)
	if err != nil {
		s.writeUserStoreError(w, err, "team")
		return
	}
	writeJSON(w, status, newTeamJSON(t))
}

// targetTeam loads team id for a change and, when the request carries
// ?expectName=, refuses with 409 unless it is the team's name. On failure
// the response is written and ok is false.
func (s *server) targetTeam(w http.ResponseWriter, r *http.Request, id int64) (store.Team, bool) {
	t, err := s.Store.TeamByID(r.Context(), id)
	if err != nil {
		s.writeUserStoreError(w, err, "team")
		return store.Team{}, false
	}
	if want := r.URL.Query().Get("expectName"); want != "" && want != t.Name {
		writeError(w, http.StatusConflict, msgTeamChanged)
		return store.Team{}, false
	}
	return t, true
}

// decodeTeamName reads {name} and validates it.
func decodeTeamName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, maxUsersBody, &req) {
		return "", false
	}
	if !validate.TeamName(req.Name) {
		writeFieldError(w, "name", msgBadTeamName)
		return "", false
	}
	return req.Name, true
}

func (s *server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListTeams(r.Context())
	if err != nil {
		s.writeUserStoreError(w, err, "team")
		return
	}
	out := make([]teamJSON, len(list))
	for i, t := range list {
		out[i] = newTeamJSON(t)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "teamID", "team")
	if !ok {
		return
	}
	s.writeTeam(w, r, http.StatusOK, id)
}

func (s *server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	name, ok := decodeTeamName(w, r)
	if !ok {
		return
	}
	t, err := s.Store.CreateTeam(r.Context(), name)
	if err != nil {
		s.writeUserStoreError(w, err, "team")
		return
	}
	s.Logger.Info("team created", "teamId", t.ID, "team", t.Name, "by", adminName(r))
	writeJSON(w, http.StatusCreated, newTeamJSON(t))
}

func (s *server) handleRenameTeam(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "teamID", "team")
	if !ok {
		return
	}
	name, ok := decodeTeamName(w, r)
	if !ok {
		return
	}
	before, ok := s.targetTeam(w, r, id)
	if !ok {
		return
	}
	if err := s.Store.RenameTeam(r.Context(), id, name); err != nil {
		s.writeUserStoreError(w, err, "team")
		return
	}
	s.Logger.Info("team renamed", "teamId", id, "team", before.Name, "to", name, "by", adminName(r))
	s.writeTeam(w, r, http.StatusOK, id)
}

func (s *server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "teamID", "team")
	if !ok {
		return
	}
	before, ok := s.targetTeam(w, r, id)
	if !ok {
		return
	}
	if err := s.Store.DeleteTeam(r.Context(), id); err != nil {
		s.writeUserStoreError(w, err, "team")
		return
	}
	s.publishMe(before.MemberIDs...)
	s.Logger.Info("team deleted", "teamId", id, "team", before.Name, "by", adminName(r))
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleSetTeamMembers(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "teamID", "team")
	if !ok {
		return
	}
	var req struct {
		UserIDs *[]int64 `json:"userIds"`
		Version string   `json:"version"`
	}
	if !decodeJSON(w, r, maxUsersBody, &req) {
		return
	}
	if req.UserIDs == nil {
		writeFieldError(w, "userIds", "userIds is required")
		return
	}
	if len(*req.UserIDs) > validate.MaxIDList {
		writeFieldError(w, "userIds", "at most "+strconv.Itoa(validate.MaxIDList)+" users")
		return
	}
	ids := make([]string, len(*req.UserIDs))
	for i, uid := range *req.UserIDs {
		if uid <= 0 {
			writeFieldError(w, "userIds["+strconv.Itoa(i)+"]", "unknown user")
			return
		}
		ids[i] = strconv.FormatInt(uid, 10)
	}
	if !checkListVersion(w, req.Version) {
		return
	}
	before, ok := s.targetTeam(w, r, id)
	if !ok {
		return
	}
	if err := s.Store.SetTeamMembers(r.Context(), id, *req.UserIDs, req.Version); err != nil {
		s.writeListError(w, err, "team", "userIds", ids)
		return
	}
	s.publishMe(append(slices.Clone(before.MemberIDs), *req.UserIDs...)...)
	s.Logger.Info("team members set", "teamId", id, "team", before.Name, "members", len(*req.UserIDs), "by", adminName(r))
	s.writeTeam(w, r, http.StatusOK, id)
}

func (s *server) handleSetTeamHosts(w http.ResponseWriter, r *http.Request) {
	id, ok := numericIDParam(w, r, "teamID", "team")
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
	before, ok := s.targetTeam(w, r, id)
	if !ok {
		return
	}
	if err := s.Store.SetTeamHosts(r.Context(), id, *req.HostIDs, req.Version); err != nil {
		s.writeListError(w, err, "team", "hostIds", *req.HostIDs)
		return
	}
	s.publishMe(before.MemberIDs...)
	s.Logger.Info("team host access set", "teamId", id, "team", before.Name, "hosts", len(*req.HostIDs), "by", adminName(r))
	s.writeTeam(w, r, http.StatusOK, id)
}

// handleTeamMember adds (PUT) or removes (DELETE) one member without
// touching the others; repeating it changes nothing. No body.
func (s *server) handleTeamMember(member bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		teamID, ok := numericIDParam(w, r, "teamID", "team")
		if !ok {
			return
		}
		userID, ok := numericIDParam(w, r, "userID", "user")
		if !ok {
			return
		}
		team, ok := s.targetTeam(w, r, teamID)
		if !ok {
			return
		}
		user, ok := s.targetUser(w, r, userID)
		if !ok {
			return
		}
		if err := s.Store.SetTeamMember(r.Context(), teamID, userID, member); err != nil {
			if _, unknownUser := err.(*store.UnknownIDError); unknownUser {
				writeError(w, http.StatusNotFound, "unknown user")
				return
			}
			s.writeUserStoreError(w, err, "team")
			return
		}
		what := "team member removed"
		if member {
			what = "team member added"
		}
		s.Logger.Info(what, "teamId", teamID, "team", team.Name, "userId", userID, "user", user.Username, "by", adminName(r))
		s.writeTeam(w, r, http.StatusOK, teamID)
	}
}
