package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSecret(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSecretFromVariable(t *testing.T) {
	got, err := Secret(env(map[string]string{"X": " plain value "}), "X")
	if err != nil || got != " plain value " {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := Secret(env(nil), "X"); err != nil || got != "" {
		t.Fatalf("unset: got %q, %v", got, err)
	}
}

func TestSecretFromFile(t *testing.T) {
	for name, content := range map[string]string{
		"no newline":   "Harbor-Light-2026",
		"newline":      "Harbor-Light-2026\n",
		"crlf":         "Harbor-Light-2026\r\n",
		"inner spaces": " a long pass phrase \n",
	} {
		t.Run(name, func(t *testing.T) {
			p := writeSecret(t, content)
			got, err := Secret(env(map[string]string{"X_FILE": p}), "X")
			want := strings.TrimRight(content, "\r\n")
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		})
	}
}

func TestSecretFileErrors(t *testing.T) {
	const secret = "do-not-print-this-value"
	p := writeSecret(t, secret)
	cases := map[string]struct {
		env  map[string]string
		want string
	}{
		"both set":  {map[string]string{"X": "a", "X_FILE": p}, "X and X_FILE are both set"},
		"relative":  {map[string]string{"X_FILE": "secret"}, "absolute path"},
		"missing":   {map[string]string{"X_FILE": filepath.Join(t.TempDir(), "none")}, "X_FILE"},
		"empty":     {map[string]string{"X_FILE": writeSecret(t, "\n")}, "is empty"},
		"too large": {map[string]string{"X_FILE": writeSecret(t, strings.Repeat("a", secretFileLimit+1))}, "larger than"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Secret(env(tc.env), "X")
			if err == nil || got != "" {
				t.Fatalf("got %q, %v; want an error", got, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err, tc.want)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("error shows the secret: %q", err)
			}
		})
	}
}

func TestSecretFileNotReadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any file")
	}
	p := writeSecret(t, "value")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	_, err := Secret(env(map[string]string{"X_FILE": p}), "X")
	if err == nil || !strings.Contains(err.Error(), "cannot be read by user") {
		t.Fatalf("got %v", err)
	}
}

func TestLoadAdminPasswordFile(t *testing.T) {
	p := writeSecret(t, "Harbor-Light-2026\n")
	c, err := Load(env(map[string]string{"BOXSHIP_ADMIN_PASSWORD_FILE": p}))
	if err != nil || c.AdminPassword != "Harbor-Light-2026" {
		t.Fatalf("got %q, %v", c.AdminPassword, err)
	}
	if _, err := Load(env(map[string]string{"BOXSHIP_ADMIN_PASSWORD": "x", "BOXSHIP_ADMIN_PASSWORD_FILE": p})); err == nil {
		t.Fatal("both set: want an error")
	}
}

func TestLoadAdminUsernameFile(t *testing.T) {
	p := writeSecret(t, "harbor-admin\r\n")
	c, err := Load(env(map[string]string{"BOXSHIP_ADMIN_USERNAME_FILE": p}))
	if err != nil || c.AdminUsername != "harbor-admin" {
		t.Fatalf("got %q, %v", c.AdminUsername, err)
	}
	if _, err := Load(env(map[string]string{"BOXSHIP_ADMIN_USERNAME": "x", "BOXSHIP_ADMIN_USERNAME_FILE": p})); err == nil {
		t.Fatal("both set: want an error")
	}
}
