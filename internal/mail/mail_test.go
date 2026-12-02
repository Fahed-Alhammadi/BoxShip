package mail

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRelay is an in-process SMTP server: enough of the protocol for one
// message per connection, with optional STARTTLS, implicit TLS and AUTH.
type fakeRelay struct {
	t        *testing.T
	ln       net.Listener
	tlsCfg   *tls.Config
	roots    *x509.CertPool
	implicit bool     // TLS from the first byte
	starttls bool     // offer STARTTLS
	auth     []string // mechanisms offered (after TLS when starttls is on)
	user, pw string
	rcptCode string // answer to RCPT instead of 250
	silent   bool   // accept and never greet (timeout test)

	mu       sync.Mutex
	messages []relayMessage
	commands []string
	sawAuth  bool
}

type relayMessage struct {
	from, to, helo string
	data           string
	tls            bool
}

func newRelay(t *testing.T, mutate func(*fakeRelay)) *fakeRelay {
	t.Helper()
	r := &fakeRelay{t: t}
	r.tlsCfg, r.roots = testCert(t)
	if mutate != nil {
		mutate(r)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r.ln = ln
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go r.serve(c)
		}
	}()
	return r
}

func (r *fakeRelay) config() Config {
	port := r.ln.Addr().(*net.TCPAddr).Port
	sec := SecurityNone
	if r.implicit {
		sec = SecurityTLS
	} else if r.starttls {
		sec = SecuritySTARTTLS
	}
	return Config{Host: "127.0.0.1", Port: port, Security: sec, FromAddress: "boxship@example.com", FromName: "BoxShip"}
}

func (r *fakeRelay) sender() *SMTP { return &SMTP{RootCAs: r.roots, Timeout: 5 * time.Second} }

func (r *fakeRelay) serve(c net.Conn) {
	defer c.Close()
	if r.silent {
		_, _ = io.Copy(io.Discard, c)
		return
	}
	secure := false
	if r.implicit {
		tc := tls.Server(c, r.tlsCfg)
		if err := tc.Handshake(); err != nil {
			return
		}
		c, secure = tc, true
	}
	br := bufio.NewReader(c)
	say := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
	line := func() (string, bool) {
		s, err := br.ReadString('\n')
		if err != nil {
			return "", false
		}
		s = strings.TrimRight(s, "\r\n")
		r.mu.Lock()
		r.commands = append(r.commands, s)
		r.mu.Unlock()
		return s, true
	}
	var m relayMessage
	say("220 fake relay")
	for {
		s, ok := line()
		if !ok {
			return
		}
		up := strings.ToUpper(s)
		switch {
		case strings.HasPrefix(up, "EHLO "):
			m.helo = s[5:]
			ext := []string{"250-fake"}
			if r.starttls && !secure {
				ext = append(ext, "250-STARTTLS")
			}
			if len(r.auth) > 0 && (secure || !r.starttls) {
				ext = append(ext, "250-AUTH "+strings.Join(r.auth, " "))
			}
			ext = append(ext, "250 8BITMIME")
			say(strings.Join(ext, "\r\n"))
		case up == "STARTTLS":
			say("220 go ahead")
			tc := tls.Server(c, r.tlsCfg)
			if err := tc.Handshake(); err != nil {
				return
			}
			c, secure = tc, true
			br = bufio.NewReader(c)
		case strings.HasPrefix(up, "AUTH PLAIN "):
			raw, _ := base64.StdEncoding.DecodeString(s[len("AUTH PLAIN "):])
			if string(raw) != "\x00"+r.user+"\x00"+r.pw {
				say("535 5.7.8 wrong user name or password")
				continue
			}
			r.mu.Lock()
			r.sawAuth = true
			r.mu.Unlock()
			say("235 ok")
		case up == "AUTH LOGIN":
			say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
			u, _ := line()
			say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
			p, _ := line()
			ub, _ := base64.StdEncoding.DecodeString(u)
			pb, _ := base64.StdEncoding.DecodeString(p)
			if string(ub) != r.user || string(pb) != r.pw {
				say("535 5.7.8 wrong user name or password")
				continue
			}
			r.mu.Lock()
			r.sawAuth = true
			r.mu.Unlock()
			say("235 ok")
		case strings.HasPrefix(up, "MAIL FROM:"):
			m.from = s[len("MAIL FROM:"):]
			say("250 ok")
		case strings.HasPrefix(up, "RCPT TO:"):
			if r.rcptCode != "" {
				say(r.rcptCode)
				continue
			}
			m.to = s[len("RCPT TO:"):]
			say("250 ok")
		case up == "DATA":
			say("354 send it")
			var b strings.Builder
			for {
				l, err := br.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(l, "."))
			}
			m.data, m.tls = b.String(), secure
			r.mu.Lock()
			r.messages = append(r.messages, m)
			r.mu.Unlock()
			say("250 queued")
		case up == "QUIT":
			say("221 bye")
			return
		default:
			say("502 not implemented")
		}
	}
}

func (r *fakeRelay) got() []relayMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]relayMessage(nil), r.messages...)
}

// testCert makes a self-signed certificate for 127.0.0.1 and the pool that
// trusts it.
func testCert(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake relay"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, pool
}

var testMessage = Message{To: "ada@example.org", Subject: "Hello", Body: "Line one\n\nBoxShip\n"}

// parse reads a received message back with net/mail.
func parse(t *testing.T, data string) (*netmail.Message, string) {
	t.Helper()
	m, err := netmail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatalf("received message does not parse: %v\n%s", err, data)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil {
		t.Fatal(err)
	}
	return m, strings.ReplaceAll(string(body), "\r\n", "\n")
}

func TestSendPlain(t *testing.T) {
	r := newRelay(t, nil)
	msg := Message{To: "ada@example.org", Subject: "Grüße from BoxShip – update failed",
		Body: "Host: nas\nA long line " + strings.Repeat("x", 200) + "\n.leading dot\nUmlaut: ü\n\nBoxShip\n"}
	cfg := r.config()
	cfg.FromName = "BoxShip Zuhause ü"
	s := r.sender()
	s.Now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) }
	if err := s.Send(context.Background(), cfg, msg); err != nil {
		t.Fatal(err)
	}
	got := r.got()
	if len(got) != 1 {
		t.Fatalf("%d messages", len(got))
	}
	g := got[0]
	if g.from != "<boxship@example.com> BODY=8BITMIME" || g.to != "<ada@example.org>" || g.helo != "example.com" || g.tls {
		t.Fatalf("envelope %+v", g)
	}
	m, body := parse(t, g.data)
	if body != msg.Body {
		t.Fatalf("body %q, want %q", body, msg.Body)
	}
	dec := new(mime.WordDecoder)
	if subj, _ := dec.DecodeHeader(m.Header.Get("Subject")); subj != msg.Subject {
		t.Fatalf("subject %q", subj)
	}
	from, err := m.Header.AddressList("From")
	if err != nil || len(from) != 1 || from[0].Name != cfg.FromName || from[0].Address != cfg.FromAddress {
		t.Fatalf("from %v %v", from, err)
	}
	if to := m.Header.Get("To"); to != "<ada@example.org>" {
		t.Fatalf("to %q", to)
	}
	if d, err := m.Header.Date(); err != nil || !d.Equal(s.Now()) {
		t.Fatalf("date %v %v", d, err)
	}
	id := m.Header.Get("Message-ID")
	if !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@example.com>") || len(id) != len("<@example.com>")+32 {
		t.Fatalf("message id %q", id)
	}
	for k, want := range map[string]string{
		"MIME-Version": "1.0", "Content-Type": "text/plain; charset=utf-8",
		"Content-Transfer-Encoding": "quoted-printable", "Auto-Submitted": "auto-generated",
	} {
		if m.Header.Get(k) != want {
			t.Errorf("%s = %q", k, m.Header.Get(k))
		}
	}
	// Nothing outside ASCII and no over-long line on the wire.
	for _, l := range strings.Split(g.data, "\r\n") {
		if len(l) > 78 {
			t.Errorf("line of %d bytes", len(l))
		}
		for i := 0; i < len(l); i++ {
			if l[i] > 126 {
				t.Fatalf("non-ASCII byte on the wire: %q", l)
			}
		}
	}
	// Two messages never share an ID.
	_ = s.Send(context.Background(), cfg, msg)
	m2, _ := parse(t, r.got()[1].data)
	if m2.Header.Get("Message-ID") == id {
		t.Fatal("message id reused")
	}
}

func TestSendSTARTTLSWithAuth(t *testing.T) {
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			r := newRelay(t, func(r *fakeRelay) { r.starttls, r.auth, r.user, r.pw = true, []string{mech}, "mailer", "s3cret pass" })
			cfg := r.config()
			cfg.Username, cfg.Password = "mailer", "s3cret pass"
			if err := r.sender().Send(context.Background(), cfg, testMessage); err != nil {
				t.Fatal(err)
			}
			got := r.got()
			if len(got) != 1 || !got[0].tls || !r.sawAuth {
				t.Fatalf("messages %+v auth %v", got, r.sawAuth)
			}
			// A wrong password is the relay's error, and it never shows the password.
			cfg.Password = "wrong-pass"
			err := r.sender().Send(context.Background(), cfg, testMessage)
			if err == nil || !strings.Contains(err.Error(), "wrong user name or password") || strings.Contains(err.Error(), "wrong-pass") {
				t.Fatalf("wrong password: %v", err)
			}
			if len(r.got()) != 1 {
				t.Fatal("a message was sent without a sign-in")
			}
		})
	}
}

func TestSendImplicitTLS(t *testing.T) {
	r := newRelay(t, func(r *fakeRelay) { r.implicit = true })
	if err := r.sender().Send(context.Background(), r.config(), testMessage); err != nil {
		t.Fatal(err)
	}
	if got := r.got(); len(got) != 1 || !got[0].tls {
		t.Fatalf("messages %+v", got)
	}
}

func TestSTARTTLSRequired(t *testing.T) {
	// The relay does not offer STARTTLS: nothing is sent, not even a sign-in.
	r := newRelay(t, func(r *fakeRelay) { r.auth, r.user, r.pw = []string{"PLAIN"}, "u", "p" })
	cfg := r.config()
	cfg.Security, cfg.Username, cfg.Password = SecuritySTARTTLS, "u", "p"
	err := r.sender().Send(context.Background(), cfg, testMessage)
	if err == nil || !strings.Contains(err.Error(), "does not offer STARTTLS") {
		t.Fatalf("err %v", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.messages) != 0 || r.sawAuth {
		t.Fatal("mail or credentials sent without STARTTLS")
	}
	for _, c := range r.commands {
		if strings.HasPrefix(strings.ToUpper(c), "AUTH") || strings.HasPrefix(strings.ToUpper(c), "MAIL") {
			t.Fatalf("command %q sent in plain text", c)
		}
	}
}

func TestCertificateIsVerified(t *testing.T) {
	for _, implicit := range []bool{false, true} {
		r := newRelay(t, func(r *fakeRelay) { r.starttls, r.implicit = !implicit, implicit })
		// The system roots do not know the test certificate.
		err := (&SMTP{Timeout: 5 * time.Second}).Send(context.Background(), r.config(), testMessage)
		if err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Fatalf("implicit=%v: err %v", implicit, err)
		}
		if len(r.got()) != 0 {
			t.Fatal("mail sent to an unverified relay")
		}
	}
	// A certificate for another name is refused too.
	r := newRelay(t, func(r *fakeRelay) { r.starttls = true })
	cfg := r.config()
	cfg.Host = "localhost"
	if err := r.sender().Send(context.Background(), cfg, testMessage); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("wrong name: %v", err)
	}
}

func TestNoPasswordInClear(t *testing.T) {
	// Not localhost and no encryption: refused before any connection.
	cfg := Config{Host: "relay.example.com", Port: 25, Security: SecurityNone, Username: "u", Password: "p", FromAddress: "a@example.com"}
	if err := (&SMTP{}).Send(context.Background(), cfg, testMessage); err != ErrPasswordInClear {
		t.Fatalf("err %v", err)
	}
	// net/smtp allows it for a relay on localhost.
	r := newRelay(t, func(r *fakeRelay) { r.auth, r.user, r.pw = []string{"PLAIN"}, "u", "p" })
	cfg = r.config()
	cfg.Username, cfg.Password = "u", "p"
	if err := r.sender().Send(context.Background(), cfg, testMessage); err != nil || !r.sawAuth {
		t.Fatalf("localhost: %v", err)
	}
	// A relay that offers no sign-in gets no credentials.
	r2 := newRelay(t, nil)
	cfg = r2.config()
	cfg.Username, cfg.Password = "u", "p"
	if err := r2.sender().Send(context.Background(), cfg, testMessage); err == nil || len(r2.got()) != 0 {
		t.Fatalf("no AUTH offered: %v", err)
	}
}

func TestHeaderInjectionRefused(t *testing.T) {
	r := newRelay(t, nil)
	ok := r.config()
	for name, mutate := range map[string]func(*Config, *Message){
		"subject":    func(c *Config, m *Message) { m.Subject = "Hi\r\nBcc: evil@example.com" },
		"subject lf": func(c *Config, m *Message) { m.Subject = "Hi\nBcc: evil@example.com" },
		"to":         func(c *Config, m *Message) { m.To = "a@b.c\r\nBcc: evil@example.com" },
		"to list":    func(c *Config, m *Message) { m.To = "a@b.c,evil@example.com" },
		"to empty":   func(c *Config, m *Message) { m.To = "" },
		"from":       func(c *Config, m *Message) { c.FromAddress = "a@b.c\r\nBcc: evil@example.com" },
		"from name":  func(c *Config, m *Message) { c.FromName = "BoxShip\r\nBcc: evil@example.com" },
		"username":   func(c *Config, m *Message) { c.Username = "u\r\nMAIL FROM:<x@y>" },
		"password":   func(c *Config, m *Message) { c.Password = "p\r\nQUIT" },
		"host":       func(c *Config, m *Message) { c.Host = "127.0.0.1\r\n" },
		"port":       func(c *Config, m *Message) { c.Port = 0 },
		"security":   func(c *Config, m *Message) { c.Security = "ssl" },
	} {
		cfg, msg := ok, testMessage
		mutate(&cfg, &msg)
		if err := r.sender().Send(context.Background(), cfg, msg); err == nil {
			t.Errorf("%s: sent", name)
		}
	}
	if n := len(r.got()); n != 0 {
		t.Fatalf("%d messages sent", n)
	}
	// A body cannot add headers: it comes after the blank line, encoded.
	msg := testMessage
	msg.Body = "Bcc: evil@example.com\r\n\r\nSubject: x\n"
	if err := r.sender().Send(context.Background(), ok, msg); err != nil {
		t.Fatal(err)
	}
	m, body := parse(t, r.got()[0].data)
	if m.Header.Get("Bcc") != "" || !strings.HasPrefix(body, "Bcc: evil@example.com\n") {
		t.Fatalf("body leaked into headers: %v %q", m.Header, body)
	}
}

func TestRelayErrorsAndTimeouts(t *testing.T) {
	r := newRelay(t, func(r *fakeRelay) { r.rcptCode = "550 5.1.1 no such user here" })
	err := r.sender().Send(context.Background(), r.config(), testMessage)
	if err == nil || !strings.Contains(err.Error(), "no such user here") {
		t.Fatalf("rcpt: %v", err)
	}

	// A relay that never greets is given up on after the timeout.
	silent := newRelay(t, func(r *fakeRelay) { r.silent = true })
	start := time.Now()
	err = (&SMTP{Timeout: 200 * time.Millisecond}).Send(context.Background(), silent.config(), testMessage)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("silent relay: %v after %v", err, time.Since(start))
	}
	// So is a cancelled context.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start = time.Now()
	if err := (&SMTP{}).Send(ctx, silent.config(), testMessage); err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("cancelled: %v after %v", err, time.Since(start))
	}

	// Nothing listens: a connect error naming the address.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	cfg := r.config()
	cfg.Port = ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := r.sender().Send(context.Background(), cfg, testMessage); err == nil || !strings.Contains(err.Error(), "connect to 127.0.0.1:") {
		t.Fatalf("closed port: %v", err)
	}
}
