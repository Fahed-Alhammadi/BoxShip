package validate

import (
	"strings"
	"testing"
)

func TestMilestone3Rules(t *testing.T) {
	hex64 := strings.Repeat("ab", 32)
	tok := "bsj_" + strings.Repeat("A", 42) + "_"
	cases := []struct {
		name string
		fn   func(string) bool
		ok   []string
		bad  []string
	}{
		{"HostID", HostID,
			[]string{"local", "abcdefghijk2", "zzzzzzzzzzzz", "a234567a2345"},
			[]string{"", "Local", "abcdefghijk", "abcdefghijk23", "abcdefghijk1", "ABCDEFGHIJKL", "abcdefghijk8", "../local"}},
		{"HostName", HostName,
			[]string{"nas", "Home NAS 2", "web-1.example_x", strings.Repeat("h", 64)},
			[]string{"", " nas", "nas ", "-nas", "na/s", "nas\x00", strings.Repeat("h", 65), "é"}},
		{"TeamName", TeamName, []string{"Ops", "Dev team"}, []string{"", " Ops", "#ops"}},
		{"Username", Username,
			[]string{"admin", "a.b@example.com", "user_1-x", strings.Repeat("u", 64)},
			[]string{"", ".admin", "a b", "a/b", "a:b", strings.Repeat("u", 65)}},
		{"JoinToken", JoinToken,
			[]string{tok, "bsj_" + strings.Repeat("a-", 21) + "Z"},
			[]string{"", "bsj_", "bsj_" + strings.Repeat("A", 42), "bsj_" + strings.Repeat("A", 44),
				"dpx_" + strings.Repeat("A", 43), "bsj_" + strings.Repeat("A", 42) + "="}},
		{"TOTPCode", TOTPCode, []string{"000000", "123456"}, []string{"", "12345", "1234567", "12345a", " 123456"}},
		{"RecoveryCode", RecoveryCode,
			[]string{"abcd-efgh-ij", "abcdefghij", "ABCD-EFGH-IJ", "abcdefgh-ij", "a2c7-efgh-ij"},
			[]string{"", "abcd-efgh-i", "abcd-efgh-ijk", "abc1-efgh-ij", "abcd--efgh-ij", "abcd efgh ij"}},
		{"AgentVersion", AgentVersion,
			[]string{"dev", "0.3.0", "v1.2.3", "1.2.3-rc.1", "1.2.3-" + strings.Repeat("a", 32)},
			[]string{"", "1.2", "v1", "1.2.3-", "1.2.3+meta", "1.2.3-" + strings.Repeat("a", 33), "DEV", "1.2.3 "}},
		{"AgentHostname", AgentHostname,
			[]string{"nas", "host.example.com", strings.Repeat("h", 253)},
			[]string{"", "a b", "a\x00", "a\n", strings.Repeat("h", 254), "é"}},
		{"SelfContainerID", SelfContainerID,
			[]string{"", hex64},
			[]string{"abc", strings.ToUpper(hex64), hex64 + "0", strings.Repeat("g", 64)}},
		{"DialedHost", DialedHost,
			[]string{"boxship.example.com", "boxship.example.com:8443", "[::1]:8080"},
			[]string{"", "a b", strings.Repeat("h", 256)}},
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
	if got := NormalizeRecoveryCode("ABCD-efgh-IJ"); got != "abcdefghij" {
		t.Errorf("NormalizeRecoveryCode = %q", got)
	}
}

func TestPassword(t *testing.T) {
	for _, pw := range []string{"correct horse battery", strings.Repeat("x", 12), strings.Repeat("é", 12), strings.Repeat("p", 1024)} {
		if err := Password(pw); err != nil {
			t.Errorf("Password(%q): %v", pw, err)
		}
	}
	for _, pw := range []string{"", "short", strings.Repeat("x", 11), strings.Repeat("p", 1025), PlaceholderPassword} {
		if err := Password(pw); err == nil {
			t.Errorf("Password(%q) accepted", pw)
		}
	}
}

func TestServerURL(t *testing.T) {
	ok := []struct {
		in       string
		insecure bool
		want     string
	}{
		{"https://boxship.example.com", false, "https://boxship.example.com"},
		{"https://boxship.example.com/", false, "https://boxship.example.com"},
		{"https://boxship.example.com:8443", false, "https://boxship.example.com:8443"},
		{"http://10.0.0.2:8080", true, "http://10.0.0.2:8080"},
	}
	for _, c := range ok {
		u, err := ServerURL(c.in, c.insecure)
		if err != nil || u.String() != c.want {
			t.Errorf("ServerURL(%q) = %v, %v", c.in, u, err)
		}
	}
	bad := []struct {
		in       string
		insecure bool
	}{
		{"", false}, {"boxship.example.com", false}, {"http://boxship.example.com", false},
		{"ws://boxship.example.com", true}, {"https://u:p@boxship.example.com", false},
		{"https://boxship.example.com/pilot", false}, {"https://boxship.example.com/?a=1", false},
		{"https://boxship.example.com/#x", false}, {"https://", false}, {"https://:443", false},
	}
	for _, c := range bad {
		if _, err := ServerURL(c.in, c.insecure); err == nil {
			t.Errorf("ServerURL(%q, %v) accepted", c.in, c.insecure)
		}
	}
}

func TestPersonName(t *testing.T) {
	for _, ok := range []string{"", "Ada", "Jean-Luc", "O'Neil", "فهد", "de la Cruz", strings.Repeat("é", 64)} {
		if !PersonName(ok) {
			t.Errorf("PersonName(%q) = false", ok)
		}
	}
	for _, bad := range []string{" Ada", "Ada ", "A\nB", "A\tB", "A\x00", "A B", strings.Repeat("a", 65), "\xff"} {
		if PersonName(bad) {
			t.Errorf("PersonName(%q) = true", bad)
		}
	}
}

func TestPasskeyName(t *testing.T) {
	for _, ok := range []string{"k", "Work laptop", "هاتفي", strings.Repeat("é", 64)} {
		if !PasskeyName(ok) {
			t.Errorf("PasskeyName(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", " key", "key ", "a\nb", "a\tb", "a\x00", strings.Repeat("a", 65), "\xff"} {
		if PasskeyName(bad) {
			t.Errorf("PasskeyName(%q) = true", bad)
		}
	}
}

func TestEmail(t *testing.T) {
	for _, ok := range []string{"", "a@b", "ada@example.com", "a.b+c@sub.example.org", "ü@example.com"} {
		if !Email(ok) {
			t.Errorf("Email(%q) = false", ok)
		}
	}
	for _, bad := range []string{
		"a", "@b", "a@", "a@@b", "a@b@c", "a b@c", "a@b\r\nBcc: x@y", "a@b\n", "a\t@b", "<a@b>", "a@b,c@d",
		`"a"@b`, strings.Repeat("a", 250) + "@b.cd", "a@b\x00", "\xff@b",
	} {
		if Email(bad) {
			t.Errorf("Email(%q) = true", bad)
		}
	}
}

func TestPublicURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                             "",
		"https://boxship.example.com":  "https://boxship.example.com",
		"https://boxship.example.com/": "https://boxship.example.com",
		"http://192.168.1.5:8080":      "http://192.168.1.5:8080",
		"https://[fd00::1]:8443/":      "https://[fd00::1]:8443",
		"HTTPS://Boxship.example.com":  "https://Boxship.example.com",
	} {
		got, err := PublicURL(in)
		if err != nil || got != want {
			t.Errorf("PublicURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"boxship.example.com", "ftp://x", "https://", "https://u:p@x", "https://x/path", "https://x?q=1", "https://x/#f",
		"https://x#", "https://x y", "https://x\r\n", "javascript:alert(1)", "https://" + strings.Repeat("a", 260),
	} {
		if got, err := PublicURL(bad); err == nil {
			t.Errorf("PublicURL(%q) = %q, want an error", bad, got)
		}
	}
}

func TestMailHostTextAndResetToken(t *testing.T) {
	for _, ok := range []string{"smtp.example.com", "127.0.0.1", "::1", "mail-1.example"} {
		if !MailHost(ok) {
			t.Errorf("MailHost(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "smtp example", "smtp\r\n", "a/b", "a@b", strings.Repeat("a", 254)} {
		if MailHost(bad) {
			t.Errorf("MailHost(%q) = true", bad)
		}
	}
	if !MailText("BoxShip at home", 64) || MailText("a\r\nb", 64) || MailText("abc", 2) {
		t.Error("MailText")
	}
	if !ResetToken(strings.Repeat("A", 43)) || ResetToken(strings.Repeat("A", 42)) || ResetToken(strings.Repeat("A", 42)+"=") {
		t.Error("ResetToken")
	}
}
