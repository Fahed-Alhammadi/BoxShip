// Package tunnel is the link between the BoxShip server and its agents.
//
// An agent dials the server's WebSocket endpoint (Path), proves who it is
// (a challenge signed with its Ed25519 key, plus a join token the first
// time), and then both sides run yamux over the WebSocket. Only the server
// opens streams; each starts with one line naming its Kind: "docker"
// streams are piped byte for byte to the agent host's Docker socket,
// "agent" streams carry the agent's small HTTP API. See the Milestone 3
// plan, "Tunnel protocol".
package tunnel

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Protocol is the tunnel protocol number. Agents and servers with different
// numbers refuse each other; bump it for any incompatible change.
const Protocol = 1

// Subprotocol is the WebSocket subprotocol both sides negotiate.
const Subprotocol = "boxship-agent.v1"

// Path is the server endpoint agents dial.
const Path = "/api/agent/connect"

// Kind names the service a stream is for (its first line).
type Kind string

// Stream kinds.
const (
	KindDocker Kind = "docker" // raw bytes to the agent host's Docker socket
	KindAgent  Kind = "agent"  // the agent's HTTP API (/agent/v1/…)
)

// CloseCode is a WebSocket close code with a meaning for agents.
type CloseCode int

// Close codes (plan "Tunnel protocol"). 1001 is the standard "going away"
// (server shutting down). The agent does not see 1001 as a code: the
// WebSocket library's NetConn reports it as a plain EOF, so the agent gets
// a CloseError with Code 0, which it retries with backoff like any broken
// connection (the same reaction 1001 calls for).
const (
	CloseGoingAway    CloseCode = 1001
	CloseReplaced     CloseCode = 4000 // a newer connection of the same host took over
	CloseRemoved      CloseCode = 4001 // the host was removed from BoxShip
	CloseRepaired     CloseCode = 4002 // a new join token was issued; the key is revoked
	CloseIncompatible CloseCode = 4003 // protocol or major version differs
	CloseAuthFailed   CloseCode = 4004 // join token or key not accepted
)

// Message types of the handshake (JSON text frames).
const (
	TypeChallenge = "challenge"
	TypeHello     = "hello"
	TypeWelcome   = "welcome"
	TypeRefused   = "refused"
)

// Challenge is the server's first message. Nonce is 32 random bytes
// (base64 in JSON).
type Challenge struct {
	Type     string `json:"type"`
	Nonce    []byte `json:"nonce"`
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}

// Hello is the agent's answer. Signature is Ed25519 over SignedPayload.
// JoinToken is sent only to enrol (first connect or re-pair).
type Hello struct {
	Type            string `json:"type"`
	Protocol        int    `json:"protocol"`
	Version         string `json:"version"`
	PublicKey       []byte `json:"publicKey"`
	Signature       []byte `json:"signature"`
	DialedHost      string `json:"dialedHost"`
	JoinToken       string `json:"joinToken,omitempty"`
	Hostname        string `json:"hostname"`
	SelfContainerID string `json:"selfContainerId"`
}

// Welcome accepts the agent. Warning is shown on the host card and logged
// by the agent (for example a version difference).
type Welcome struct {
	Type     string `json:"type"`
	HostID   string `json:"hostId"`
	HostName string `json:"hostName"`
	LogLevel string `json:"logLevel"`
	Warning  string `json:"warning,omitempty"`
}

// Refused rejects the agent; the socket is then closed with Code.
type Refused struct {
	Type    string    `json:"type"`
	Code    CloseCode `json:"code"`
	Message string    `json:"message"`
}

// RefusedError is a refused handshake: returned by AcceptAgent (server)
// and DialAgent (agent), and returned by an Authenticator to choose the
// code and message the agent sees.
type RefusedError struct {
	Code    CloseCode
	Message string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("agent refused (%d): %s", e.Code, e.Message)
}

// CloseError ends AgentSession.Serve: the session closed. Code is the
// WebSocket close code the server sent, or 0 when the connection broke or
// closed normally. A 1001 (CloseGoingAway, server shutdown) also arrives as
// 0: the WebSocket library's NetConn reports a 1000 or 1001 close as io.EOF
// without the code.
type CloseError struct {
	Code   CloseCode
	Reason string
	Err    error
}

func (e *CloseError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("tunnel closed (%d): %s", e.Code, e.Reason)
	}
	if e.Err != nil {
		return "tunnel closed: " + e.Err.Error()
	}
	return "tunnel closed"
}

func (e *CloseError) Unwrap() error { return e.Err }

// signPrefix separates this signature from any other use of the key.
const signPrefix = "boxship agent auth v1\x00"

// SignedPayload is what the agent signs: the prefix, the server's nonce,
// the agent's public key and the host name it dialled. Binding the host
// name stops a rogue server from relaying a challenge to a real one.
func SignedPayload(nonce []byte, pub ed25519.PublicKey, dialedHost string) []byte {
	b := make([]byte, 0, len(signPrefix)+len(nonce)+len(pub)+len(dialedHost))
	b = append(b, signPrefix...)
	b = append(b, nonce...)
	b = append(b, pub...)
	return append(b, dialedHost...)
}

// Validate checks the agent-supplied fields of a hello (not the signature).
func (h Hello) Validate() error {
	switch {
	case h.Type != TypeHello:
		return errors.New("expected a hello message")
	case !validate.AgentVersion(h.Version):
		return errors.New("invalid agent version")
	case len(h.PublicKey) != ed25519.PublicKeySize:
		return errors.New("invalid public key")
	case len(h.Signature) != ed25519.SignatureSize:
		return errors.New("invalid signature")
	case !validate.DialedHost(h.DialedHost):
		return errors.New("invalid dialed host")
	case h.JoinToken != "" && !validate.JoinToken(h.JoinToken):
		return errors.New("invalid join token")
	case h.Hostname != "" && !validate.AgentHostname(h.Hostname):
		return errors.New("invalid hostname")
	case !validate.SelfContainerID(h.SelfContainerID):
		return errors.New("invalid self container id")
	}
	return nil
}

// ErrIncompatible is wrapped by CheckCompat errors.
var ErrIncompatible = errors.New("incompatible agent")

// CheckCompat applies the version rule: the tunnel protocol numbers must be
// equal and, from 1.0 on, the major versions too (all 0.x share major 0),
// except that a 1.x server accepts 0.x agents with an "update the agent"
// warning, so they can be updated from the UI (Milestone 6, Decision 18).
// Any other difference connects with a warning; "dev" builds are
// compatible with everything, with a warning.
func CheckCompat(serverVersion, agentVersion string, agentProtocol int) (warning string, err error) {
	if agentProtocol != Protocol {
		return "", fmt.Errorf("%w: agent %s speaks tunnel protocol %d, server %s speaks %d: update the agent and the server to the same version",
			ErrIncompatible, agentVersion, agentProtocol, serverVersion, Protocol)
	}
	sv, av := strings.TrimPrefix(serverVersion, "v"), strings.TrimPrefix(agentVersion, "v")
	if sv == av {
		return "", nil
	}
	if sv == "dev" || av == "dev" {
		return fmt.Sprintf("agent %s / server %s: a development build is involved", agentVersion, serverVersion), nil
	}
	smaj, sNums, ok1 := parseVersion(sv)
	amaj, aNums, ok2 := parseVersion(av)
	if !ok1 || !ok2 {
		return fmt.Sprintf("agent %s / server %s: versions differ", agentVersion, serverVersion), nil
	}
	if smaj == 1 && amaj == 0 {
		// Decision 18: a 1.x server accepts 0.x agents (same tunnel
		// protocol) so they can be updated from the UI. Every other major
		// difference is refused. A later major must keep such a bridge for
		// the major before it.
		return fmt.Sprintf("agent %s: update the agent (Settings → BoxShip updates)", agentVersion), nil
	}
	if smaj != amaj {
		return "", fmt.Errorf("%w: agent %s / server %s: update the agent and the server to the same major version",
			ErrIncompatible, agentVersion, serverVersion)
	}
	switch compareNums(aNums, sNums) {
	case 1:
		return fmt.Sprintf("agent %s is newer than the server %s", agentVersion, serverVersion), nil
	case -1:
		return fmt.Sprintf("agent %s is older than the server %s", agentVersion, serverVersion), nil
	}
	return fmt.Sprintf("agent %s / server %s: versions differ", agentVersion, serverVersion), nil
}

// parseVersion reads "1.2.3[-pre]" into its major number and [major, minor, patch].
func parseVersion(v string) (major int, nums [3]int, ok bool) {
	core, _, _ := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return 0, nums, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, nums, false
		}
		nums[i] = n
	}
	return nums[0], nums, true
}

func compareNums(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] > b[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}
