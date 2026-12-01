package compose

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func validateOK(t *testing.T, compose, env string) Result {
	t.Helper()
	r := Validate(context.Background(), "web", "/opt/boxship/stacks/web", compose, env)
	if len(r.Errors) != 0 {
		t.Fatalf("errors: %+v", r.Errors)
	}
	return r
}

func codes(is []Issue) []string {
	var out []string
	for _, i := range is {
		out = append(out, i.Code)
	}
	return out
}

func TestValidateRealWorldSamples(t *testing.T) {
	samples := map[string]string{
		"anchors and merge keys": `
x-common: &common
  restart: unless-stopped
  environment:
    TZ: ${TZ:-UTC}
services:
  app:
    <<: *common
    image: ghcr.io/example/app:1.2
    ports: ["8080:80"]
    volumes:
      - ./data:/data
    depends_on: [db]
  db:
    <<: *common
    image: postgres:17
    volumes:
      - db:/var/lib/postgresql/data
volumes:
  db: {}
`,
		"profiles": `
services:
  web:
    image: nginx:1.27
  debug:
    image: busybox
    profiles: [debug]
`,
		"gpu reservations": `
services:
  ml:
    image: ollama/ollama
    deploy:
      resources:
        reservations:
          devices:
            - driver: nvidia
              count: all
              capabilities: [gpu]
`,
		"same-file extends and build": `
services:
  base:
    image: alpine:3
    environment: [A=1]
  worker:
    extends: base
    command: ["sleep", "1"]
  built:
    build:
      context: .
      dockerfile_inline: |
        FROM alpine:3
`,
	}
	for name, c := range samples {
		t.Run(name, func(t *testing.T) {
			r := validateOK(t, c, "TZ=Europe/Paris\n")
			if len(r.Services) == 0 {
				t.Fatal("no services")
			}
		})
	}
	r := validateOK(t, samples["anchors and merge keys"], "")
	if !slices.Equal(r.Services, []string{"app", "db"}) || !slices.Equal(r.Images, []string{"ghcr.io/example/app:1.2", "postgres:17"}) {
		t.Fatalf("services %v images %v", r.Services, r.Images)
	}
	if r := validateOK(t, samples["profiles"], ""); !slices.Equal(r.Services, []string{"debug", "web"}) {
		t.Fatalf("profile services: %v", r.Services)
	}
}

func TestValidateSchemaErrorLine(t *testing.T) {
	c := "services:\n  web:\n    image: nginx\n    restart: always\n    portz:\n      - 80\n"
	r := Validate(context.Background(), "web", "", c, "")
	if len(r.Errors) != 1 || r.Errors[0].Line != 5 || !strings.Contains(r.Errors[0].Message, "portz") {
		t.Fatalf("errors %+v", r.Errors)
	}
	c = "services:\n  web:\n    image: nginx\n    ports: 80\n"
	r = Validate(context.Background(), "web", "", c, "")
	if len(r.Errors) != 1 || r.Errors[0].Line != 4 {
		t.Fatalf("type error %+v", r.Errors)
	}
	r = Validate(context.Background(), "web", "", "services:\n  web:\n    image: [unclosed\n", "")
	if len(r.Errors) != 1 || r.Errors[0].Line == 0 {
		t.Fatalf("syntax error %+v", r.Errors)
	}
	r = Validate(context.Background(), "web", "", "services: {}\n---\nservices: {}\n", "")
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Message, "one YAML document") {
		t.Fatalf("multi doc %+v", r.Errors)
	}
	r = Validate(context.Background(), "web", "", "- a\n", "")
	if len(r.Errors) != 1 {
		t.Fatalf("sequence top %+v", r.Errors)
	}
	r = Validate(context.Background(), "web", "", "services:\n  web:\n    image: x\n", "A=\"open\n")
	if len(r.Errors) != 1 || r.Errors[0].Code != CodeEnv {
		t.Fatalf("env error %+v", r.Errors)
	}
}

// canary is a file on the server that a compose file must never make the
// validator read.
func canary(t *testing.T) (path, marker string) {
	t.Helper()
	marker = "CANARY-" + strings.Repeat("7", 12)
	path = filepath.Join(t.TempDir(), "canary.yaml")
	body := "services:\n  leak:\n    image: " + strings.ToLower(marker) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return path, marker
}

func checkNotRead(t *testing.T, path, marker string, r Result) {
	t.Helper()
	all := strings.Join(r.Images, ",") + strings.Join(r.Services, ",")
	for _, is := range append(r.Errors, r.Warnings...) {
		all += is.Message
	}
	if strings.Contains(strings.ToLower(all), strings.ToLower(marker)) {
		t.Fatalf("the canary's content reached the result: %s", all)
	}
	if n := refusedLoads.Load(); n != 0 {
		t.Fatalf("compose-go tried to load %d file(s)", n)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if at := accessTime(fi); !at.IsZero() && at.After(time.Now().Add(-30*time.Minute)) {
		t.Fatalf("canary read at %v", at)
	}
}

func TestValidateRefusesFileReferences(t *testing.T) {
	path, marker := canary(t)
	refusedLoads.Store(0)
	for name, c := range map[string]string{
		"include":        "include:\n  - " + path + "\nservices:\n  web:\n    image: nginx\n",
		"include long":   "include:\n  - path: " + path + "\nservices:\n  web:\n    image: nginx\n",
		"extends.file":   "services:\n  web:\n    extends:\n      file: " + path + "\n      service: leak\n",
		"extends in job": "services:\n  web:\n    image: nginx\njobs:\n  j:\n    extends: {file: " + path + ", service: leak}\n",
		"anchored":       "x: &ext {file: " + path + ", service: leak}\nservices:\n  web:\n    extends: *ext\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := Validate(context.Background(), "web", filepath.Dir(path), c, "")
			if len(r.Errors) == 0 {
				t.Fatalf("accepted: %+v", r)
			}
			if r.Errors[0].Line == 0 {
				t.Errorf("no line: %+v", r.Errors)
			}
			checkNotRead(t, path, marker, r)
		})
	}
	// env_file, label_file and configs/secrets files are the host's: no
	// error, not read on the server.
	c := "services:\n  web:\n    image: nginx\n    env_file: " + path + "\n    label_file: " + path +
		"\n    secrets: [s]\nsecrets:\n  s:\n    file: " + path + "\nconfigs:\n  c:\n    file: " + path + "\n"
	r := Validate(context.Background(), "web", filepath.Dir(path), c, "")
	if len(r.Errors) != 0 {
		t.Fatalf("errors: %+v", r.Errors)
	}
	checkNotRead(t, path, marker, r)
}

func TestValidateUsesOnlyTheStackEnv(t *testing.T) {
	t.Setenv("BOXSHIP_ADMIN_PASSWORD", "server-secret-value")
	t.Setenv("HOME_TAG", "from-server")
	c := "services:\n  web:\n    image: nginx:${HOME_TAG:-1.27}\n    environment:\n      PW: ${BOXSHIP_ADMIN_PASSWORD}\n      ONE: ${ONE}\n      TAG: $TAG\n"
	r := validateOK(t, c, "ONE=1\n")
	if !slices.Equal(r.Images, []string{"nginx:1.27"}) {
		t.Fatalf("images %v (server env used?)", r.Images)
	}
	var missing []string
	for _, w := range r.Warnings {
		if w.Code == CodeMissingVar {
			missing = append(missing, w.Message)
			if w.Line == 0 {
				t.Errorf("no line: %+v", w)
			}
		}
	}
	if len(missing) != 2 || !strings.Contains(missing[0], "BOXSHIP_ADMIN_PASSWORD") || !strings.Contains(missing[1], "TAG") {
		t.Fatalf("missing-variable warnings: %v", missing)
	}
	// .env values win.
	r = validateOK(t, "services:\n  web:\n    image: nginx:${V}\n", "V=2\n")
	if !slices.Equal(r.Images, []string{"nginx:2"}) {
		t.Fatalf("images %v", r.Images)
	}
	// Required variable without a value is an error.
	r = Validate(context.Background(), "web", "", "services:\n  web:\n    image: nginx:${V:?set V}\n", "")
	if len(r.Errors) == 0 {
		t.Fatal("required variable accepted")
	}
}

func TestValidateAliasBomb(t *testing.T) {
	var b strings.Builder
	b.WriteString("x-a: &a [\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\"]\n")
	prev := "a"
	for _, n := range []string{"b", "c", "d", "e", "f", "g", "h", "i"} {
		b.WriteString("x-" + n + ": &" + n + " [")
		for i := range 9 {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString("*" + prev)
		}
		b.WriteString("]\n")
		prev = n
	}
	b.WriteString("services:\n  web:\n    image: nginx\n")
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	r := Validate(context.Background(), "web", "", b.String(), "")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
	runtime.ReadMemStats(&after)
	if len(r.Errors) == 0 {
		t.Fatal("alias bomb accepted")
	}
	if grown := after.TotalAlloc - before.TotalAlloc; grown > 256<<20 {
		t.Fatalf("allocated %d MiB", grown>>20)
	}
}

func TestValidateSizeCap(t *testing.T) {
	r := Validate(context.Background(), "web", "", strings.Repeat("#", MaxInput+1), "")
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Message, "larger") {
		t.Fatalf("%+v", r.Errors)
	}
}

func TestValidateConcurrencyCap(t *testing.T) {
	for range maxConcurrent {
		sem <- struct{}{}
	}
	done := make(chan Result, 1)
	go func() { done <- Validate(context.Background(), "web", "", "services:\n  web:\n    image: nginx\n", "") }()
	select {
	case <-done:
		t.Fatal("a fifth validation did not wait")
	case <-time.After(100 * time.Millisecond):
	}
	<-sem
	select {
	case r := <-done:
		if len(r.Errors) != 0 {
			t.Fatal(r.Errors)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiting validation never ran")
	}
	for range maxConcurrent - 1 {
		<-sem
	}
	// A cancelled context gives up while waiting.
	for range maxConcurrent {
		sem <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := Validate(ctx, "web", "", "services: {}\n", "")
	for range maxConcurrent {
		<-sem
	}
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Message, "cancelled") {
		t.Fatalf("%+v", r.Errors)
	}
}

func TestLintCodes(t *testing.T) {
	c := `name: other
services:
  app:
    image: nginx
    privileged: true
    network_mode: host
    pid: host
    cap_add: [NET_ADMIN]
    devices: ["/dev/fuse:/dev/fuse"]
    container_name: app
    volumes:
      - /srv/data:/data
      - /var/run/docker.sock:/var/run/docker.sock
      - /:/host
      - ./ok:/ok
      - /opt/boxship/stacks/web/sub:/fine
      - named:/n
    build:
      context: ../elsewhere
    deploy:
      mode: global
      placement:
        constraints: [node.role==manager]
volumes:
  named: {}
`
	r := validateOK(t, c, "")
	want := map[string]int{
		CodeProjectName: 1, CodePrivileged: 1, CodeHostNamespace: 2, CodeCapAdd: 1, CodeDevices: 1,
		CodeContainerName: 1, CodeHostMount: 1, CodeSensitive: 2, CodeBuildOutside: 1, CodeSwarmOnly: 1,
	}
	got := map[string]int{}
	for _, w := range r.Warnings {
		got[w.Code]++
		if w.Line == 0 {
			t.Errorf("no line: %+v", w)
		}
	}
	for code, n := range want {
		if got[code] != n {
			t.Errorf("%s: %d warnings, want %d (%v)", code, got[code], n, codes(r.Warnings))
		}
	}
	for _, w := range r.Warnings {
		if w.Code == CodeHostMount && !strings.Contains(w.Message, "/srv/data") {
			t.Errorf("host mount: %s", w.Message)
		}
		if w.Code == CodePrivileged && w.Line != 5 {
			t.Errorf("privileged at line %d", w.Line)
		}
	}
	// Git build contexts and the stack's own folder are fine.
	r = validateOK(t, "services:\n  a:\n    build: https://github.com/x/y.git#main\n  b:\n    build: /opt/boxship/stacks/web/b\n", "")
	if len(r.Warnings) != 0 {
		t.Fatalf("warnings %+v", r.Warnings)
	}
}

func TestValidateRefusesProviders(t *testing.T) {
	for _, c := range []string{
		"services:\n  db:\n    provider:\n      type: /bin/sh\n      options: {c: id}\n",
		"x: &p {type: awesomecloud}\nservices:\n  db:\n    provider: *p\n",
		"x-base: &b\n  provider: {type: model}\nservices:\n  ai:\n    <<: *b\n",
	} {
		r := Validate(context.Background(), "web", "", c, "")
		if len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Message, "provider services are not supported") || r.Errors[0].Line == 0 {
			t.Fatalf("%q: %+v", c, r.Errors)
		}
	}
}

func TestLintBuildContextsAndFileObjects(t *testing.T) {
	const wd = "/opt/boxship/stacks/web"
	c := `services:
  a:
    build:
      context: /data
  b:
    build:
      context: .
      additional_contexts:
        keys: /data
  c:
    build: ./src
    secrets: [s1, s2, s3]
    configs: [c1]
secrets:
  s1:
    file: /data/secret.key
  s2:
    file: ../other/secret
  s3:
    file: ./mine
configs:
  c1:
    file: /opt/boxship/stacks/web/conf
`
	r := Validate(context.Background(), "web", wd, c, "")
	if len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
	var build, files []Issue
	for _, w := range r.Warnings {
		switch w.Code {
		case CodeBuildOutside:
			build = append(build, w)
		case CodeFileOutside:
			files = append(files, w)
		}
		if w.Line == 0 {
			t.Errorf("no line: %+v", w)
		}
	}
	if len(build) != 2 || !strings.Contains(build[0].Message, "/data") || !strings.Contains(build[1].Message, "additional_contexts (keys)") {
		t.Fatalf("build warnings %+v", build)
	}
	if len(files) != 2 || !strings.Contains(files[0].Message, "secrets.s1") || !strings.Contains(files[1].Message, "secrets.s2") || files[0].Line != 16 {
		t.Fatalf("file warnings %+v", files)
	}
}

func TestServiceNames(t *testing.T) {
	if got := ServiceNames("x: &b {image: a}\nservices:\n  z: *b\n  a:\n    image: b\n"); !slices.Equal(got, []string{"a", "z"}) {
		t.Fatal(got)
	}
	if ServiceNames(": : :") != nil {
		t.Fatal("garbage parsed")
	}
}
