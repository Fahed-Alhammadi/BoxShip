package agent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testToken = "bsj_abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQ"

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfigRules(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{"missing URL", nil, "BOXSHIP_SERVER_URL is not set"},
		{"http refused", map[string]string{"BOXSHIP_SERVER_URL": "http://boxship.lan:8080"}, "BOXSHIP_ALLOW_INSECURE_AGENT"},
		{"http allowed", map[string]string{"BOXSHIP_SERVER_URL": "http://boxship.lan:8080", "BOXSHIP_ALLOW_INSECURE_AGENT": "true"}, ""},
		{"bad bool", map[string]string{"BOXSHIP_SERVER_URL": "https://p", "BOXSHIP_ALLOW_INSECURE_AGENT": "maybe"}, "true or false"},
		{"userinfo", map[string]string{"BOXSHIP_SERVER_URL": "https://u:p@boxship.example.com"}, "user name"},
		{"path", map[string]string{"BOXSHIP_SERVER_URL": "https://boxship.example.com/x"}, "path"},
		{"query", map[string]string{"BOXSHIP_SERVER_URL": "https://boxship.example.com/?a=1"}, "query"},
		{"ftp", map[string]string{"BOXSHIP_SERVER_URL": "ftp://boxship.example.com"}, "https://"},
		{"https ok", map[string]string{"BOXSHIP_SERVER_URL": "https://boxship.example.com/"}, ""},
		{"token ok", map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_JOIN_TOKEN": testToken}, ""},
		{"token bad", map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_JOIN_TOKEN": "bsj_short"}, "not a valid join token"},
		{"docker tcp", map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_DOCKER_HOST": "tcp://socket-proxy:2375"}, ""},
		{"docker bad", map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_DOCKER_HOST": "ssh://h"}, "BOXSHIP_DOCKER_HOST"},
		{"docker tcp no port", map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_DOCKER_HOST": "tcp://h"}, "host:port"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := LoadConfig(envOf(tc.env))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				if c.ServerURL.Path != "" || c.DataDir != DefaultDataDir || c.DockerHost == "" {
					t.Fatalf("config %+v", c)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestLoadConfigNeverEchoesToken(t *testing.T) {
	bad := "bsj_" + strings.Repeat("x", 42) + "!"
	_, err := LoadConfig(envOf(map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_JOIN_TOKEN": bad}))
	if err == nil || strings.Contains(err.Error(), bad) {
		t.Fatalf("err %v", err)
	}
}

func TestDockerAddr(t *testing.T) {
	for in, want := range map[string][2]string{
		"unix:///var/run/docker.sock": {"unix", "/var/run/docker.sock"},
		"tcp://proxy:2375":            {"tcp", "proxy:2375"},
		"tcp://[::1]:2375/":           {"tcp", "[::1]:2375"},
	} {
		n, a, err := DockerAddr(in)
		if err != nil || n != want[0] || a != want[1] {
			t.Fatalf("%s: %s %s %v", in, n, a, err)
		}
	}
	for _, in := range []string{"", "unix://", "tcp://", "npipe:////./pipe/docker", "tcp://h:99999"} {
		if _, _, err := DockerAddr(in); err == nil {
			t.Fatalf("%q accepted", in)
		}
	}
}

func TestHTTPClientCA(t *testing.T) {
	dir := t.TempDir()
	c := Config{CAFile: filepath.Join(dir, "missing.pem")}
	if _, err := c.NewHTTPClient(); err == nil {
		t.Fatal("missing CA file accepted")
	}
	junk := filepath.Join(dir, "junk.pem")
	_ = os.WriteFile(junk, []byte("not a cert"), 0o600)
	c.CAFile = junk
	if _, err := c.NewHTTPClient(); err == nil || !strings.Contains(err.Error(), "no PEM certificate") {
		t.Fatalf("err %v", err)
	}
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "ca"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	ca := filepath.Join(dir, "ca.pem")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	c.CAFile = ca
	if _, err := c.NewHTTPClient(); err != nil {
		t.Fatal(err)
	}
}

func TestAgentStacksDirEnv(t *testing.T) {
	base := map[string]string{"BOXSHIP_SERVER_URL": "https://p.example"}
	c, err := LoadConfig(envOf(base))
	if err != nil || c.StacksDir != "/opt/boxship/stacks" {
		t.Fatalf("default %q %v", c.StacksDir, err)
	}
	base["BOXSHIP_STACKS_DIR"] = "/srv/stacks"
	if c, err := LoadConfig(envOf(base)); err != nil || c.StacksDir != "/srv/stacks" {
		t.Fatalf("set %q %v", c.StacksDir, err)
	}
	for _, bad := range []string{"/", "relative", "/a/../b", "/a/"} {
		base["BOXSHIP_STACKS_DIR"] = bad
		if _, err := LoadConfig(envOf(base)); err == nil || !strings.Contains(err.Error(), "BOXSHIP_STACKS_DIR") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestLoadConfigJoinTokenFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(testToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(envOf(map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_JOIN_TOKEN_FILE": p}))
	if err != nil || c.JoinToken != testToken {
		t.Fatalf("got %v, token read: %v", err, c.JoinToken == testToken)
	}
	_, err = LoadConfig(envOf(map[string]string{"BOXSHIP_SERVER_URL": "https://p.example", "BOXSHIP_JOIN_TOKEN": testToken, "BOXSHIP_JOIN_TOKEN_FILE": p}))
	if err == nil || !strings.Contains(err.Error(), "both set") || strings.Contains(err.Error(), testToken) {
		t.Fatalf("both set: got %v", err)
	}
}
