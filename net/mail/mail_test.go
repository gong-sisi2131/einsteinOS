package mail

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

// a TLS SMTP server on 127.0.0.1 that takes one message and hands back what it was sent
func fakeServer(t *testing.T, user, pass string) (addr string, got chan string) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got = make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { c.Write([]byte(s + "\r\n")) }
		say("220 fake")
		var log strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				got <- log.String()
				return
			}
			line = strings.TrimRight(line, "\r\n")
			log.WriteString(line + "\n")
			switch {
			case strings.HasPrefix(line, "EHLO"):
				say("250-fake\r\n250 AUTH PLAIN")
			case strings.HasPrefix(line, "AUTH PLAIN "):
				b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(line, "AUTH PLAIN "))
				if string(b) == "\x00"+user+"\x00"+pass {
					say("235 ok")
				} else {
					say("535 bad")
				}
			case line == "*": // the client cancelling a refused login
				say("501 cancelled")
			case strings.HasPrefix(line, "MAIL"), strings.HasPrefix(line, "RCPT"):
				say("250 ok")
			case line == "DATA":
				say("354 go")
				for {
					l, _ := r.ReadString('\n')
					log.WriteString(l)
					if l == ".\r\n" {
						break
					}
				}
				say("250 queued")
			case line == "QUIT":
				say("221 bye")
				got <- log.String()
				return
			}
		}
	}()
	return ln.Addr().String(), got
}

func TestSendLogsInAndDeliversAUTF8Message(t *testing.T) {
	addr, got := fakeServer(t, "me@163.com", "code")
	c := Config{Addr: addr, User: "me@163.com", Pass: "code", To: "me@163.com", TLS: &tls.Config{InsecureSkipVerify: true}}
	if err := Send(c, "南宁麻将 第1局", "seat 2 胡 on 9s\n"); err != nil {
		t.Fatal(err)
	}
	log := <-got
	for _, want := range []string{"MAIL FROM:<me@163.com>", "RCPT TO:<me@163.com>", "Subject: =?utf-8?b?", "charset=utf-8"} {
		if !strings.Contains(log, want) {
			t.Fatalf("server saw no %q in:\n%s", want, log)
		}
	}
	body := log[strings.Index(log, "base64\r\n\r\n")+len("base64\r\n\r\n"):]
	body = strings.ReplaceAll(body[:strings.Index(body, ".\r\n")], "\r\n", "")
	b, _ := base64.StdEncoding.DecodeString(body)
	if string(b) != "seat 2 胡 on 9s\n" {
		t.Fatalf("body %q", b)
	}
}

func TestSendSaysWhenTheLoginIsRefused(t *testing.T) {
	addr, _ := fakeServer(t, "me@163.com", "code")
	c := Config{Addr: addr, User: "me@163.com", Pass: "wrong", To: "me@163.com", TLS: &tls.Config{InsecureSkipVerify: true}}
	if err := Send(c, "s", "b"); err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("err %v", err)
	}
}

func TestNoAccountNoMail(t *testing.T) {
	t.Setenv("EINSTEINOS_SMTP_USER", "")
	t.Setenv("EINSTEINOS_SMTP_PASS", "")
	if _, ok := FromEnv(); ok {
		t.Fatal("mail on without an account")
	}
	t.Setenv("EINSTEINOS_SMTP_USER", "me@163.com")
	t.Setenv("EINSTEINOS_SMTP_PASS", "x")
	c, ok := FromEnv()
	if !ok || c.To != "me@163.com" || c.Addr != "smtp.163.com:465" {
		t.Fatalf("%+v %v", c, ok)
	}
}
