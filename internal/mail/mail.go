// Package mail sends BoxShip's plain-text emails through an SMTP relay,
// with the standard library only. One connection per message: BoxShip
// sends a handful of mails a day, so there is nothing to pool.
package mail

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/fahed-alhammadi/boxship/internal/validate"
)

// Security modes of the connection to the relay.
const (
	SecuritySTARTTLS = "starttls" // plain connection upgraded with STARTTLS (port 587); fails without it
	SecurityTLS      = "tls"      // TLS from the first byte (port 465)
	SecurityNone     = "none"     // no encryption; a relay on localhost or a trusted LAN
)

// ValidSecurity reports whether s is one of the Security modes.
func ValidSecurity(s string) bool {
	return s == SecuritySTARTTLS || s == SecurityTLS || s == SecurityNone
}

// Timeout bounds the dial and, separately, the whole SMTP conversation.
const Timeout = 15 * time.Second

// Config is the relay and the sender.
type Config struct {
	Host     string
	Port     int
	Security string // SecuritySTARTTLS, SecurityTLS or SecurityNone
	Username string // "" = no authentication
	Password string
	// FromAddress is the envelope sender and the From address; FromName
	// its optional display name.
	FromAddress string
	FromName    string
}

// Message is one plain-text mail to one recipient.
type Message struct {
	To      string
	Subject string
	Body    string
}

// Sender sends a message through the relay in cfg. The server's tests use
// a fake.
type Sender interface {
	Send(ctx context.Context, cfg Config, msg Message) error
}

// SMTP is the Sender that talks to a real relay. The zero value is ready
// to use.
type SMTP struct {
	// RootCAs replaces the system roots (tests); nil means the system's.
	RootCAs *x509.CertPool
	// Now is the clock for the Date header; nil means time.Now.
	Now func() time.Time
	// Timeout replaces the package Timeout (tests); 0 means Timeout.
	Timeout time.Duration
}

func (s *SMTP) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return Timeout
}

// check refuses a config or message that cannot be sent safely. CR and LF
// are refused in everything that ends up in a header or an SMTP command,
// so no value can add a header or a command of its own.
func check(cfg Config, msg Message) error {
	switch {
	case !validate.MailHost(cfg.Host):
		return errors.New("the mail server's host name is not valid")
	case cfg.Port < 1 || cfg.Port > 65535:
		return errors.New("the mail server's port must be between 1 and 65535")
	case !ValidSecurity(cfg.Security):
		return errors.New("security must be starttls, tls or none")
	case cfg.FromAddress == "" || !validate.Email(cfg.FromAddress):
		return errors.New("the sender address is not a valid email address")
	case msg.To == "" || !validate.Email(msg.To):
		return errors.New("the recipient is not a valid email address")
	}
	for name, v := range map[string]string{
		"sender name": cfg.FromName, "user name": cfg.Username, "password": cfg.Password, "subject": msg.Subject,
	} {
		if strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("the %s must not contain line breaks", name)
		}
	}
	return nil
}

// domainOf is the part of an address after the "@".
func domainOf(addr string) string { return addr[strings.LastIndexByte(addr, '@')+1:] }

// Build returns the message as it is sent after DATA: headers, a blank
// line and the quoted-printable body, with CRLF line ends.
func Build(cfg Config, msg Message, now time.Time) ([]byte, error) {
	if err := check(cfg, msg); err != nil {
		return nil, err
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	header := func(name, value string) { b.WriteString(name + ": " + value + "\r\n") }
	// net/mail quotes or RFC 2047 encodes the display name as needed.
	header("From", (&netmail.Address{Name: cfg.FromName, Address: cfg.FromAddress}).String())
	header("To", (&netmail.Address{Address: msg.To}).String())
	header("Subject", mime.QEncoding.Encode("utf-8", msg.Subject))
	header("Date", now.Format(time.RFC1123Z))
	header("Message-ID", "<"+hex.EncodeToString(id[:])+"@"+domainOf(cfg.FromAddress)+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	// Tells mail systems that no person wrote this (no out-of-office replies).
	header("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	body := strings.ReplaceAll(strings.ReplaceAll(msg.Body, "\r\n", "\n"), "\r", "\n")
	qp := quotedprintable.NewWriter(&b)
	if _, err := qp.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n"))); err != nil {
		return nil, err
	}
	if err := qp.Close(); err != nil {
		return nil, err
	}
	if !bytes.HasSuffix(b.Bytes(), []byte("\r\n")) {
		b.WriteString("\r\n")
	}
	return b.Bytes(), nil
}

// Send implements Sender. Errors carry the relay's own text where there
// is one (shown to the administrator by "Send a test email"); they never
// contain the password.
func (s *SMTP) Send(ctx context.Context, cfg Config, msg Message) error {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	data, err := Build(cfg, msg, now())
	if err != nil {
		return err
	}
	if PasswordInClear(cfg) {
		return ErrPasswordInClear
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	dialer := net.Dialer{Timeout: s.timeout()}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("connect to %s: %w", addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(s.timeout()))
	// A cancelled context ends the conversation at once.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	// The certificate must be valid for the configured host name.
	tlsCfg := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12, RootCAs: s.RootCAs}
	if cfg.Security == SecurityTLS {
		tc := tls.Client(conn, tlsCfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("TLS with %s: %w", addr, err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		return fmt.Errorf("greeting from %s: %w", addr, err)
	}
	defer c.Close()
	// Relays may refuse "localhost"; the sender's domain is the best name
	// BoxShip has for itself.
	if err := c.Hello(domainOf(cfg.FromAddress)); err != nil {
		return fmt.Errorf("hello: %w", err)
	}
	if cfg.Security == SecuritySTARTTLS {
		// Never fall back to plain text: a relay (or someone in between)
		// that does not offer STARTTLS gets no mail and no password.
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return errors.New("the mail server does not offer STARTTLS; use security \"tls\" (port 465) or, on a trusted network, \"none\"")
		}
		if err := c.StartTLS(tlsCfg); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if cfg.Username != "" {
		auth, err := chooseAuth(c, cfg)
		if err != nil {
			return err
		}
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("sign in to the mail server: %w", err)
		}
	}
	if err := c.Mail(cfg.FromAddress); err != nil {
		return fmt.Errorf("sender refused: %w", err)
	}
	if err := c.Rcpt(msg.To); err != nil {
		return fmt.Errorf("recipient refused: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("send the message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	// The relay accepted the message; a failed QUIT changes nothing.
	_ = c.Quit()
	return nil
}

// ErrPasswordInClear refuses a user name and password without encryption.
var ErrPasswordInClear = errors.New("BoxShip does not send a password over an unencrypted connection: choose security \"starttls\" or \"tls\", or leave the user name empty")

// PasswordInClear reports a config that would send credentials without
// encryption to a relay that is not on localhost. Send refuses it (and so
// would net/smtp); the settings API refuses it up front.
func PasswordInClear(cfg Config) bool {
	return cfg.Security == SecurityNone && cfg.Username != "" && !isLocalhost(cfg.Host)
}

// chooseAuth picks PLAIN, or LOGIN for relays that offer only that. Both
// refuse to send the password over a connection that is not encrypted,
// unless the relay is on localhost.
func chooseAuth(c *smtp.Client, cfg Config) (smtp.Auth, error) {
	ok, mechs := c.Extension("AUTH")
	if !ok {
		return nil, errors.New("the mail server does not accept a user name and password here; leave the user name empty or change the security mode")
	}
	list := strings.Fields(strings.ToUpper(mechs))
	has := func(m string) bool {
		for _, v := range list {
			if v == m {
				return true
			}
		}
		return false
	}
	switch {
	case has("PLAIN"):
		return smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host), nil
	case has("LOGIN"):
		return &loginAuth{username: cfg.Username, password: cfg.Password, host: cfg.Host}, nil
	}
	return nil, errors.New("the mail server offers no sign-in method BoxShip supports (PLAIN or LOGIN)")
}

// loginAuth is the LOGIN mechanism with the same safety rule as
// smtp.PlainAuth: credentials only over TLS or to localhost, and only to
// the host they were configured for.
type loginAuth struct{ username, password, host string }

func isLocalhost(name string) bool {
	return name == "localhost" || name == "127.0.0.1" || name == "::1"
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalhost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	if server.Name != a.host {
		return "", nil, errors.New("wrong host name")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimRight(string(fromServer), ": ")) {
	case "username":
		return []byte(a.username), nil
	case "password":
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected sign-in prompt from the mail server")
}
