package docker

import (
	"strings"
	"testing"
)

func TestContentDigest(t *testing.T) {
	d := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	id := d("0")
	amd := ImageManifest{Digest: d("1"), Image: true, Available: true, Platform: Platform{OS: "linux", Arch: "amd64"}}
	arm := ImageManifest{Digest: d("2"), Image: true, Available: true, Platform: Platform{OS: "linux", Arch: "arm64", Variant: "v8"}}
	armGone := arm
	armGone.Available = false
	att := ImageManifest{Digest: d("3"), Available: true}
	bad := ImageManifest{Digest: "sha256:nothex", Image: true, Available: true, Platform: Platform{OS: "linux", Arch: "amd64"}}
	linuxAmd := Platform{OS: "linux", Arch: "amd64"}
	linuxArm := Platform{OS: "linux", Arch: "arm64"}
	cases := []struct {
		name string
		ms   []ImageManifest
		p    Platform
		want string
	}{
		{"platform match", []ImageManifest{arm, amd, att}, linuxAmd, amd.Digest},
		{"arm64 v8 is arm64", []ImageManifest{amd, arm}, linuxArm, arm.Digest},
		{"lone available manifest", []ImageManifest{armGone, amd, att}, linuxArm, amd.Digest},
		{"no match among several", []ImageManifest{amd, arm}, Platform{OS: "linux", Arch: "riscv64"}, id},
		{"attestations only", []ImageManifest{att}, linuxAmd, id},
		{"not a digest", []ImageManifest{bad}, linuxAmd, id},
		{"none", nil, linuxAmd, id},
	}
	for _, c := range cases {
		if got := contentDigest(c.ms, id, c.p); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
