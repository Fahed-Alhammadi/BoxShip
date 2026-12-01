package stacks

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestUnsupportedRunner(t *testing.T) {
	ctx := context.Background()
	r := Unsupported("add the stacks mount")
	info, err := r.Info(ctx)
	if err != nil || info.Enabled || info.Reason != "add the stacks mount" {
		t.Fatalf("info %+v %v", info, err)
	}
	called := false
	out := LineWriterFunc(func(Line) error { called = true; return nil })
	errs := []error{
		r.Deploy(ctx, "web", DeployRequest{}, out),
		r.Act(ctx, "web", ActRequest{Action: ActStop}, out),
	}
	_, rmErr := r.RemoveFiles(ctx, "web")
	errs = append(errs, rmErr)
	for i, err := range errs {
		var ue *UnsupportedError
		if !errors.As(err, &ue) || err.Error() != "add the stacks mount" || !errors.Is(err, ErrUnavailable) || !IsUnavailable(err) {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if called {
		t.Error("an unsupported runner wrote output")
	}
	if info, _ := Unsupported("").Info(ctx); info.Reason == "" {
		t.Error("empty reason")
	}
	if !IsUnavailable(fmt.Errorf("wrapped: %w", ErrNotSupported)) || IsUnavailable(ErrBusy) || IsUnavailable(nil) {
		t.Error("IsUnavailable")
	}
}

func TestLineRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	flushes := 0
	w := NDJSONWriter(&buf, func() { flushes++ })
	long := strings.Repeat("é", MaxLineText) // 2 bytes each: cut on a rune boundary
	for _, l := range []Line{Output("pulling <web> & \"db\""), Output(long), Output(""), {Type: LineDone, Kept: []string{"data"}}} {
		if err := w.WriteLine(l); err != nil {
			t.Fatal(err)
		}
	}
	if flushes != 4 || strings.Count(buf.String(), "\n") != 4 {
		t.Fatalf("flushes %d, stream %q", flushes, buf.String())
	}
	if strings.Contains(buf.String(), "\\u003c") || !strings.Contains(buf.String(), "<web>") {
		t.Error("HTML escaping in NDJSON")
	}
	var got []Line
	final, err := ReadLines(strings.NewReader(buf.String()+`{"type":"output","text":"after the end"}`+"\n"),
		LineWriterFunc(func(l Line) error { got = append(got, l); return nil }))
	if err != nil || final.Type != LineDone || len(final.Kept) != 1 || final.Kept[0] != "data" {
		t.Fatalf("final %+v %v", final, err)
	}
	if len(got) != 3 || got[0].Text != `pulling <web> & "db"` || got[2].Text != "" {
		t.Fatalf("lines %+v", got)
	}
	if len(got[1].Text) > MaxLineText || !utf8.ValidString(got[1].Text) || len(got[1].Text) < MaxLineText-1 {
		t.Fatalf("long line %d bytes, valid %t", len(got[1].Text), utf8.ValidString(got[1].Text))
	}

	// An error line becomes the error; a missing final line is reported.
	final, err = ReadLines(strings.NewReader(`{"type":"output","text":"x"}`+"\n"+`{"type":"error","message":"exit status 1: no such image"}`+"\n"), Discard)
	if err == nil || err.Error() != "exit status 1: no such image" || final.Type != LineError {
		t.Fatalf("error line: %+v %v", final, err)
	}
	if _, err := ReadLines(strings.NewReader(`{"type":"output","text":"x"}`+"\n"), Discard); !errors.Is(err, ErrNoFinalLine) {
		t.Fatalf("no final line: %v", err)
	}
	for _, bad := range []string{"not json\n", `{"type":"weird"}` + "\n", strings.Repeat("a", maxNDJSONLine+10) + "\n"} {
		if _, err := ReadLines(strings.NewReader(bad), Discard); err == nil || errors.Is(err, ErrNoFinalLine) {
			t.Errorf("%.20q: %v", bad, err)
		}
	}
	// A writer error stops reading.
	boom := errors.New("browser gone")
	if _, err := ReadLines(strings.NewReader(`{"type":"output","text":"x"}`+"\n"), LineWriterFunc(func(Line) error { return boom })); !errors.Is(err, boom) {
		t.Fatalf("writer error: %v", err)
	}
	if l := Finish(nil); l.Type != LineDone || l.Message != "" {
		t.Errorf("Finish(nil) %+v", l)
	}
	if l := Finish(ErrBusy); l.Type != LineError || l.Message != ErrBusy.Error() {
		t.Errorf("Finish(err) %+v", l)
	}
}

func TestAuthNeverPrinted(t *testing.T) {
	const pw = "hunter2-very-secret"
	a := Auth{Username: "bot-user", Password: pw}
	req := DeployRequest{Compose: "services: {}", Env: "TOKEN=" + pw, Auths: map[string]Auth{"ghcr.io": a}, Pull: true, Timeout: time.Minute}
	var outputs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		outputs = append(outputs, fmt.Sprintf(verb, a), fmt.Sprintf(verb, req), fmt.Sprintf(verb, &req), fmt.Sprintf(verb, req.Auths))
	}
	outputs = append(outputs, a.String(), fmt.Sprint(a), fmt.Sprintln(req))
	var logBuf bytes.Buffer
	for _, h := range []slog.Handler{slog.NewTextHandler(&logBuf, nil), slog.NewJSONHandler(&logBuf, nil)} {
		l := slog.New(h)
		l.Info("deploy", "auth", a, "req", req, "auths", req.Auths, "ptr", &a)
	}
	outputs = append(outputs, logBuf.String())
	for _, o := range outputs {
		for _, secret := range []string{pw, hex.EncodeToString([]byte(pw)), "bot-user", "TOKEN="} {
			if strings.Contains(o, secret) {
				t.Errorf("output contains %q: %s", secret, o)
			}
		}
	}
	if !strings.Contains(fmt.Sprint(req), "ghcr.io") {
		t.Errorf("registry names should still be visible: %v", req)
	}
	// JSON (to the agent) carries the login.
	b, _ := json.Marshal(req)
	var back DeployRequest
	if err := json.Unmarshal(b, &back); err != nil || back.Auths["ghcr.io"].Password != pw || back.Timeout != time.Minute {
		t.Fatalf("json round trip %+v %v", back.Auths, err)
	}
}

func TestActionValid(t *testing.T) {
	for _, a := range []Action{ActStop, ActStart, ActRestart, ActDown} {
		if !a.Valid() {
			t.Errorf("%s invalid", a)
		}
	}
	for _, a := range []Action{"", "kill", "up", "STOP"} {
		if a.Valid() {
			t.Errorf("%q valid", a)
		}
	}
}

func TestContentHash(t *testing.T) {
	a, b := ContentHash("x", "y"), ContentHash("x", "y")
	if !bytes.Equal(a, b) || len(a) != 32 {
		t.Fatal("not stable")
	}
	// The separator keeps "ab"+"" and "a"+"b" apart.
	if bytes.Equal(ContentHash("ab", ""), ContentHash("a", "b")) {
		t.Fatal("ambiguous")
	}
}
