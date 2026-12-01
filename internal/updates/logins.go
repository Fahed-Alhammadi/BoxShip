package updates

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/fahed-alhammadi/boxship/internal/stacks"
	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// ErrSharedLoginNeeded is returned by a LoginsFunc (with a nil login) when
// the registry has a saved login that is not shared and the check is for
// an agent host (owner decision 5): the check goes anonymous, and a
// refusal is reported as "needs a shared login".
var ErrSharedLoginNeeded = errors.New("the saved login is not shared")

// hubEngineKey is the server address the engine knows Docker Hub logins
// by.
const hubEngineKey = "https://index.docker.io/v1/"

// encodeRegistryAuth is the X-Registry-Auth value of a login for registry
// (base64url JSON, like docker's registry.EncodeAuthConfig). It is sent to
// one engine for one call and never logged.
func encodeRegistryAuth(registry string, a *stacks.Auth) (string, error) {
	if a == nil || a.Username == "" {
		return "", nil
	}
	addr := registry
	if registry == validate.DockerHubAddress {
		addr = hubEngineKey
	}
	b, err := json.Marshal(struct {
		Username      string `json:"username"`
		Password      string `json:"password"`
		ServerAddress string `json:"serveraddress"`
	}{a.Username, a.Password, addr})
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}
