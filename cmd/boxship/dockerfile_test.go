package main

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestDockerfileLabels: every build of the runtime image carries the
// version and title labels (Milestone 6: the self-update check reads the
// version label; the updater helper checks the title and source).
func TestDockerfileLabels(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	i := strings.LastIndex(text, "\nFROM ")
	if i < 0 {
		t.Fatal("no FROM")
	}
	runtime := text[i:] // the last (runtime) stage
	joined := strings.ReplaceAll(runtime, "\\\n", " ")
	for _, re := range []string{
		`(?m)^ARG VERSION=dev$`,
		`LABEL [^\n]*org\.opencontainers\.image\.title="BoxShip"`,
		`LABEL [^\n]*org\.opencontainers\.image\.version=\$VERSION`,
		`LABEL [^\n]*org\.opencontainers\.image\.source="https://github\.com/Fahed-Alhammadi/BoxShip"`,
	} {
		if !regexp.MustCompile(re).MatchString(joined) {
			t.Errorf("runtime stage lacks %s", re)
		}
	}
	// The ARG must come before the LABEL that uses it.
	if strings.Index(runtime, "ARG VERSION") > strings.Index(runtime, "org.opencontainers.image.version") {
		t.Error("ARG VERSION after its use")
	}
}

func TestRunSelfUpdateHidden(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"self-update"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d", code)
	}
	errb.Reset()
	run([]string{"nope"}, &out, &errb)
	if strings.Contains(errb.String(), "self-update") {
		t.Fatalf("self-update in the usage text: %s", errb.String())
	}
}
