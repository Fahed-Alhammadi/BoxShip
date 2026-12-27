package server

// Two people saving the same form. A save may carry "base": the values the
// form started from. When a stored value is no longer the one in base and
// the save would replace it, nothing is saved and the answer is 409 {error,
// code: "changed-meanwhile", fields}. Without base (an older open page, a
// script) the last save wins, as before.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
)

const (
	changedMeanwhileCode    = "changed-meanwhile"
	changedMeanwhileMessage = "someone else changed this since you opened it: nothing was saved. Look at the new values and save again"
)

// formBase is the "base" of a save, by JSON field name. Names the server
// does not compare are ignored, so an answer of GET can be sent as it is.
type formBase map[string]json.RawMessage

// changed lists the fields of stored that are not what the form started
// from and that saving next would replace, sorted. stored and next are
// structs of the same type. A field somebody else set to the very value
// being saved is no conflict, nor is one the save leaves alone.
func (b formBase) changed(stored, next any) ([]string, error) {
	if len(b) == 0 {
		return nil, nil
	}
	was, err := jsonFields(stored)
	if err != nil {
		return nil, err
	}
	will, err := jsonFields(next)
	if err != nil {
		return nil, err
	}
	var out []string
	for name, now := range was {
		if !reflect.DeepEqual(now, will[name]) && b.differs(name, now) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// differs reports whether base has name with another value than now (a
// value as encoding/json decodes it).
func (b formBase) differs(name string, now any) bool {
	raw, ok := b[name]
	if !ok {
		return false
	}
	var v any
	return json.Unmarshal(raw, &v) != nil || !reflect.DeepEqual(v, now)
}

// withPassword adds to fields what stands against saving a new password
// ("" clears it): another password was stored meanwhile, or the server or
// user name (account, by field name) it was typed for is another one now.
func (b formBase) withPassword(fields []string, password string, sealed []byte, account map[string]string) []string {
	for name, now := range account {
		if b.differs(name, now) && !slices.Contains(fields, name) {
			fields = append(fields, name)
		}
	}
	if (password != "" || len(sealed) > 0) && b.differs("passwordVersion", sealedVersion(sealed)) {
		fields = append(fields, "password")
	}
	slices.Sort(fields)
	return fields
}

// sealedVersion identifies a stored password ("" = none) by a hash of its
// ciphertext, which has a random nonce: it says nothing about the password,
// and the same one saved twice has two versions.
func sealedVersion(sealed []byte) string {
	if len(sealed) == 0 {
		return ""
	}
	sum := sha256.Sum256(sealed)
	return hex.EncodeToString(sum[:8])
}

func jsonFields(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out)
}

// refuseChanged writes the 409 when fields is not empty.
func refuseChanged(w http.ResponseWriter, fields []string) bool {
	if len(fields) == 0 {
		return false
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": changedMeanwhileMessage, "code": changedMeanwhileCode, "fields": fields,
	})
	return true
}

// checkBase is changed + refuseChanged; false when the answer is written.
func (s *server) checkBase(w http.ResponseWriter, b formBase, stored, next any) bool {
	fields, err := b.changed(stored, next)
	if err != nil {
		s.Logger.Error("compare a form with the stored values", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	return !refuseChanged(w, fields)
}
