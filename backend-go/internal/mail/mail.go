// Package mail sends plain-text email over SMTP (STARTTLS when the server offers it, e.g. port 587).
package mail

import (
	"cmp"
	"crypto/tls"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"
)

const (
	dialTimeout = 10 * time.Second
	sendTimeout = 15 * time.Second
)

type Sender struct {
	host, port, user, pass, from string
}

// FromEnv returns nil when SMTP_HOST is unset, meaning "no email configured".
func FromEnv() *Sender {
	host := os.Getenv("SMTP_HOST")
	if host == "" {
		return nil
	}
	return &Sender{
		host: host,
		port: cmp.Or(os.Getenv("SMTP_PORT"), "587"),
		user: os.Getenv("SMTP_USER"),
		pass: os.Getenv("SMTP_PASS"),
		from: cmp.Or(os.Getenv("SMTP_FROM"), os.Getenv("SMTP_USER")),
	}
}

// Send mails body to one address with bounded dial and session timeouts.
// Callers pass a validated address and a constant subject, and CR/LF are stripped anyway
// so nothing can inject extra headers.
func (s *Sender) Send(to, subject, body string) error {
	clean := strings.NewReplacer("\r", "", "\n", "")
	cleanTo := clean.Replace(to)
	msg := "From: " + clean.Replace(s.from) + "\r\n" +
		"To: " + cleanTo + "\r\n" +
		"Subject: " + clean.Replace(subject) + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n" + body
	var a smtp.Auth
	if s.user != "" {
		a = smtp.PlainAuth("", s.user, s.pass, s.host)
	}
	// The header may carry a display name ("FeedingHands <no-reply@x.org>"); the envelope needs the bare address.
	envelope := s.from
	if addr, err := mail.ParseAddress(s.from); err == nil {
		envelope = addr.Address
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(s.host, s.port), dialTimeout)
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(sendTimeout))

	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer c.Close()

	if err := c.Hello("localhost"); err != nil {
		return err
	}
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: s.host}); err != nil {
			return err
		}
	}
	if a != nil {
		if err := c.Auth(a); err != nil {
			return err
		}
	}
	if err := c.Mail(envelope); err != nil {
		return err
	}
	if err := c.Rcpt(cleanTo); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(msg)); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
