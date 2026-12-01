package docker

import (
	"errors"

	cerrdefs "github.com/containerd/errdefs"
)

// Error kinds returned by every API implementation. Test with errors.Is; the
// error text is the engine's own message, so handlers can show it as is.
var (
	// ErrNotFound: the object (container, image, network, volume…) does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict: the request conflicts with the object's state (name in use,
	// image in use, container running…).
	ErrConflict = errors.New("conflict")
	// ErrInvalid: the engine rejected a parameter.
	ErrInvalid = errors.New("invalid")
)

// kindError carries one of the kinds above with the engine's message.
type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string { return e.msg }
func (e *kindError) Unwrap() error { return e.kind }

// NewError returns an error of the given kind (ErrNotFound, ErrConflict or
// ErrInvalid) whose text is msg. Fakes use it to mimic engine errors.
func NewError(kind error, msg string) error { return &kindError{kind: kind, msg: msg} }

// mapErr classifies an SDK error into the kinds above, keeping its text.
// Errors of no known kind are returned unchanged.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case cerrdefs.IsNotFound(err):
		return &kindError{kind: ErrNotFound, msg: err.Error()}
	case cerrdefs.IsConflict(err), cerrdefs.IsAlreadyExists(err):
		return &kindError{kind: ErrConflict, msg: err.Error()}
	case cerrdefs.IsInvalidArgument(err):
		return &kindError{kind: ErrInvalid, msg: err.Error()}
	}
	return err
}
