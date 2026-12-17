// Package mail sends einsteinOS's reports by SMTP over TLS (port 465, as smtp.163.com serves it).
// The account comes from the environment the way einsteinOS's other credentials do, never from the
// repository:
//
//	EINSTEINOS_SMTP_USER   the sending address (and login), e.g. dogechat@163.com
//	EINSTEINOS_SMTP_PASS   its SMTP authorization code (not the mailbox password)
//	EINSTEINOS_MAIL_TO     where reports go; default the sending address
//	EINSTEINOS_SMTP_ADDR   host:port; default smtp.163.com:465
package mail

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

type Config struct {
	Addr, User, Pass, To string
	TLS                  *tls.Config // nil: verify the server as usual
	Timeout              time.Duration
}

// FromEnv reads the account; ok false when no user or pass is set (mail stays off).
func FromEnv() (Config, bool) {
	c := Config{Addr: os.Getenv("EINSTEINOS_SMTP_ADDR"), User: os.Getenv("EINSTEINOS_SMTP_USER"),
		Pass: os.Getenv("EINSTEINOS_SMTP_PASS"), To: os.Getenv("EINSTEINOS_MAIL_TO")}
	if c.Addr == "" {
		c.Addr = "smtp.163.com:465"
	}
	if c.To == "" {
		c.To = c.User
	}
	return c, c.User != "" && c.Pass != ""
}

// Message builds the RFC 5322 text: UTF-8 subject and body, base64.
func Message(from, to, subject, body string, at time.Time) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\n", from, to,
		mime.BEncoding.Encode("utf-8", subject), at.Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return []byte(b.String())
}

// Send delivers one message.
func Send(c Config, subject, body string) error {
	if c.User == "" || c.Pass == "" {
		return errors.New("mail: no account (EINSTEINOS_SMTP_USER / EINSTEINOS_SMTP_PASS)")
	}
	host, _, err := net.SplitHostPort(c.Addr)
	if err != nil {
		return err
	}
	tc := c.TLS
	if tc == nil {
		tc = &tls.Config{ServerName: host}
	}
	to := c.Timeout
	if to == 0 {
		to = 30 * time.Second
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: to}, "tcp", c.Addr, tc)
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	conn.SetDeadline(time.Now().Add(to))
	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("mail: %w", err)
	}
	defer cl.Close()
	if err := cl.Auth(smtp.PlainAuth("", c.User, c.Pass, host)); err != nil {
		return fmt.Errorf("mail: login: %w", err)
	}
	if err := cl.Mail(c.User); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	if err := cl.Rcpt(c.To); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	if _, err := w.Write(Message(c.User, c.To, subject, body, time.Now())); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	return cl.Quit()
}
