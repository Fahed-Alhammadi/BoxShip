package validate

import (
	"strings"
	"testing"
)

func TestAppName(t *testing.T) {
	for in, want := range map[string]string{
		"Acme Ops":                    "Acme Ops",
		"  Acme  ":                    "Acme",
		"🚀 Launch":                    "🚀 Launch",
		"Größe":                       "Größe",
		strings.Repeat("é", 40):       strings.Repeat("é", 40),
		"<script>alert(1)</script>":   "<script>alert(1)</script>", // text, never HTML
		"名前":                          "名前",
		" " + strings.Repeat("a", 40): strings.Repeat("a", 40),
	} {
		got, err := AppName(in)
		if err != nil || got != want {
			t.Errorf("AppName(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "   ", strings.Repeat("a", 41), "evil‮txt.exe", "a⁦b", "a​b",
		"a\tb", "a\nb", "a\x00b", "a\x7fb", "a b", "a b", "\xff", "a\u0085b"} {
		if got, err := AppName(in); err == nil {
			t.Errorf("AppName(%q) accepted as %q", in, got)
		}
	}
}

func TestLoginBanner(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "",
		"Authorised use only.":           "Authorised use only.",
		"Line 1\r\nLine 2\r\n":           "Line 1\nLine 2",
		"<script>alert(1)</script>":      "<script>alert(1)</script>",
		strings.Repeat("x", 500):         strings.Repeat("x", 500),
		strings.Repeat("a\n", 9) + "end": strings.Repeat("a\n", 9) + "end",
	} {
		got, err := LoginBanner(in)
		if err != nil || got != want {
			t.Errorf("LoginBanner(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{strings.Repeat("x", 501), strings.Repeat("a\n", 10) + "end", "a\rb", "a\tb",
		"a‮b", "a⁩b", "a\x00b", "\xff", "a b"} {
		if got, err := LoginBanner(in); err == nil {
			t.Errorf("LoginBanner(%q) accepted as %q", in, got)
		}
	}
}

func TestAccentColor(t *testing.T) {
	for in, want := range map[string]string{"": "", "#ABCDEF": "#abcdef", "#015ad0": "#015ad0", "#09224A": "#09224a"} {
		got, err := AccentColor(in)
		if err != nil || got != want {
			t.Errorf("AccentColor(%q) = %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"red", "#abc", "#abcdeg", "abcdef", "#abcdef ", " #abcdef", "#abcdef00", "rgb(0,0,0)", "#"} {
		if _, err := AccentColor(in); err == nil {
			t.Errorf("AccentColor(%q) accepted", in)
		}
	}
}
