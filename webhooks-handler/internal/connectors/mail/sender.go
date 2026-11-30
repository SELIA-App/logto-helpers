package mail

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	netmail "net/mail"
	"net/smtp"
	"strings"
	"time"
)

const (
	dialTimeout = 15 * time.Second
	sendTimeout = 60 * time.Second
)

type Config struct {
	Host     string
	Port     string
	User     string
	Pass     string
	From     string
	Insecure bool
}

const boundary = "----=_connector_bridge_0001"

func wrapLines(s string, width int) string {
	if width <= 0 || len(s) <= width {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i += width {
		end := i + width
		if end > len(s) {
			end = len(s)
		}
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(s[i:end])
	}
	return b.String()
}

type loginAuth struct {
	username, password, host string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS && !isLocalHost(server.Name) {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch strings.ToLower(string(fromServer)) {
	case "username:":
		return []byte(a.username), nil
	case "password:":
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected LOGIN challenge: %q", fromServer)
	}
}

func isLocalHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func buildMessage(from, to, subject, plainBody, htmlBody string) string {
	plainEnc := wrapLines(base64.StdEncoding.EncodeToString([]byte(plainBody)), 76)
	htmlEnc := wrapLines(base64.StdEncoding.EncodeToString([]byte(htmlBody)), 76)
	return fmt.Sprintf(
		"From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=\"%s\"\r\n\r\n"+
			"--%s\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n\r\n"+
			"--%s\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n%s\r\n\r\n"+
			"--%s--\r\n",
		from, to, subject, boundary,
		boundary, plainEnc,
		boundary, htmlEnc,
		boundary,
	)
}

func Send(cfg Config, to, subject, plainBody, htmlBody string) error {
	addr := cfg.Host + ":" + cfg.Port
	envelope := cfg.From
	header := cfg.From
	if parsed, err := netmail.ParseAddress(cfg.From); err == nil {
		envelope = parsed.Address
		header = parsed.String()
	}
	msg := buildMessage(header, to, subject, plainBody, htmlBody)

	tlsConfig := &tls.Config{
		ServerName:         cfg.Host,
		InsecureSkipVerify: cfg.Insecure,
	}

	dialer := &net.Dialer{Timeout: dialTimeout}
	conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	if err != nil {
		return sendPlain(cfg.Host, addr, cfg.User, cfg.Pass, envelope, to, msg, cfg.Insecure)
	}
	return transmit(conn, cfg.Host, cfg.User, cfg.Pass, envelope, to, msg, false, cfg.Insecure)
}

// sendPlain dials without implicit TLS and upgrades via STARTTLS when offered.
func sendPlain(host, addr, user, pass string, from, to, msg string, insecure bool) error {
	conn, err := net.DialTimeout("tcp", addr, dialTimeout)
	if err != nil {
		return err
	}
	return transmit(conn, host, user, pass, from, to, msg, true, insecure)
}

func transmit(conn net.Conn, host, user, pass, from, to, msg string, tryStartTLS bool, insecure bool) error {
	if err := conn.SetDeadline(time.Now().Add(sendTimeout)); err != nil {
		conn.Close()
		return err
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer client.Close()

	if err := client.Hello("localhost"); err != nil {
		return err
	}

	if tryStartTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: host, InsecureSkipVerify: insecure}); err != nil {
				return err
			}
		}
	}
	if ok, mech := client.Extension("AUTH"); ok {
		var auth smtp.Auth
		switch {
		case strings.Contains(strings.ToUpper(mech), "PLAIN"):
			auth = smtp.PlainAuth(user, user, pass, host)
		case strings.Contains(strings.ToUpper(mech), "LOGIN"):
			auth = &loginAuth{username: user, password: pass, host: host}
		default:
			return fmt.Errorf("unsupported SMTP auth mechanisms: %q", mech)
		}
		if err := client.Auth(auth); err != nil {
			return err
		}
	}
	if err := client.Mail(from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := fmt.Fprint(w, msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}
