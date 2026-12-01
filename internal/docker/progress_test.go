package docker_test

import (
	"strings"
	"testing"

	"github.com/fahed-alhammadi/boxship/internal/docker"
)

func TestDecodeProgress(t *testing.T) {
	in := strings.Join([]string{
		`{"status":"Pulling from library/busybox","id":"latest"}`,
		`{"status":"Downloading","progressDetail":{"current":10,"total":100},"id":"abc"}`,
		`{"stream":"Step 1/2 : FROM busybox\n"}`,
		`{"aux":{"ID":"sha256:feed"}}`,
		`{"errorDetail":{"message":"boom"},"error":"boom"}`,
		`{"error":"legacy only"}`,
	}, "\n")
	var got []docker.Progress
	for p, err := range docker.DecodeProgress(strings.NewReader(in)) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, p)
	}
	if len(got) != 6 {
		t.Fatalf("got %d messages", len(got))
	}
	if got[0].Status != "Pulling from library/busybox" || got[0].ID != "latest" {
		t.Errorf("status: %+v", got[0])
	}
	if got[1].Current != 10 || got[1].Total != 100 || got[1].ID != "abc" {
		t.Errorf("progress: %+v", got[1])
	}
	if got[2].Stream != "Step 1/2 : FROM busybox\n" {
		t.Errorf("stream: %+v", got[2])
	}
	if got[3].AuxImageID() != "sha256:feed" {
		t.Errorf("aux: %+v", got[3])
	}
	if got[4].Error != "boom" || got[5].Error != "legacy only" {
		t.Errorf("errors: %+v %+v", got[4], got[5])
	}
	if got[0].AuxImageID() != "" {
		t.Error("aux id on a status line")
	}
}

func TestDecodeProgressMalformed(t *testing.T) {
	n, errs := 0, 0
	for _, err := range docker.DecodeProgress(strings.NewReader(`{"status":"ok"}` + "\n{not json\n" + `{"status":"never"}`)) {
		if err != nil {
			errs++
			continue
		}
		n++
	}
	if n != 1 || errs != 1 {
		t.Fatalf("messages %d, errors %d", n, errs)
	}
}

func TestLoadedImage(t *testing.T) {
	cases := []struct{ in, tag, id string }{
		{"Loaded image: busybox:latest\n", "busybox:latest", ""},
		{"Loaded image ID: sha256:abc\n", "", "sha256:abc"},
		{"something else", "", ""},
	}
	for _, c := range cases {
		if tag, id := docker.LoadedImage(c.in); tag != c.tag || id != c.id {
			t.Errorf("%q: %q %q", c.in, tag, id)
		}
	}
}
