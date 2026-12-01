package docker_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

// Every method of Unavailable(err) must return err as its last result, so a
// host whose client could not be built fails cleanly whatever is called.
// The check uses reflection, so methods added later are covered too.
func TestUnavailableEveryMethodReturnsErr(t *testing.T) {
	want := errors.New("no client")
	api := docker.Unavailable(want)
	v := reflect.ValueOf(api)
	typ := reflect.TypeFor[docker.API]()
	if typ.NumMethod() == 0 {
		t.Fatal("API has no methods")
	}
	for i := range typ.NumMethod() {
		m := typ.Method(i)
		fn := v.MethodByName(m.Name)
		args := make([]reflect.Value, fn.Type().NumIn())
		for j := range args {
			args[j] = reflect.Zero(fn.Type().In(j))
		}
		out := fn.Call(args)
		if len(out) == 0 {
			t.Errorf("%s returns nothing", m.Name)
			continue
		}
		last := out[len(out)-1]
		// Methods returning a channel of errors (streams) are checked by
		// receiving from it.
		if last.Kind() == reflect.Chan {
			if last.IsNil() {
				t.Errorf("%s: nil error channel", m.Name)
				continue
			}
			chosen, got, ok := reflect.Select([]reflect.SelectCase{
				{Dir: reflect.SelectRecv, Chan: last},
				{Dir: reflect.SelectRecv, Chan: reflect.ValueOf(time.After(time.Second))},
			})
			if chosen != 0 || !ok || got.Interface() != want {
				t.Errorf("%s: error channel did not deliver the error", m.Name)
			}
			continue
		}
		if err, _ := last.Interface().(error); err != want {
			t.Errorf("%s returned %v, want %v", m.Name, last.Interface(), want)
		}
	}
}
