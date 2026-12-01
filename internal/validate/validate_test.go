package validate

import (
	"strings"
	"testing"
)

func TestPathRefs(t *testing.T) {
	hex64 := strings.Repeat("a1", 32)
	cases := []struct {
		name string
		fn   func(string) bool
		ok   []string
		bad  []string
	}{
		{"ContainerRef", ContainerRef,
			[]string{"abc", hex64, "my-app_1.2", "A"},
			[]string{"", "../x", "a/b", "-x", ".x", strings.Repeat("a", 129), "a\x00", "%00", "a b"}},
		{"ContainerName", ContainerName,
			[]string{"web", "/web", "my-app_1.2"},
			[]string{"", "/", "//web", "-web", "a/b", strings.Repeat("a", 129)}},
		{"ImageID", ImageID,
			[]string{"sha256:" + hex64, hex64, "0123456789ab"},
			[]string{"", "0123456789a", "sha256:", "ABCDEF012345", "sha512:" + hex64, hex64 + "a", "nginx"}},
		{"NetworkRef", NetworkRef,
			[]string{"bridge", "my_net.1", hex64},
			[]string{"", "-net", "a/b", strings.Repeat("n", 129)}},
		{"VolumeName", VolumeName,
			[]string{"data", hex64, strings.Repeat("v", 255)},
			[]string{"", "_data", "a/b", "..", strings.Repeat("v", 256)}},
		{"VolumeDriver", VolumeDriver,
			[]string{"local", "org/plugin:1.0"},
			[]string{"", "-x", "a b"}},
		{"ExecUser", ExecUser,
			[]string{"root", "1000", "1000:1000", "www-data:www-data"},
			[]string{"", "a:", ":b", "a b", "a:b:c", strings.Repeat("u", 65)}},
		{"BuildArgKey", BuildArgKey,
			[]string{"VERSION", "_x", "a1"},
			[]string{"", "1A", "A-B", "A B"}},
		{"Capability", Capability,
			[]string{"NET_ADMIN", "cap_net_admin", "CAP_SYS_PTRACE", "ALL", "all"},
			[]string{"", "NET", "CAP_", "FOO"}},
		{"AbsPath", AbsPath,
			[]string{"/", "/srv/data"},
			[]string{"", "srv", "/a/../b", "/a/", "/a//b", "/a\x00"}},
		{"DevicePath", DevicePath,
			[]string{"/dev/sda", "/dev/dri/renderD128"},
			[]string{"/dev", "/dev/", "/etc/passwd", "/dev/../etc", "dev/sda"}},
		{"DevicePerms", DevicePerms,
			[]string{"r", "rw", "rwm", "mrw"},
			[]string{"", "rr", "x", "rwmx"}},
		{"RelPath", RelPath,
			[]string{"Dockerfile", "docker/Dockerfile.prod"},
			[]string{"", "/Dockerfile", "../Dockerfile", "..", "a/../../b", "a//b", "./Dockerfile"}},
		{"BrowsePath", BrowsePath,
			[]string{"", "a", "a/b.txt", "dir with space/é.txt"},
			[]string{"..", "a/../b", "/abs", "a//b", "a/", "./a", "a\x00", strings.Repeat("a/", 2500) + "a", "\xff"}},
		{"HostIP", HostIP,
			[]string{"", "0.0.0.0", "127.0.0.1", "::"},
			[]string{"localhost", "1.2.3", "fe80::1%eth0"}},
		{"Protocol", Protocol, []string{"tcp", "udp", "sctp"}, []string{"", "TCP", "icmp"}},
		{"LabelKey", LabelKey,
			[]string{"a", "com.example.x", strings.Repeat("k", 256)},
			[]string{"", "a=b", "a\x00", strings.Repeat("k", 257)}},
		{"LabelValue", LabelValue,
			[]string{"", "v", strings.Repeat("v", 4096)},
			[]string{"a\x00", strings.Repeat("v", 4097)}},
	}
	for _, c := range cases {
		for _, s := range c.ok {
			if !c.fn(s) {
				t.Errorf("%s(%q) = false, want true", c.name, s)
			}
		}
		for _, s := range c.bad {
			if c.fn(s) {
				t.Errorf("%s(%q) = true, want false", c.name, s)
			}
		}
	}
}

func TestImageRefs(t *testing.T) {
	for _, s := range []string{"nginx", "nginx:1.27", "ghcr.io/o/app:v1", "busybox@sha256:" + strings.Repeat("a", 64)} {
		if _, err := ImageRef(s); err != nil {
			t.Errorf("ImageRef(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", "UPPER/case", "a b", "nginx:", strings.Repeat("a", 513)} {
		if _, err := ImageRef(s); err == nil {
			t.Errorf("ImageRef(%q) accepted", s)
		}
	}
	got, err := TagRef("nginx")
	if err != nil || got.String() != "docker.io/library/nginx:latest" {
		t.Errorf("TagRef(nginx) = %v, %v", got, err)
	}
	if _, err := TagRef("busybox@sha256:" + strings.Repeat("a", 64)); err == nil {
		t.Error("TagRef accepted a digest")
	}
}

func TestNetworkAddresses(t *testing.T) {
	p, err := Prefix("10.1.0.0/24")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Prefix("10.1.0.5/24"); err == nil {
		t.Error("host bits accepted")
	}
	if _, err := Prefix("10.1.0.0"); err == nil {
		t.Error("missing mask accepted")
	}
	in, _ := Addr("10.1.0.1")
	out, _ := Addr("10.2.0.1")
	if !AddrIn(in, p) || AddrIn(out, p) {
		t.Error("AddrIn wrong")
	}
	r, _ := Prefix("10.1.0.128/25")
	wide, _ := Prefix("10.0.0.0/8")
	if !PrefixWithin(r, p) || PrefixWithin(wide, p) {
		t.Error("PrefixWithin wrong")
	}
	if _, err := Addr("fe80::1%eth0"); err == nil {
		t.Error("zone accepted")
	}
	if !Port(1) || !Port(65535) || Port(0) || Port(65536) {
		t.Error("Port bounds wrong")
	}
}

func TestEnvAndLabels(t *testing.T) {
	for _, s := range []string{"A=1", "A=", "A=b=c", "PATH=/usr/bin"} {
		if err := EnvEntry(s); err != nil {
			t.Errorf("EnvEntry(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", "A", "=1", "A=\x00", "A=" + strings.Repeat("x", 32<<10)} {
		if err := EnvEntry(s); err == nil {
			t.Errorf("EnvEntry(%q) accepted", s)
		}
	}
	if i, err := EnvList([]string{"A=1", "B"}); err == nil || i != 1 {
		t.Errorf("EnvList index %d err %v", i, err)
	}
	if _, err := EnvList(make([]string, 1001)); err == nil {
		t.Error("1001 entries accepted")
	}
	if k, err := Labels(map[string]string{"ok": "1", "bad=key": "x"}); err == nil || k != "bad=key" {
		t.Errorf("Labels key %q err %v", k, err)
	}
}

func TestExecCmd(t *testing.T) {
	if err := ExecCmd([]string{"/bin/sh"}); err != nil {
		t.Error(err)
	}
	for _, argv := range [][]string{nil, {""}, {"a\x00"}, make([]string, 17), {strings.Repeat("a", 257)}} {
		if err := ExecCmd(argv); err == nil {
			t.Errorf("ExecCmd(%q) accepted", argv)
		}
	}
}

func TestGitURL(t *testing.T) {
	for _, s := range []string{"https://github.com/o/r.git", "https://github.com/o/r.git#main:docker"} {
		if err := GitURL(s); err != nil {
			t.Errorf("GitURL(%q): %v", s, err)
		}
	}
	for _, s := range []string{"", "http://github.com/o/r", "https://user:pw@github.com/o/r", "https://github.com/o/r x",
		"https://github.com/\n", "git@github.com:o/r.git", "https://" + strings.Repeat("a", 3000), "file:///etc"} {
		if err := GitURL(s); err == nil {
			t.Errorf("GitURL(%q) accepted", s)
		}
	}
}

func TestFilename(t *testing.T) {
	cases := map[string]string{
		"nginx:1.27":       "nginx_1.27",
		"../../etc/passwd": "etc_passwd",
		`a"b;c`:            "a_b_c",
		"..":               "file",
		"":                 "file",
		"report.txt":       "report.txt",
	}
	for in, want := range cases {
		if got := Filename(in, "file"); got != want {
			t.Errorf("Filename(%q) = %q, want %q", in, got, want)
		}
	}
}
