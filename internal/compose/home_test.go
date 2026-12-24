package compose

import (
	"context"
	"strings"
	"testing"
)

func svc(lines ...string) string {
	return "services:\n  app:\n    image: nginx\n" + strings.Join(lines, "\n") + "\n"
}

// "~" and ${HOME} have no value of the stack's own unless .env sets HOME:
// both the editor and the host refuse them, and say what to write instead.
func TestHomeNeedsEnv(t *testing.T) {
	for name, c := range map[string]struct {
		compose, env string
		line         int
	}{
		"short bind":       {svc("    volumes:", "      - ./a:/a", "      - ~/config:/config"), "", 6},
		"home itself":      {svc("    volumes: ['~:/h']"), "", 4},
		"long bind":        {svc("    volumes:", "      - type: bind", "        source: ~/x", "        target: /x"), "", 5},
		"env_file":         {svc("    env_file: ~/app.env"), "", 4},
		"label_file":       {svc("    label_file: ~/labels"), "", 4},
		"build":            {svc("    build: ~/src"), "", 4},
		"build context":    {svc("    build:", "      context: ~/src"), "", 5},
		"extra context":    {svc("    build:", "      context: .", "      additional_contexts:", "        lib: ~/lib"), "", 7},
		"secret":           {svc() + "secrets:\n  s:\n    file: ~/s\n", "", 7},
		"config":           {svc() + "configs:\n  c:\n    file: ~/c\n", "", 7},
		"bind volume":      {svc() + "volumes:\n  v:\n    driver: local\n    driver_opts:\n      type: none\n      o: bind\n      device: ~/v\n", "", 11},
		"disabled profile": {svc("    profiles: [x]", "    volumes: ['~/a:/a']"), "", 5},
		"variable":         {svc("    volumes:", "      - ${HOME}/x:/x"), "", 5},
		"plain variable":   {svc("    volumes:", "      - $HOME:/x"), "", 5},
		"empty in .env":    {svc("    volumes:", "      - ${HOME}/x:/x"), "HOME=\n", 5},
		"inherited line":   {svc("    volumes:", "      - ${HOME}/x:/x"), "HOME\n", 5},
		"in a default":     {svc("    volumes:", "      - ${DATA:-${HOME}/d}:/x"), "", 5},
		"tilde default":    {svc("    volumes:", "      - ${DATA:-~/d}:/x"), "", 5},
		"through .env":     {svc("    volumes:", "      - ${DATA}:/x"), "DATA=${HOME}/d\n", 5},
		"tilde in .env":    {svc("    volumes:", "      - ${DATA}:/x"), "DATA=~/d\n", 5},
		"relative HOME":    {svc("    volumes: ['~/a:/a']"), "HOME=me\n", 4},
		"environment":      {svc("    environment:", "      A: ${HOME}/a"), "", 5},
	} {
		t.Run(name, func(t *testing.T) {
			r := Validate(context.Background(), "app", "/opt/boxship/stacks/app", c.compose, c.env)
			if len(r.Errors) != 1 || r.Errors[0].Code != CodeHome || r.Errors[0].Line != c.line {
				t.Fatalf("errors %+v, want one %q at line %d", r.Errors, CodeHome, c.line)
			}
			for _, want := range []string{"/home/you", ".env", "copy them"} {
				if !strings.Contains(r.Errors[0].Message, want) {
					t.Errorf("the message does not say %q: %s", want, r.Errors[0].Message)
				}
			}
			if err := CheckDeployable(c.compose, c.env); err == nil || !strings.Contains(err.Error(), "/home/you") {
				t.Errorf("the host accepts it: %v", err)
			}
		})
	}
}

func TestHomeAllowed(t *testing.T) {
	for name, c := range map[string]struct{ compose, env string }{
		"HOME in .env":          {svc("    volumes: ['~/a:/a', '${HOME}/b:/b']"), "HOME=/home/user\n"},
		"escaped":               {svc("    command: sh -c 'echo $$HOME $${HOME}'"), ""},
		"default":               {svc("    volumes: ['${HOME:-/srv}/b:/b']"), ""},
		"default not used":      {svc("    volumes: ['${DATA:-~/b}:/b', '${DATA:-${HOME}/c}:/c']"), "DATA=/srv/d\n"},
		"unused line of .env":   {svc(), "DATA=${HOME}/d\n"},
		"passed on by name":     {svc("    environment: [HOME]"), ""},
		"tilde elsewhere":       {svc("    environment: {A: ~/x}", "    volumes: ['data:/root/~']") + "volumes: {data: {}}\n", ""},
		"another user's folder": {svc("    volumes: ['~user/x:/x']"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			if r := Validate(context.Background(), "app", "/w", c.compose, c.env); len(r.Errors) != 0 {
				t.Errorf("errors %+v", r.Errors)
			}
			if err := CheckDeployable(c.compose, c.env); err != nil {
				t.Errorf("deploy: %v", err)
			}
		})
	}
	// The host folder is named as compose will resolve it.
	r := Validate(context.Background(), "app", "/w", svc("    volumes: ['~/a:/a', '${DATA}:/b']"), "DATA=${HOME}/late\nHOME=/home/user\n")
	var got []string
	for _, w := range r.Warnings {
		got = append(got, w.Message)
	}
	if s := strings.Join(got, "\n"); !strings.Contains(s, "/home/user/a") || !strings.Contains(s, "/home/user/late") {
		t.Errorf("warnings %q", s)
	}
}

func TestEnvHome(t *testing.T) {
	for env, want := range map[string]string{
		"": "", "HOME=/home/u\n": "/home/u", "HOME=\"/home/a b\"\n": "/home/a b", "HOME=u\n": "", "HOME\n": "", "a b\n": "",
	} {
		if got := EnvHome(env); got != want {
			t.Errorf("%q: %q, want %q", env, got, want)
		}
	}
}

func TestUsesHome(t *testing.T) {
	for _, c := range []struct {
		compose, env string
		want         bool
	}{
		{svc("    volumes: ['~/a:/a']"), "HOME=/h\n", true},
		{svc("    volumes: ['${HOME}/a:/a']"), "HOME=/h\n", true},
		{svc("    volumes: ['${HOME:-/srv}/a:/a']"), "", true},
		{svc("    volumes: ['${D}:/a']"), "D=${HOME}/a\nHOME=/h\n", true},
		{svc("    volumes: ['./a:/a']"), "HOME=/h\n", false},
		{svc("    command: echo $$HOME"), "", false},
		{"a: [", "", false},
	} {
		if got := UsesHome(c.compose, c.env); got != c.want {
			t.Errorf("%q %q: %t", c.compose, c.env, got)
		}
	}
}

// These variables are BoxShip's own on the host, whatever .env says.
func TestRunnerVariables(t *testing.T) {
	c := svc("    volumes: ['${DOCKER_CONFIG}/config.json:/c']")
	for _, env := range []string{"", "DOCKER_CONFIG=/home/u/.docker\n"} {
		if r := Validate(context.Background(), "app", "/w", c, env); len(r.Errors) != 1 || r.Errors[0].Code != CodeRunnerPath || r.Errors[0].Line != 4 {
			t.Errorf("env %q: errors %+v", env, r.Errors)
		}
		if CheckDeployable(c, env) == nil {
			t.Errorf("env %q: the host accepts it", env)
		}
	}
	r := Validate(context.Background(), "app", "/w", svc("    environment:", "      A: /x:${PATH}", "      B: ${DOCKER_HOST}"), "DOCKER_HOST=tcp://x\n")
	if len(r.Errors) != 0 || len(r.Warnings) != 2 || r.Warnings[0].Code != CodeRunnerVar || r.Warnings[1].Code != CodeRunnerVar {
		t.Errorf("errors %+v warnings %+v", r.Errors, r.Warnings)
	}
}
