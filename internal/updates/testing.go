package updates

// Test hooks shared with other packages' tests (e2e). Nothing in the
// server uses them; they do not import "testing" so the binary stays free
// of it.

import "net/http"

// NewTestHub returns a Docker Hub client whose registry API is at
// registryURL and whose only accepted token endpoint is realmURL, sending
// its requests through transport: a fake Hub (internal/updates/hubtest)
// in tests. Everything else (HEAD only, realm and service checks, limits)
// is the production client's.
func NewTestHub(c HubConfig, registryURL, realmURL string, transport http.RoundTripper) *Hub {
	return newHub(c, registryURL, realmURL, transport)
}
