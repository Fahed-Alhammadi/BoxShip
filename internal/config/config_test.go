package config

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.DataDir != "/data" || c.DockerHost != "unix:///var/run/docker.sock" || c.SecureCookies != SecureAuto ||
		c.StacksDir != "/opt/boxship/stacks" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestLoadOverrides(t *testing.T) {
	c, err := Load(env(map[string]string{
		"BOXSHIP_LISTEN":         ":9000",
		"BOXSHIP_DATA_DIR":       "/var/dp",
		"BOXSHIP_ADMIN_USERNAME": "root",
		"BOXSHIP_ADMIN_PASSWORD": "pw",
		"BOXSHIP_DOCKER_HOST":    "tcp://10.0.0.1:2375",
		"BOXSHIP_SECURE_COOKIES": "TRUE",
		"BOXSHIP_TLS_CERT":       "/c.pem",
		"BOXSHIP_TLS_KEY":        "/k.pem",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Listen: ":9000", DataDir: "/var/dp", AdminUsername: "root", AdminPassword: "pw",
		DockerHost: "tcp://10.0.0.1:2375", SecureCookies: SecureAlways, TLSCert: "/c.pem", TLSKey: "/k.pem",
		StacksDir: DefaultStacksDir,
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v want %+v", c, want)
	}
	c, err = Load(env(map[string]string{"BOXSHIP_SECURE_COOKIES": "false"}))
	if err != nil || c.SecureCookies != SecureNever {
		t.Fatalf("false: %+v %v", c, err)
	}
}

func TestLoadTLSNeedsBoth(t *testing.T) {
	for _, k := range []string{"BOXSHIP_TLS_CERT", "BOXSHIP_TLS_KEY"} {
		_, err := Load(env(map[string]string{k: "/x"}))
		if err == nil || !strings.Contains(err.Error(), "BOXSHIP_TLS_CERT and BOXSHIP_TLS_KEY must be set together") {
			t.Fatalf("%s: got %v", k, err)
		}
	}
}

func TestLoadBadSecureCookies(t *testing.T) {
	_, err := Load(env(map[string]string{"BOXSHIP_SECURE_COOKIES": "maybe"}))
	if err == nil || !strings.Contains(err.Error(), "BOXSHIP_SECURE_COOKIES") {
		t.Fatalf("got %v", err)
	}
}

func TestLoadTrustedProxies(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || len(c.TrustedProxies) != 0 {
		t.Fatalf("default: %+v %v", c.TrustedProxies, err)
	}
	c, err = Load(env(map[string]string{"BOXSHIP_TRUSTED_PROXIES": " 127.0.0.1 , 172.16.0.0/12,::1,fd00::/8 ,"}))
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("fd00::/8"),
	}
	if !reflect.DeepEqual(c.TrustedProxies, want) {
		t.Fatalf("got %v want %v", c.TrustedProxies, want)
	}
}

func TestLoadBadTrustedProxies(t *testing.T) {
	for _, v := range []string{"nope", "10.0.0.0/33", "1.2.3"} {
		_, err := Load(env(map[string]string{"BOXSHIP_TRUSTED_PROXIES": v}))
		if err == nil || !strings.Contains(err.Error(), "BOXSHIP_TRUSTED_PROXIES") {
			t.Fatalf("%q: got %v", v, err)
		}
	}
}

func TestStacksDirEnv(t *testing.T) {
	for in, want := range map[string]string{"": DefaultStacksDir, "/srv/stacks": "/srv/stacks", " /srv/stacks ": "/srv/stacks"} {
		c, err := Load(env(map[string]string{"BOXSHIP_STACKS_DIR": in}))
		if err != nil || c.StacksDir != want {
			t.Errorf("%q: %q %v", in, c.StacksDir, err)
		}
	}
	for _, bad := range []string{"/", "srv/stacks", "./stacks", "/srv/../etc", "/srv/stacks/", "/srv//stacks", "/a\x00b"} {
		if _, err := Load(env(map[string]string{"BOXSHIP_STACKS_DIR": bad})); err == nil || !strings.Contains(err.Error(), "BOXSHIP_STACKS_DIR") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
