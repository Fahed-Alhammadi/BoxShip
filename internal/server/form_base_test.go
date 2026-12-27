package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// wantChanged checks the 409 of a save whose stored values changed.
func wantChanged(t *testing.T, rec *httptest.ResponseRecorder, fields ...string) {
	t.Helper()
	var got struct {
		Error, Code string
		Fields      []string
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 409 || got.Error != changedMeanwhileMessage || got.Code != "changed-meanwhile" || !slices.Equal(got.Fields, fields) {
		t.Fatalf("%d %s, want 409 changed-meanwhile %v", rec.Code, rec.Body, fields)
	}
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, code int) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("%d %s, want %d", rec.Code, rec.Body, code)
	}
}

func TestServerSettingsBase(t *testing.T) {
	e := newEnv(t, nil)
	put := func(body string) *httptest.ResponseRecorder {
		return do(e.h, "PUT", "/api/settings/server", body, map[string]string{csrfHeader: e.csrf}, e.cookie)
	}
	values := func() string {
		var got struct{ Values json.RawMessage }
		_ = json.Unmarshal(e.req("GET", "/api/settings/server").Body.Bytes(), &got)
		return string(got.Values)
	}
	first := values() // what both administrators see
	wantCode(t, put(`{"sessionTtlHours":2,"logLevel":"warn"}`), 200)

	// Two fields changed; only those this save would replace count.
	wantChanged(t, put(`{"sessionTtlHours":3,"base":`+first+`}`), "sessionTtlHours")
	wantChanged(t, put(`{"sessionTtlHours":3,"logLevel":"error","uploadLimitMb":5,"base":`+first+`}`), "logLevel", "sessionTtlHours")
	// A whole form would silently put the other change back.
	wantChanged(t, put(strings.TrimSuffix(first, "}")+`,"base":`+first+`}`), "logLevel", "sessionTtlHours")
	if v := values(); !strings.Contains(v, `"sessionTtlHours":2,`) || !strings.Contains(v, `"uploadLimitMb":2048`) {
		t.Fatalf("a refused save changed something: %s", v)
	}
	// Other fields, or the same new value, are no conflict.
	wantCode(t, put(`{"uploadLimitMb":4096,"sessionTtlHours":2,"base":`+first+`}`), 200)
	// A base may hold only the changed fields, and names unknown here.
	wantChanged(t, put(`{"logLevel":"info","base":{"logLevel":"debug","somethingNew":1}}`), "logLevel")
	wantCode(t, put(`{"logLevel":"info","base":{"logLevel":"warn","somethingNew":1}}`), 200)
	// Without a base the last save wins, as before.
	wantCode(t, put(`{"sessionTtlHours":4}`), 200)
	wantCode(t, put(`{"sessionTtlHours":5,"base":null}`), 200)
	// The checks of the body stay.
	wantCode(t, put(`{"nope":1}`), 400)
	wantCode(t, put(`{"sessionTtlHours":5}{}`), 400)
	wantCode(t, put(``), 400)
}

// Saves at the very same moment: exactly one wins.
func TestServerSettingsBaseConcurrent(t *testing.T) {
	e := newEnv(t, nil)
	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			body := fmt.Sprintf(`{"sessionTtlHours":%d,"base":{"sessionTtlHours":168}}`, i+1)
			codes[i] = do(e.h, "PUT", "/api/settings/server", body, map[string]string{csrfHeader: e.csrf}, e.cookie).Code
		})
	}
	wg.Wait()
	won := 0
	for _, c := range codes {
		if c == 200 {
			won++
		} else if c != 409 {
			t.Fatalf("codes %v", codes)
		}
	}
	if won != 1 {
		t.Fatalf("%d saves won: %v", won, codes)
	}
}

func TestEmailSettingsBase(t *testing.T) {
	e := newEmailEnv(t, nil)
	e.enable(t, "")
	put := func(body string) *httptest.ResponseRecorder {
		return e.admin.do(e.h, "PUT", "/api/settings/email", body)
	}
	get := func() string {
		return strings.TrimSpace(e.admin.do(e.h, "GET", "/api/settings/email", "").Body.String())
	}
	first := get()
	if strings.Contains(first, "relay-secret-1") || strings.Contains(first, `"passwordVersion":""`) {
		t.Fatalf("GET %s", first)
	}
	// Nothing changed: the whole GET answer works as a base.
	wantCode(t, put(`{"fromName":"Ship","base":`+first+`}`), 200)
	wantChanged(t, put(`{"fromName":"Other","base":`+first+`}`), "fromName")
	wantCode(t, put(`{"hostOfflineMinutes":9,"base":`+first+`}`), 200)

	// The password: only a save that brings one compares it.
	wantCode(t, put(`{"password":"relay-secret-2"}`), 200)
	rec := put(`{"password":"relay-secret-3","base":` + first + `}`)
	wantChanged(t, rec, "password")
	if strings.Contains(rec.Body.String(), "relay-secret") {
		t.Fatalf("a password in the answer: %s", rec.Body)
	}
	wantChanged(t, put(`{"password":"","base":`+first+`}`), "password")
	wantCode(t, put(`{"hostOfflineMinutes":10,"base":{"hostOfflineMinutes":9}}`), 200)

	// Another server meanwhile: a password typed for the old one is not
	// saved for it, and the answer is the conflict, not "type it again".
	second := get()
	wantCode(t, put(`{"host":"mail.example.net","password":"relay-secret-4"}`), 200)
	wantChanged(t, put(`{"password":"relay-secret-5","base":`+second+`}`), "host", "password")
	wantChanged(t, put(`{"host":"smtp.example.org","base":`+second+`}`), "host")
	wantCode(t, put(`{"password":"relay-secret-5","base":`+get()+`}`), 200)
}

func TestUserBase(t *testing.T) {
	e := newAccessEnv(t, nil)
	path := fmt.Sprintf("/api/users/%d", e.bobID)
	patch := func(body string) *httptest.ResponseRecorder { return e.admin.do(e.h, "PATCH", path, body) }
	first := strings.TrimSpace(e.admin.do(e.h, "GET", path, "").Body.String())

	wantCode(t, patch(`{"firstName":"Bob","base":`+first+`}`), 200)
	wantChanged(t, patch(`{"firstName":"Rob","lastName":"B","base":`+first+`}`), "firstName")
	wantCode(t, patch(`{"lastName":"B","base":`+first+`}`), 200)
	wantCode(t, patch(`{"isAdmin":true}`), 200)
	wantCode(t, patch(`{"username":"robert"}`), 200)
	wantChanged(t, patch(`{"username":"bobby","base":`+first+`}`), "username")
	wantCode(t, patch(`{"firstName":"Rob"}`), 200)

	// The own profile, changed by an administrator meanwhile.
	wantChanged(t, e.bob.do(e.h, "PATCH", "/api/account/profile", `{"firstName":"Me","base":{"firstName":"Bob"}}`), "firstName")
	wantCode(t, e.bob.do(e.h, "PATCH", "/api/account/profile", `{"firstName":"Me","base":{"firstName":"Rob"}}`), 200)
}

func TestRegistryBase(t *testing.T) {
	e := b3NewEnv(t, nil)
	reg := e.b3Add(t, "Work", "v2", "registry.example.com", "ci", false)
	path := fmt.Sprintf("/api/registries/%d", reg.ID)
	raw, _ := json.Marshal(reg)
	first := string(raw)
	patch := func(body string) *httptest.ResponseRecorder { return e.adminDo(t, "PATCH", path, body) }

	wantCode(t, patch(`{"name":"Work 2","base":`+first+`}`), 200)
	wantChanged(t, patch(`{"name":"Work 3","base":`+first+`}`), "name")
	wantCode(t, patch(`{"shared":true,"base":`+first+`}`), 200)
	wantCode(t, patch(`{"password":"new-one-1","base":`+first+`}`), 200)
	wantChanged(t, patch(`{"password":"new-one-2","base":`+first+`}`), "password")
	wantCode(t, patch(`{"username":"bot","password":"new-one-3"}`), 200)
	wantChanged(t, patch(`{"password":"new-one-4","base":`+first+`}`), "password", "username")
	wantCode(t, patch(`{"password":"new-one-4"}`), 200)
}
