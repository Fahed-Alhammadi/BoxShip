package agent

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// StateFile holds the enrolment state in the data folder.
const StateFile = "agent.json"

// State is what the agent remembers about its enrolment
// (<data>/agent.json, mode 0600). TokenHash is the SHA-256 of the join
// token it enrolled with, so a new token in .env can be told from the old
// one without keeping the token itself. PublicKey is the enrolled key.
type State struct {
	HostID     string    `json:"hostId"`
	TokenHash  []byte    `json:"tokenHash"`
	PublicKey  []byte    `json:"publicKey"`
	EnrolledAt time.Time `json:"enrolledAt"`
}

// LoadState reads the state; (nil, nil) when the agent never enrolled.
func LoadState(dataDir string) (*State, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, StateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", StateFile, err)
	}
	return &s, nil
}

// SaveState writes the state atomically with mode 0600.
func SaveState(dataDir string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dataDir, StateFile), append(b, '\n'), 0o600)
}

// TokenHash is the SHA-256 of a join token.
func TokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Decision is how the agent authenticates on its next connect.
type Decision int

const (
	// UseKey: authenticate with the enrolled key, no token in the hello.
	UseKey Decision = iota
	// Enrol: send the join token with a new key (first connect or re-pair).
	Enrol
)

// ErrNotEnrolled: no state and no join token.
var ErrNotEnrolled = errors.New("this agent is not enrolled yet: set BOXSHIP_JOIN_TOKEN to the join token from Hosts → Add host in BoxShip")

// Decide picks the authentication for the token in env and the saved
// state: no token, or the token the agent already enrolled with, means
// key auth; any other token means a new enrolment with a new key (a new
// token in .env after Re-pair).
func Decide(envToken string, st *State) (Decision, error) {
	switch {
	case st == nil && envToken == "":
		return 0, ErrNotEnrolled
	case st == nil:
		return Enrol, nil
	case envToken == "":
		return UseKey, nil
	case subtle.ConstantTimeCompare(TokenHash(envToken), st.TokenHash) == 1:
		return UseKey, nil
	}
	return Enrol, nil
}

// credentials is the key (and token) for one connect attempt.
type credentials struct {
	key       ed25519.PrivateKey
	joinToken string // "" = key auth
}

// loadCredentials returns the key to connect with. For an enrolment it is
// the pending key (created once, reused on retries); for key auth it is
// the enrolled key. A pending key that matches the state (a crash between
// saving the state and promoting the key) is promoted first.
func loadCredentials(dataDir, envToken string, st *State) (credentials, error) {
	d, err := Decide(envToken, st)
	if err != nil {
		return credentials{}, err
	}
	if d == Enrol {
		k, err := loadOrCreateKeyFile(filepath.Join(dataDir, pendingKeyFile))
		if err != nil {
			return credentials{}, err
		}
		return credentials{key: k, joinToken: envToken}, nil
	}
	keyPath := filepath.Join(dataDir, KeyFile)
	k, err := loadKey(keyPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return credentials{}, err
	}
	if k != nil && bytes.Equal(k.Public().(ed25519.PublicKey), st.PublicKey) {
		return credentials{key: k}, nil
	}
	pending := filepath.Join(dataDir, pendingKeyFile)
	if pk, perr := loadKey(pending); perr == nil && bytes.Equal(pk.Public().(ed25519.PublicKey), st.PublicKey) {
		if err := os.Rename(pending, keyPath); err != nil {
			return credentials{}, fmt.Errorf("promote agent key: %w", err)
		}
		return credentials{key: pk}, nil
	}
	return credentials{}, fmt.Errorf("the agent key in %s is missing or does not match the enrolment: issue a new join token (Re-pair) and set it in BOXSHIP_JOIN_TOKEN", dataDir)
}

// commitEnrolment records a successful enrolment: the state (with the new
// public key) first, then the pending key becomes the key.
func commitEnrolment(dataDir string, c credentials, hostID string, now time.Time) (*State, error) {
	st := State{
		HostID:     hostID,
		TokenHash:  TokenHash(c.joinToken),
		PublicKey:  c.key.Public().(ed25519.PublicKey),
		EnrolledAt: now.UTC(),
	}
	if err := SaveState(dataDir, st); err != nil {
		return nil, fmt.Errorf("save enrolment state: %w", err)
	}
	if err := os.Rename(filepath.Join(dataDir, pendingKeyFile), filepath.Join(dataDir, KeyFile)); err != nil {
		return nil, fmt.Errorf("promote agent key: %w", err)
	}
	return &st, nil
}
