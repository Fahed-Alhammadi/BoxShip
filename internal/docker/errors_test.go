package docker

import (
	"errors"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
)

func TestMapErrKinds(t *testing.T) {
	cases := []struct {
		in   error
		kind error
		msg  string
	}{
		{cerrdefs.ErrNotFound.WithMessage("No such container: abc"), ErrNotFound, "No such container: abc"},
		{cerrdefs.ErrConflict.WithMessage(`Conflict. The container name "/web" is already in use`), ErrConflict, `Conflict. The container name "/web" is already in use`},
		{cerrdefs.ErrAlreadyExists.WithMessage("network with name x already exists"), ErrConflict, "network with name x already exists"},
		{cerrdefs.ErrInvalidArgument.WithMessage("invalid reference format"), ErrInvalid, "invalid reference format"},
	}
	for _, c := range cases {
		got := mapErr(c.in)
		if !errors.Is(got, c.kind) {
			t.Errorf("%v: kind %v, want %v", c.in, got, c.kind)
		}
		if got.Error() != c.msg {
			t.Errorf("message %q, want %q", got.Error(), c.msg)
		}
	}
	if mapErr(nil) != nil {
		t.Error("nil not preserved")
	}
	other := errors.New("boom")
	if got := mapErr(other); got != other {
		t.Errorf("unknown error changed: %v", got)
	}
	for _, k := range []error{ErrNotFound, ErrConflict, ErrInvalid} {
		if e := NewError(k, "x"); !errors.Is(e, k) || e.Error() != "x" {
			t.Errorf("NewError(%v) = %v", k, e)
		}
	}
}
