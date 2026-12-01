package compose

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestParseEnv(t *testing.T) {
	t.Setenv("BOXSHIP_ADMIN_PASSWORD", "server-secret")
	vars, issues := ParseEnv("# comment\nA=1\nB='two words'\nC=\"x${A}y\"\nexport D=4\nBOXSHIP_ADMIN_PASSWORD\nE=${BOXSHIP_ADMIN_PASSWORD}\n")
	if len(issues) != 0 {
		t.Fatal(issues)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "x1y", "D": "4", "E": ""}
	for k, v := range want {
		if vars[k] != v {
			t.Errorf("%s = %q, want %q", k, vars[k], v)
		}
	}
	if _, ok := vars["BOXSHIP_ADMIN_PASSWORD"]; ok || strings.Contains(strings.Join(mapValues(vars), ","), "server-secret") {
		t.Fatalf("the server's environment leaked: %v", vars)
	}
	_, issues = ParseEnv("A=1\nB=\"unterminated\n")
	if len(issues) != 1 || issues[0].Line == 0 || !strings.HasPrefix(issues[0].Message, ".env: ") {
		t.Fatalf("issues %+v", issues)
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestQuoteEnvRoundTrip(t *testing.T) {
	for _, v := range []string{"", "plain", "it's", `say "hi"`, "$HOME", "${X}", "$$", "a # b", `back\slash`, `\`, `\"`, `\n`, " lead and trail ", "tab\there", "ünïcödé", `'$"\#`} {
		checkQuote(t, v)
	}
	for _, bad := range []string{"a\nB=c", "a\rb", "a\x00b"} {
		if _, err := QuoteEnv(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func checkQuote(t *testing.T, v string) {
	t.Helper()
	q, err := QuoteEnv(v)
	if err != nil {
		t.Fatalf("%q: %v", v, err)
	}
	vars, issues := ParseEnv("NAME=" + q + "\nOTHER=1\n")
	if len(issues) != 0 || vars["NAME"] != v || vars["OTHER"] != "1" {
		t.Fatalf("%q → %s → %q %v (other %q)", v, q, vars["NAME"], issues, vars["OTHER"])
	}
}

func FuzzQuoteEnv(f *testing.F) {
	for _, s := range []string{"a", `'"$#\ `, "${A:-b}", `\\\"`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		if !utf8.ValidString(v) || strings.ContainsAny(v, "\n\r\x00") {
			return
		}
		checkQuote(t, v)
	})
}
