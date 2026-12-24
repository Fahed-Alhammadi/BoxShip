package server

// Live events for changes made through the API. announceChanges runs around
// every state-changing /api request; when one succeeded it publishes what
// routeChanges lists for the route. A new route that changes something needs
// an entry there: TestEveryChangingRouteIsAnnounced fails without one.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

// routeChange is what a successful request to a route changed for other
// pages. A route that publishes nothing here says why.
type routeChange struct {
	areas   []string // liveApp events
	hosts   bool     // the host list, names or access (liveHosts)
	me      bool     // the caller's own account
	user    bool     // the account of {userID}
	stack   bool     // the record of stack {name}
	updates bool     // what the Updates page shows: of {hostID}, or BoxShip's own
	session bool     // the caller's session ended
	disk    bool     // the measured disk use of {hostID} is out of date
	why     string   // nothing to publish here, because …
}

// Reasons used more than once.
const (
	whyDocker  = "Docker reports it (engine_watch.go)"
	whyLock    = "the stack's operation lock reports start and end (lockStack)"
	whyJob     = "the update job reports start and end (watchUpdates)"
	whyCheck   = "the update checker reports start and end (watchUpdates)"
	whyReads   = "it only reads or tests"
	whySignIn  = "signing in changes nothing other pages show"
	whyMetrics = "history pages read again on their own"
)

// routeChanges has every route with a method other than GET.
var routeChanges = map[string]routeChange{
	// Sign-in and the own account.
	"POST /api/auth/login":                          {why: whySignIn},
	"POST /api/auth/login/2fa":                      {why: whySignIn},
	"POST /api/auth/passkey/begin":                  {why: whySignIn},
	"POST /api/auth/passkey/finish":                 {why: whySignIn},
	"POST /api/auth/forgot":                         {why: "it only sends an email"},
	"POST /api/auth/reset":                          {why: "handleResetPassword publishes: only it knows the user"},
	"POST /api/auth/logout":                         {session: true},
	"POST /api/account/password":                    {me: true, areas: []string{areaUsers}},
	"PATCH /api/account/profile":                    {me: true, areas: []string{areaUsers}},
	"POST /api/account/two-factor/setup":            {why: "nothing changes until the code is confirmed"},
	"POST /api/account/two-factor/enable":           {me: true, areas: []string{areaUsers}},
	"POST /api/account/two-factor/disable":          {me: true, areas: []string{areaUsers}},
	"POST /api/account/two-factor/recovery-codes":   {me: true},
	"DELETE /api/account":                           {session: true, areas: []string{areaUsers, areaTeams}},
	"POST /api/account/passkeys/begin":              {why: "nothing changes until the passkey is registered"},
	"POST /api/account/passkeys/finish":             {me: true, areas: []string{areaUsers}},
	"PATCH /api/account/passkeys/{passkeyID}":       {me: true},
	"POST /api/account/passkeys/{passkeyID}/remove": {me: true, areas: []string{areaUsers}},

	// Users and teams. The members of a changed team are told by the
	// handlers in teams.go, which know the members before the change.
	"POST /api/users":                             {areas: []string{areaUsers}},
	"PATCH /api/users/{userID}":                   {user: true, hosts: true, areas: []string{areaUsers}},
	"POST /api/users/{userID}/password":           {user: true, areas: []string{areaUsers}},
	"DELETE /api/users/{userID}/two-factor":       {user: true, areas: []string{areaUsers}},
	"DELETE /api/users/{userID}/passkeys":         {user: true, areas: []string{areaUsers}},
	"DELETE /api/users/{userID}":                  {user: true, areas: []string{areaUsers, areaTeams}},
	"PUT /api/users/{userID}/hosts":               {user: true, hosts: true, areas: []string{areaUsers}},
	"POST /api/teams":                             {areas: []string{areaTeams}},
	"PATCH /api/teams/{teamID}":                   {areas: []string{areaTeams}},
	"DELETE /api/teams/{teamID}":                  {hosts: true, areas: []string{areaTeams, areaUsers}},
	"PUT /api/teams/{teamID}/members":             {hosts: true, areas: []string{areaTeams, areaUsers}},
	"PUT /api/teams/{teamID}/members/{userID}":    {user: true, hosts: true, areas: []string{areaTeams, areaUsers}},
	"DELETE /api/teams/{teamID}/members/{userID}": {user: true, hosts: true, areas: []string{areaTeams, areaUsers}},
	"PUT /api/teams/{teamID}/hosts":               {hosts: true, areas: []string{areaTeams}},

	// Settings, registries, templates, backups. The server settings hold
	// the templates address too.
	"PUT /api/settings/server":            {areas: []string{areaSettings, areaTemplates}},
	"PUT /api/settings/email":             {areas: []string{areaSettings}},
	"POST /api/settings/email/test":       {why: whyReads},
	"POST /api/registries":                {areas: []string{areaRegistries}},
	"POST /api/registries/test":           {why: whyReads},
	"PATCH /api/registries/{registryID}":  {areas: []string{areaRegistries}},
	"DELETE /api/registries/{registryID}": {areas: []string{areaRegistries}},
	"POST /api/templates/refresh":         {areas: []string{areaTemplates}},
	"DELETE /api/system/backups/{name}":   {areas: []string{areaBackups}},
	"DELETE /api/metrics":                 {why: whyMetrics},

	// Hosts. A removed host takes its grants with it.
	"POST /api/hosts":                 {hosts: true},
	"PATCH /api/hosts/{hostID}":       {hosts: true},
	"PUT /api/hosts/{hostID}/address": {hosts: true},
	"POST /api/hosts/{hostID}/token":  {hosts: true},
	"DELETE /api/hosts/{hostID}":      {hosts: true, areas: []string{areaUsers, areaTeams}},

	// Containers, images, networks, volumes.
	"POST /api/hosts/{hostID}/containers":                  {why: whyDocker},
	"POST /api/hosts/{hostID}/containers/{id}/recreate":    {why: whyDocker},
	"POST /api/hosts/{hostID}/containers/{id}/rename":      {why: whyDocker},
	"POST /api/hosts/{hostID}/containers/{id}/{action}":    {why: whyDocker},
	"DELETE /api/hosts/{hostID}/containers/{id}":           {disk: true, why: whyDocker},
	"POST /api/hosts/{hostID}/images/pull":                 {disk: true, why: whyDocker},
	"POST /api/hosts/{hostID}/images/build":                {disk: true, why: whyDocker},
	"POST /api/hosts/{hostID}/images/import":               {disk: true, why: whyDocker},
	"POST /api/hosts/{hostID}/images/prune":                {disk: true, why: whyDocker},
	"DELETE /api/hosts/{hostID}/images/{imageID}":          {disk: true, why: whyDocker},
	"POST /api/hosts/{hostID}/images/{imageID}/tag":        {why: whyDocker},
	"POST /api/hosts/{hostID}/networks":                    {why: whyDocker},
	"POST /api/hosts/{hostID}/networks/prune":              {why: whyDocker},
	"DELETE /api/hosts/{hostID}/networks/{netID}":          {why: whyDocker},
	"POST /api/hosts/{hostID}/networks/{netID}/connect":    {why: whyDocker},
	"POST /api/hosts/{hostID}/networks/{netID}/disconnect": {why: whyDocker},
	"POST /api/hosts/{hostID}/volumes":                     {why: whyDocker},
	"POST /api/hosts/{hostID}/volumes/prune":               {disk: true, why: whyDocker},
	"DELETE /api/hosts/{hostID}/volumes/{name}":            {disk: true, why: whyDocker},

	// Stacks.
	"POST /api/hosts/{hostID}/stacks":                                  {why: "createStack publishes: the name is in the body"},
	"POST /api/hosts/{hostID}/templates/{templateID}/stack":            {why: "createStack publishes: the name is in the body"},
	"POST /api/hosts/{hostID}/stacks/validate":                         {why: whyReads},
	"PUT /api/hosts/{hostID}/stacks/{name}":                            {stack: true},
	"DELETE /api/hosts/{hostID}/stacks/{name}":                         {disk: true, why: whyLock},
	"POST /api/hosts/{hostID}/stacks/{name}/deploy":                    {disk: true, why: whyLock},
	"POST /api/hosts/{hostID}/stacks/{name}/stop":                      {why: whyLock},
	"POST /api/hosts/{hostID}/stacks/{name}/start":                     {why: whyLock},
	"POST /api/hosts/{hostID}/stacks/{name}/restart":                   {why: whyLock},
	"DELETE /api/hosts/{hostID}/external-stacks/{project}":             {disk: true, why: whyDocker},
	"POST /api/hosts/{hostID}/external-stacks/{project}/start":         {why: whyDocker},
	"POST /api/hosts/{hostID}/external-stacks/{project}/stop":          {why: whyDocker},
	"POST /api/hosts/{hostID}/external-stacks/{project}/adopt-preview": {why: whyReads},

	// Updates.
	"POST /api/updates/check":                             {why: whyCheck},
	"POST /api/hosts/{hostID}/updates/check":              {why: whyCheck},
	"POST /api/hosts/{hostID}/updates/check-image":        {why: whyCheck},
	"POST /api/hosts/{hostID}/updates/ignore":             {updates: true},
	"DELETE /api/hosts/{hostID}/updates/ignore":           {updates: true},
	"PUT /api/hosts/{hostID}/updates/auto":                {updates: true},
	"DELETE /api/hosts/{hostID}/containers/{id}/rollback": {updates: true},
	"DELETE /api/hosts/{hostID}/stacks/{name}/rollback":   {updates: true},
	"POST /api/hosts/{hostID}/containers/{id}/update":     {why: whyJob},
	"POST /api/hosts/{hostID}/containers/{id}/rollback":   {why: whyJob},
	"POST /api/hosts/{hostID}/stacks/{name}/update":       {why: whyJob},
	"POST /api/hosts/{hostID}/stacks/{name}/rollback":     {why: whyJob},
	"POST /api/hosts/{hostID}/updates/all":                {why: whyJob},
	"POST /api/system/update/check":                       {updates: true},
	"POST /api/system/update":                             {why: whyJob},
	"POST /api/hosts/{hostID}/agent/update":               {why: whyJob},
	"POST /api/agents/update":                             {why: whyJob},
}

// statusWriter remembers the status of an answer. Unwrap lets
// http.ResponseController reach the connection (flushing streamed answers).
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.code == 0 || w.code < 200 { // 1xx answers come before the real one
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ok reports a 2xx answer (net/http sends 200 when a handler writes none).
func (w *statusWriter) ok() bool { return w.code == 0 || (w.code >= 200 && w.code < 300) }

// announceChanges publishes the live events of a state-changing request
// once its handler returned: for a streamed operation, at its end. It runs
// inside the session middleware.
func (s *server) announceChanges(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		var hostID string // set by hostFor
		r = r.WithContext(context.WithValue(r.Context(), resolvedHostKey{}, &hostID))
		next.ServeHTTP(sw, r)
		// The router has filled in the pattern and the parameters by now.
		c, known := routeChanges[r.Method+" "+chi.RouteContext(r.Context()).RoutePattern()]
		if !known {
			return
		}
		if c.disk && hostID != "" && sw.code != http.StatusForbidden && sw.code != http.StatusNotFound {
			// Also after a failure: part of the work may have been done.
			s.dropDiskUsage(hostID)
		}
		if sw.ok() {
			s.announce(r, c)
		}
	})
}

func (s *server) announce(r *http.Request, c routeChange) {
	u, _ := currentUser(r.Context())
	hostID := chi.URLParam(r, "hostID")
	// Accounts first: a stream whose session or rights ended must not get
	// the rest.
	if c.session {
		s.checkSessions(u.ID)
	}
	if c.me {
		s.publishMe(u.ID)
	}
	if c.user {
		if id, err := strconv.ParseInt(chi.URLParam(r, "userID"), 10, 64); err == nil {
			s.publishMe(id)
		}
	}
	if c.hosts {
		s.publishHosts()
	}
	for _, area := range c.areas {
		s.publishApp(area)
	}
	if c.stack {
		if name, err := urlParam(r, "name"); err == nil {
			s.publishStack(hostID, name)
		}
	}
	if c.updates {
		s.publishUpdates(hostID)
	}
}
