package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/hosts"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

func TestAddHostShowsTokenOnce(t *testing.T) {
	e := b2NewEnv(t, nil)
	before := time.Now()
	rec := e.admin.do(e.h, "POST", "/api/hosts", `{"name":"  nas  "}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		Host      hosts.Host `json:"host"`
		JoinToken string     `json:"joinToken"`
		ExpiresAt time.Time  `json:"expiresAt"`
		Image     string     `json:"image"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[a-z2-7]{12}$`).MatchString(resp.Host.ID) || resp.Host.Name != "nas" ||
		resp.Host.Kind != hosts.KindAgent || resp.Host.Status != hosts.Pending {
		t.Fatalf("host %+v", resp.Host)
	}
	if !validate.JoinToken(resp.JoinToken) || resp.Image != "ghcr.io/fahed-alhammadi/boxship:latest" {
		t.Fatalf("token %q image %q", resp.JoinToken, resp.Image)
	}
	if d := resp.ExpiresAt.Sub(before); d < 23*time.Hour || d > 25*time.Hour {
		t.Fatalf("expires in %v", d)
	}
	// Never again: not in the host list, not in the logs, not in the DB.
	list := e.admin.do(e.h, "GET", "/api/hosts", "")
	if strings.Contains(list.Body.String(), resp.JoinToken) || !strings.Contains(list.Body.String(), `"joinTokenExpiresAt"`) {
		t.Fatalf("host list: %s", list.Body)
	}
	if strings.Contains(e.logs.String(), resp.JoinToken) || strings.Contains(e.logs.String(), resp.JoinToken[4:]) {
		t.Fatal("join token logged")
	}
	// After the agent used it, it is not in the logs either.
	e.mustDial(t, b2Agent{token: resp.JoinToken})
	e.waitStatus(t, resp.Host.ID, hosts.Online)
	if strings.Contains(e.logs.String(), resp.JoinToken[4:]) {
		t.Fatal("join token logged at enrolment")
	}
}

func TestAddHostValidation(t *testing.T) {
	e := b2NewEnv(t, nil)
	for _, body := range []string{`{"name":""}`, `{"name":"-bad"}`, `{"name":"` + strings.Repeat("a", 65) + `"}`, `{"name":"x","extra":1}`, `nope`} {
		if rec := e.admin.do(e.h, "POST", "/api/hosts", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	e.addHost(t, "nas")
	if rec := e.admin.do(e.h, "POST", "/api/hosts", `{"name":"NAS"}`); rec.Code != http.StatusConflict {
		t.Fatalf("duplicate name: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "POST", "/api/hosts", `{"name":"local"}`); rec.Code != http.StatusConflict {
		t.Fatalf("local's name: %d", rec.Code)
	}
}

func TestRenameHost(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, _ := e.addHost(t, "nas")
	e.addHost(t, "backup")
	rec := e.admin.do(e.h, "PATCH", "/api/hosts/"+id, `{"name":"storage"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"storage"`) {
		t.Fatalf("rename: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "PATCH", "/api/hosts/"+id, `{"name":"Backup"}`); rec.Code != http.StatusConflict {
		t.Fatalf("conflict: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "PATCH", "/api/hosts/zzzzzzzzzzzz", `{"name":"x"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "PATCH", "/api/hosts/NOT-AN-ID", `{"name":"x"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("bad id: %d", rec.Code)
	}
	// The local host can be renamed, and the registry follows at once.
	if rec := e.admin.do(e.h, "PATCH", "/api/hosts/local", `{"name":"server"}`); rec.Code != 200 {
		t.Fatalf("rename local: %d %s", rec.Code, rec.Body)
	}
	if h, _, _ := e.local.Get(context.Background(), "local"); h.Name != "server" {
		t.Fatalf("local registry name %q", h.Name)
	}
}

// An admin sets the address a host's published ports are reached at; the
// host list then carries it for the port links.
func TestHostAddress(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, _ := e.addHost(t, "nas")
	rec := e.admin.do(e.h, "PUT", "/api/hosts/"+id+"/address", `{"address":" NAS.example.com "}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"address":"nas.example.com"`) {
		t.Fatalf("set: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "PUT", "/api/hosts/local/address", `{"address":"192.168.1.10"}`); rec.Code != 200 {
		t.Fatalf("set local: %d %s", rec.Code, rec.Body)
	}
	list := e.admin.do(e.h, "GET", "/api/hosts", "").Body.String()
	if !strings.Contains(list, `"address":"nas.example.com"`) || !strings.Contains(list, `"address":"192.168.1.10"`) {
		t.Fatalf("list: %s", list)
	}
	for _, bad := range []string{"http://nas", "nas:8080", "nas/x", "a b"} {
		if rec := e.admin.do(e.h, "PUT", "/api/hosts/"+id+"/address", `{"address":"`+bad+`"}`); rec.Code != http.StatusBadRequest {
			t.Fatalf("%q: %d", bad, rec.Code)
		}
	}
	// Empty clears it.
	rec = e.admin.do(e.h, "PUT", "/api/hosts/"+id+"/address", `{"address":""}`)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"address"`) {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body)
	}
	if rec := e.admin.do(e.h, "PUT", "/api/hosts/zzzzzzzzzzzz/address", `{"address":"nas"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown: %d", rec.Code)
	}
}

func TestLocalHostRefusals(t *testing.T) {
	e := b2NewEnv(t, nil)
	if rec := e.admin.do(e.h, "POST", "/api/hosts/local/token", ""); rec.Code != http.StatusConflict {
		t.Fatalf("token for local: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/hosts/local", ""); rec.Code != http.StatusConflict {
		t.Fatalf("delete local: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "DELETE", "/api/hosts/zzzzzzzzzzzz", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("delete unknown: %d", rec.Code)
	}
	if rec := e.admin.do(e.h, "POST", "/api/hosts/zzzzzzzzzzzz/token", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("token unknown: %d", rec.Code)
	}
}

func TestRepairPendingHostReplacesToken(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, first := e.addHost(t, "nas")
	rec := e.admin.do(e.h, "POST", "/api/hosts/"+id+"/token", "")
	var tok struct {
		JoinToken string `json:"joinToken"`
		Image     string `json:"image"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tok)
	if rec.Code != 200 || !validate.JoinToken(tok.JoinToken) || tok.JoinToken == first || tok.Image == "" {
		t.Fatalf("token: %d %s", rec.Code, rec.Body)
	}
	if _, err := e.dial(t, b2Agent{token: first}); err == nil {
		t.Fatal("the replaced token still works")
	}
	e.mustDial(t, b2Agent{token: tok.JoinToken, ip: "198.51.100.50"})
}

func TestHostAdminRoutesNeedAdmin(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, _ := e.addHost(t, "nas")
	bob := signIn(t, e.h, "bob")
	for _, r := range [][3]string{
		{"POST", "/api/hosts", `{"name":"x"}`},
		{"PATCH", "/api/hosts/" + id, `{"name":"x"}`},
		{"PATCH", "/api/hosts/local", `{"name":"x"}`},
		{"POST", "/api/hosts/" + id + "/token", ""},
		{"DELETE", "/api/hosts/" + id, ""},
		{"GET", "/api/hosts/" + id + "/access", ""},
	} {
		if rec := bob.do(e.h, r[0], r[1], r[2]); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s as a user: %d", r[0], r[1], rec.Code)
		}
		// Without the CSRF token, state-changing calls fail for admins too.
		if r[0] != "GET" {
			if rec := do(e.h, r[0], r[1], r[2], nil, e.admin.cookie); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s without CSRF: %d", r[0], r[1], rec.Code)
			}
		}
	}
}

// b2Grant grants hostID to userID with SQL (the grant store methods belong
// to the users-and-teams area).
func b2Grant(t *testing.T, e *b2Env, hostID string, userID int64) {
	t.Helper()
	db, err := sql.Open("sqlite", e.dbPath+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO host_users (host_id, user_id) VALUES (?, ?)`, hostID, userID); err != nil {
		t.Fatal(err)
	}
}

func TestHostAccessList(t *testing.T) {
	e := b2NewEnv(t, nil)
	id, _ := e.addHost(t, "nas")
	bob, _ := e.st.UserByUsername(context.Background(), "bob")
	b2Grant(t, e, id, bob.ID)
	rec := e.admin.do(e.h, "GET", "/api/hosts/"+id+"/access", "")
	if rec.Code != 200 {
		t.Fatalf("access: %d %s", rec.Code, rec.Body)
	}
	var resp struct {
		Users []struct {
			Username string `json:"username"`
		} `json:"users"`
		Teams []any `json:"teams"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Users) != 1 || resp.Users[0].Username != "bob" || resp.Teams == nil {
		t.Fatalf("access %s", rec.Body)
	}
	if rec := e.admin.do(e.h, "GET", "/api/hosts/zzzzzzzzzzzz/access", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown host access: %d", rec.Code)
	}
}
