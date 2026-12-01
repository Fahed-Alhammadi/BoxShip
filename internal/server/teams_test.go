package server

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/store"
)

type b3Team struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	CreatedAt      string   `json:"createdAt"`
	MemberIDs      []int64  `json:"memberIds"`
	HostIDs        []string `json:"hostIds"`
	MembersVersion string   `json:"membersVersion"`
	HostsVersion   string   `json:"hostsVersion"`
}

// b3V0 is the version of an empty list.
var b3V0 = store.ListVersion([]string{})

func b3MakeTeam(t *testing.T, e *accessEnv, name string) b3Team {
	t.Helper()
	return b3Decode[b3Team](t, e.admin.do(e.h, "POST", "/api/teams", fmt.Sprintf(`{"name":%q}`, name)), http.StatusCreated)
}

func b3Members(ids []int64, version string) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return fmt.Sprintf(`{"userIds":[%s],"version":%q}`, strings.Join(parts, ","), version)
}

func b3HostList(ids []string, version string) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("%q", id)
	}
	return fmt.Sprintf(`{"hostIds":[%s],"version":%q}`, strings.Join(parts, ","), version)
}

func TestTeamsCRUDAPI(t *testing.T) {
	e := newAccessEnv(t, nil)
	ops := b3MakeTeam(t, e, "Ops team")
	if ops.ID == 0 || ops.MemberIDs == nil || ops.HostIDs == nil || ops.CreatedAt == "" || ops.MembersVersion != b3V0 {
		t.Fatalf("created %+v", ops)
	}
	b3Expect(t, e.admin.do(e.h, "POST", "/api/teams", `{"name":"ops TEAM"}`), 409, "a team with that name already exists")
	for _, bad := range []string{`""`, `" lead"`, `"x!"`, `"` + strings.Repeat("a", 65) + `"`} {
		b3Expect(t, e.admin.do(e.h, "POST", "/api/teams", `{"name":`+bad+`}`), 400, `"field":"name"`)
	}
	dev := b3MakeTeam(t, e, "dev")
	list := b3Decode[[]b3Team](t, e.admin.do(e.h, "GET", "/api/teams", ""), 200)
	if len(list) != 2 || list[0].Name != "dev" || list[1].Name != "Ops team" {
		t.Fatalf("list %+v", list)
	}
	path := fmt.Sprintf("/api/teams/%d", dev.ID)
	got := b3Decode[b3Team](t, e.admin.do(e.h, "PATCH", path, `{"name":"developers"}`), 200)
	if got.Name != "developers" {
		t.Fatalf("renamed %+v", got)
	}
	b3Expect(t, e.admin.do(e.h, "PATCH", path, `{"name":"OPS TEAM"}`), 409, "already exists")
	b3Expect(t, e.admin.do(e.h, "GET", path, ""), 200, `"developers"`)
	// A client that still knows the old name is refused.
	b3Expect(t, e.admin.do(e.h, "DELETE", path+"?expectName=dev", ""), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "PATCH", path+"?expectName=dev", `{"name":"x"}`), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "DELETE", path+"?expectName=developers", ""), 204)
	b3Expect(t, e.admin.do(e.h, "GET", path, ""), 404, "unknown team")
	b3Expect(t, e.admin.do(e.h, "DELETE", path, ""), 404, "unknown team")
	b3Expect(t, e.admin.do(e.h, "PATCH", "/api/teams/x", `{"name":"a"}`), 404, "unknown team")
}

func TestTeamMembersAndHostsAPI(t *testing.T) {
	e := newAccessEnv(t, nil)
	team := b3MakeTeam(t, e, "ops")
	base := fmt.Sprintf("/api/teams/%d", team.ID)
	adminID := e.adminID(t)

	got := b3Decode[b3Team](t, e.admin.do(e.h, "PUT", base+"/members", b3Members([]int64{e.bobID, adminID, e.bobID}, b3V0)), 200)
	if want := []int64{min(adminID, e.bobID), max(adminID, e.bobID)}; !slices.Equal(got.MemberIDs, want) {
		t.Fatalf("members %v want %v", got.MemberIDs, want)
	}
	if got.MembersVersion == b3V0 || got.MembersVersion != store.ListVersion(got.MemberIDs) {
		t.Fatalf("members version %q", got.MembersVersion)
	}
	mv := got.MembersVersion
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", b3Members([]int64{e.bobID, 4242}, mv)), 400, `"field":"userIds[1]"`, "4242")
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", `{"userIds":[0]}`), 400, `"field":"userIds[0]"`)
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", `{"userIds":["1"]}`), 400, "invalid request body")
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", `{}`), 400, `"field":"userIds"`)
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", `{"userIds":[]}`), 400, `"field":"version"`)
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/hosts", `{"hostIds":[]}`), 400, `"field":"version"`)
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/hosts", b3HostList([]string{"local", "bbbbbbbbbbbb"}, b3V0)), 400, `"field":"hostIds[1]"`)
	b3Expect(t, e.admin.do(e.h, "PUT", "/api/teams/999/members", b3Members(nil, b3V0)), 404, "unknown team")
	b3Expect(t, e.admin.do(e.h, "PUT", "/api/teams/999/hosts", b3HostList(nil, b3V0)), 404, "unknown team")
	got = b3Decode[b3Team](t, e.admin.do(e.h, "GET", base, ""), 200)
	if len(got.MemberIDs) != 2 || len(got.HostIDs) != 0 {
		t.Fatalf("changed after failures %+v", got)
	}

	// Through the team, bob sees the host; removed from the team, he does not.
	got = b3Decode[b3Team](t, e.admin.do(e.h, "PUT", base+"/hosts", b3HostList([]string{remoteID}, b3V0)), 200)
	if !slices.Equal(got.HostIDs, []string{remoteID}) {
		t.Fatalf("hosts %v", got.HostIDs)
	}
	hosts := func() []map[string]any {
		return b3Decode[[]map[string]any](t, e.bob.do(e.h, "GET", "/api/hosts", ""), 200)
	}
	if hs := hosts(); len(hs) != 1 || hs[0]["id"] != remoteID {
		t.Fatalf("bob sees %v", hs)
	}
	if rec := e.bob.do(e.h, "GET", "/api/hosts/"+remoteID+"/overview", ""); isUnknownHost(rec) {
		t.Fatal("team grant not honoured")
	}
	user := b3Decode[b3User](t, e.admin.do(e.h, "GET", fmt.Sprintf("/api/users/%d", e.bobID), ""), 200)
	if !slices.Equal(user.TeamIDs, []int64{team.ID}) {
		t.Fatalf("user teams %v", user.TeamIDs)
	}

	got = b3Decode[b3Team](t, e.admin.do(e.h, "PUT", base+"/members", b3Members([]int64{adminID}, got.MembersVersion)), 200)
	if hs := hosts(); len(hs) != 0 {
		t.Fatalf("bob still sees %v after leaving the team", hs)
	}
	b3Expect(t, e.bob.do(e.h, "GET", "/api/hosts/"+remoteID+"/overview", ""), 404, "unknown host")

	// Deleting the team removes its grants.
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", b3Members([]int64{e.bobID}, got.MembersVersion)), 200)
	if hs := hosts(); len(hs) != 1 {
		t.Fatalf("re-added: %v", hs)
	}
	b3Expect(t, e.admin.do(e.h, "DELETE", base, ""), 204)
	if hs := hosts(); len(hs) != 0 {
		t.Fatalf("bob sees %v after the team was deleted", hs)
	}
}

// TestStaleListCannotUndoARevocation: an admin with an old view of the
// members cannot re-add a user another admin removed.
func TestStaleListCannotUndoARevocation(t *testing.T) {
	e := newAccessEnv(t, nil)
	team := b3MakeTeam(t, e, "ops")
	base := fmt.Sprintf("/api/teams/%d", team.ID)
	adminID := e.adminID(t)
	seen := b3Decode[b3Team](t, e.admin.do(e.h, "PUT", base+"/members", b3Members([]int64{e.bobID}, b3V0)), 200)
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/hosts", b3HostList([]string{"local"}, b3V0)), 200)

	// Admin B revokes bob.
	b3Expect(t, e.admin.do(e.h, "DELETE", fmt.Sprintf("%s/members/%d", base, e.bobID), ""), 200)
	// Admin A, still showing bob, adds herself and saves the whole list.
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/members", b3Members([]int64{e.bobID, adminID}, seen.MembersVersion)),
		409, "changed by someone else; reload")
	b3Expect(t, e.admin.do(e.h, "PUT", base+"/hosts", b3HostList([]string{"local", remoteID}, b3V0)),
		409, "changed by someone else; reload")
	now := b3Decode[b3Team](t, e.admin.do(e.h, "GET", base, ""), 200)
	if len(now.MemberIDs) != 0 || len(now.HostIDs) != 1 {
		t.Fatalf("stale write applied: %+v", now)
	}
	if hs := b3Decode[[]map[string]any](t, e.bob.do(e.h, "GET", "/api/hosts", ""), 200); len(hs) != 0 {
		t.Fatalf("bob regained %v", hs)
	}
}

func TestTeamMemberToggle(t *testing.T) {
	e := newAccessEnv(t, nil)
	team := b3MakeTeam(t, e, "ops")
	one := fmt.Sprintf("/api/teams/%d/members/%d", team.ID, e.bobID)
	for range 2 { // idempotent
		got := b3Decode[b3Team](t, e.admin.do(e.h, "PUT", one, ""), 200)
		if !slices.Equal(got.MemberIDs, []int64{e.bobID}) {
			t.Fatalf("after add %v", got.MemberIDs)
		}
	}
	b3Expect(t, e.admin.do(e.h, "DELETE", one+"?expectUsername=robert", ""), 409, "renamed or replaced")
	b3Expect(t, e.admin.do(e.h, "DELETE", fmt.Sprintf("%s?expectName=dev", one), ""), 409, "renamed or replaced")
	for range 2 {
		got := b3Decode[b3Team](t, e.admin.do(e.h, "DELETE", one+"?expectUsername=bob&expectName=ops", ""), 200)
		if len(got.MemberIDs) != 0 {
			t.Fatalf("after remove %v", got.MemberIDs)
		}
	}
	b3Expect(t, e.admin.do(e.h, "PUT", fmt.Sprintf("/api/teams/%d/members/999", team.ID), ""), 404, "unknown user")
	b3Expect(t, e.admin.do(e.h, "PUT", fmt.Sprintf("/api/teams/999/members/%d", e.bobID), ""), 404, "unknown team")
	b3Expect(t, e.admin.do(e.h, "PUT", fmt.Sprintf("/api/teams/%d/members/x", team.ID), ""), 404, "unknown user")
}
