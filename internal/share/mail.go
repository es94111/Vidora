package share

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/smtp"
	"os"
	"strconv"
	"strings"
	"time"
)

// Mailer delivers one plain-text message. It is an interface so tests, and any
// deployment without SMTP, never open a socket: the Python contract only needs
// "sent" versus "unknown", and a transport error must stay indistinguishable
// from an accepted-then-timed-out message.
type Mailer interface {
	Send(to, subject, body string) error
}

// SMTPConfig is the validated VIDORA_SMTP_* configuration.
type SMTPConfig struct {
	Host     string
	Port     int
	Sender   string
	Security string
	Username string
	Password string
}

// SMTPConfigFromEnv mirrors vidora.sharing._smtp_config, including its refusal
// to run with only half the credentials.
func SMTPConfigFromEnv() (SMTPConfig, error) {
	host := strings.TrimSpace(os.Getenv("VIDORA_SMTP_HOST"))
	sender := strings.TrimSpace(os.Getenv("VIDORA_SMTP_FROM"))
	security := strings.ToLower(strings.TrimSpace(os.Getenv("VIDORA_SMTP_SECURITY")))
	if security == "" {
		security = "starttls"
	}
	rawPort := strings.TrimSpace(os.Getenv("VIDORA_SMTP_PORT"))
	port := 587
	if security == "ssl" {
		port = 465
	}
	if rawPort != "" {
		parsed, err := strconv.Atoi(rawPort)
		if err != nil {
			return SMTPConfig{}, errors.New("SMTP configuration is incomplete")
		}
		port = parsed
	}
	username := strings.TrimSpace(os.Getenv("VIDORA_SMTP_USERNAME"))
	password := os.Getenv("VIDORA_SMTP_PASSWORD")
	incomplete := errors.New("SMTP configuration is incomplete")
	if host == "" || strings.ContainsAny(host, " \t\r\n") ||
		(security != "starttls" && security != "ssl") || port < 1 || port > 65535 {
		return SMTPConfig{}, incomplete
	}
	if (username == "") != (password == "") {
		return SMTPConfig{}, incomplete
	}
	// The sender goes through the same address validator as a recipient, so a
	// header-injection attempt cannot reach the SMTP layer.
	from, err := Email(sender)
	if err != nil {
		return SMTPConfig{}, incomplete
	}
	return SMTPConfig{Host: host, Port: port, Sender: from, Security: security,
		Username: username, Password: password}, nil
}

// EmailAvailable reports whether change notifications can be sent at all.
func EmailAvailable() bool {
	_, err := SMTPConfigFromEnv()
	return err == nil
}

// SMTPSender is the production Mailer.
type SMTPSender struct{ Config SMTPConfig }

// Send delivers one message with a ten second timeout, like the Python client.
func (s SMTPSender) Send(to, subject, body string) error {
	address := net.JoinHostPort(s.Config.Host, strconv.Itoa(s.Config.Port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	var connection net.Conn
	var err error
	if s.Config.Security == "ssl" {
		// ssl（預設 port 465）是隱式 SMTPS：連線本身就必須是 TLS，
		// 明文 TCP 連上標準 SMTPS 埠會兩端互等到逾時。
		connection, err = tls.DialWithDialer(dialer, "tcp", address,
			&tls.Config{ServerName: s.Config.Host, MinVersion: tls.VersionTLS12})
	} else {
		connection, err = dialer.Dial("tcp", address)
	}
	if err != nil {
		return err
	}
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	client, err := smtp.NewClient(connection, s.Config.Host)
	if err != nil {
		_ = connection.Close()
		return err
	}
	defer client.Close()
	if s.Config.Security == "starttls" {
		if err := client.StartTLS(&tls.Config{ServerName: s.Config.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if s.Config.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.Config.Username, s.Config.Password, s.Config.Host)); err != nil {
			return err
		}
	}
	if err := client.Mail(s.Config.Sender); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	message := "From: " + s.Config.Sender + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: " + mimeText(subject) + "\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=\"utf-8\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		wrapBase64(base64.StdEncoding.EncodeToString([]byte(body))) + "\r\n"
	if _, err := writer.Write([]byte(message)); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// mimeText keeps a subject on one header line and ASCII-safe.
func mimeText(value string) string {
	escaped := strings.ReplaceAll(value, "\r", " ")
	escaped = strings.ReplaceAll(escaped, "\n", " ")
	if isASCII(escaped) {
		return escaped
	}
	return "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(escaped)) + "?="
}

func isASCII(value string) bool {
	for index := 0; index < len(value); index++ {
		if value[index] > 127 {
			return false
		}
	}
	return true
}

func wrapBase64(value string) string {
	if len(value) <= 76 {
		return value
	}
	var builder strings.Builder
	for index := 0; index < len(value); index += 76 {
		end := index + 76
		if end > len(value) {
			end = len(value)
		}
		builder.WriteString(value[index:end])
		builder.WriteString("\r\n")
	}
	return strings.TrimSuffix(builder.String(), "\r\n")
}

// tokenHex is secrets.token_hex(16) for password salts and challenge codes.
func tokenHex(size int) string {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	return hex.EncodeToString(raw)
}

// tokenURLSafe is secrets.token_urlsafe(size).
func tokenURLSafe(size int) string {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
