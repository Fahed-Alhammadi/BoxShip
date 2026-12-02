package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestAdminUserProfileFields(t *testing.T) {
	e := newEmailEnv(t, nil)
	// Existing users show empty strings, never null.
	rec := e.admin.do(e.h, "GET", "/api/users", "")
	if rec.Code != 200 || strings.Count(rec.Body.String(), `"firstName":"","lastName":"","email":""`) != 2 {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}

	// Create with the fields (trimmed).
	rec = e.admin.do(e.h, "POST", "/api/users",
		`{"username":"carol","password":"a-long-first-password","firstName":" Carol ","lastName":"Jones","email":" carol@example.com "}`)
	u := b3Decode[adminUserJSON](t, rec, 201)
	if u.FirstName != "Carol" || u.LastName != "Jones" || u.Email != "carol@example.com" || !u.MustChangePassword {
		t.Fatalf("created %+v", u)
	}
	// Field errors by name, on create and on change; nothing is created.
	long := strings.Repeat("x", 65)
	for body, field := range map[string]string{
		`"firstName":"a\nb"`:          "firstName",
		`"firstName":"` + long + `"`:  "firstName",
		`"lastName":"a\u0000b"`:       "lastName",
		`"email":"nope"`:              "email",
		`"email":"a@b.c\r\nBcc: x@y"`: "email",
		`"email":"a@b.c, d@e.f"`:      "email",
	} {
		b4WantField(t, e.admin.do(e.h, "POST", "/api/users", `{"username":"dave","password":"a-long-first-password",`+body+`}`), 400, field)
		b4WantField(t, e.admin.do(e.h, "PATCH", "/api/users/"+b4Itoa(u.ID), `{`+body+`}`), 400, field)
	}
	if rec := e.admin.do(e.h, "GET", "/api/users", ""); strings.Contains(rec.Body.String(), "dave") {
		t.Fatal("a refused user was created")
	}

	// Change: fields left out stay, "" clears, other fields still work.
	rec = e.admin.do(e.h, "PATCH", "/api/users/"+b4Itoa(u.ID), `{"lastName":"Smith","email":""}`)
	u = b3Decode[adminUserJSON](t, rec, 200)
	if u.FirstName != "Carol" || u.LastName != "Smith" || u.Email != "" || u.Username != "carol" {
		t.Fatalf("patched %+v", u)
	}
	rec = e.admin.do(e.h, "PATCH", "/api/users/"+b4Itoa(u.ID), `{"username":"caroline","email":"c@example.org"}`)
	u = b3Decode[adminUserJSON](t, rec, 200)
	if u.Username != "caroline" || u.Email != "c@example.org" || u.LastName != "Smith" {
		t.Fatalf("patched %+v", u)
	}
	if !strings.Contains(e.log.String(), "user email changed by an administrator") {
		t.Fatalf("no audit line:\n%s", e.log)
	}
	if rec := e.admin.do(e.h, "PATCH", "/api/users/9999", `{"email":"x@example.org"}`); rec.Code != 404 {
		t.Fatalf("unknown user: %d", rec.Code)
	}
	// Two users may share an address.
	rec = e.admin.do(e.h, "PATCH", "/api/users/"+b4Itoa(e.bobID), `{"email":"c@example.org"}`)
	if b3Decode[adminUserJSON](t, rec, 200).Email != "c@example.org" {
		t.Fatal("shared address refused")
	}
	rec = e.admin.do(e.h, "GET", "/api/users/"+b4Itoa(u.ID), "")
	if got := b3Decode[adminUserJSON](t, rec, 200); got.Email != "c@example.org" || got.FirstName != "Carol" {
		t.Fatalf("get %+v", got)
	}
}

func TestAccountProfile(t *testing.T) {
	e := newEmailEnv(t, nil)
	bob, _ := b4Login(t, e.b4Env, "bob")
	patch := func(body string) (int, sessionJSON, string) {
		rec := bob.do(e.h, "PATCH", "/api/account/profile", body)
		var out sessionJSON
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out, rec.Body.String()
	}
	// Names need no password; the answer is the signed-in user, as GET /auth/me.
	code, out, raw := patch(`{"firstName":"  Bob ","lastName":"Builder"}`)
	if code != 200 || out.User.FirstName != "Bob" || out.User.LastName != "Builder" || out.User.Email != "" ||
		out.User.Username != "bob" || out.CSRFToken != bob.csrf {
		t.Fatalf("names: %d %s", code, raw)
	}
	// The email is where reset links go: changing it needs the password.
	rec := bob.do(e.h, "PATCH", "/api/account/profile", `{"email":"bob@example.com"}`)
	b4WantField(t, rec, 400, "password")
	rec = bob.do(e.h, "PATCH", "/api/account/profile", `{"email":"bob@example.com","password":"wrong password here"}`)
	b4WantField(t, rec, 400, "password")
	if _, me := b4Me(t, e.b4Env, bob); me.Email != "" {
		t.Fatalf("email changed without the password: %+v", me)
	}
	code, out, raw = patch(`{"firstName":"Bob","lastName":"","email":"bob@example.com","password":"` + testPassword + `"}`)
	if code != 200 || out.User.Email != "bob@example.com" || out.User.LastName != "" || out.User.FirstName != "Bob" {
		t.Fatalf("email: %d %s", code, raw)
	}
	// The same address again is no change: no password needed.
	if code, _, raw := patch(`{"firstName":"Robert","lastName":"B","email":"bob@example.com"}`); code != 200 {
		t.Fatalf("unchanged email: %d %s", code, raw)
	}
	// GET /auth/me and the sign-in answer carry the fields.
	if code, me := b4Me(t, e.b4Env, bob); code != 200 || me.FirstName != "Robert" || me.LastName != "B" || me.Email != "bob@example.com" {
		t.Fatalf("me: %d %+v", code, me)
	}
	if rec := login(e.h, "bob", testPassword, nil); !strings.Contains(rec.Body.String(), `"firstName":"Robert","lastName":"B","email":"bob@example.com"`) {
		t.Fatalf("login answer: %s", rec.Body)
	}
	// Validation, by field.
	for body, field := range map[string]string{
		`{"firstName":"a\tb"}`:                           "firstName",
		`{"lastName":"` + strings.Repeat("y", 65) + `"}`: "lastName",
		`{"email":"bob at example"}`:                     "email",
	} {
		b4WantField(t, bob.do(e.h, "PATCH", "/api/account/profile", body), 400, field)
	}
	if rec := bob.do(e.h, "PATCH", "/api/account/profile", `{"isAdmin":true}`); rec.Code != 400 {
		t.Fatalf("unknown field: %d", rec.Code)
	}
	// CSRF and session as on the other account routes.
	if rec := do(e.h, "PATCH", "/api/account/profile", `{"firstName":"x"}`, nil, bob.cookie); rec.Code != 403 {
		t.Fatalf("without CSRF token: %d", rec.Code)
	}
	if rec := do(e.h, "PATCH", "/api/account/profile", `{"firstName":"x"}`, xrw); rec.Code != 401 {
		t.Fatalf("signed out: %d", rec.Code)
	}

	// A reset link sent to the old address stops working when the address
	// changes; clearing the address needs the password too.
	e.enable(t, "")
	token := askLink(t, e, "bob")
	b4WantField(t, bob.do(e.h, "PATCH", "/api/account/profile", `{"email":""}`), 400, "password")
	if code, _, raw := patch(`{"email":"","password":"` + testPassword + `"}`); code != 200 {
		t.Fatalf("clear email: %d %s", code, raw)
	}
	b4WantField(t, resetPassword(e, token, newPassword), 400, "token")
	if u, _ := e.st.UserByID(context.Background(), e.bobID); u.Email != "" || u.FirstName != "Robert" {
		t.Fatalf("stored %+v", u)
	}
	if !strings.Contains(e.log.String(), `msg="email changed" user=bob`) {
		t.Fatalf("no audit line:\n%s", e.log)
	}
}
