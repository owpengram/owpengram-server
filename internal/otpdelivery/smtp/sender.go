package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	stdmail "net/mail"
	stdsmtp "net/smtp"
	"net/textproto"
	"strings"
	"time"

	"telesrv/internal/otpdelivery"
)

type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	FromName string
	// AppName is the product name shown in the email subject/body (e.g.
	// "Your <AppName> login code"). Defaults to "telesrv" if empty, matching
	// this package's other defaults — callers should pass the same brand
	// name used elsewhere (e.g. Config.PublicAppName), or codes will read as
	// coming from "telesrv" regardless of the operator's own branding.
	AppName string
	TLSMode string
	Timeout time.Duration
	// Icon, when set, returns the server icon (raw bytes and a file extension
	// such as ".jpg"); the HTML part shows it inline next to AppName. It is
	// read on every send, so a new icon set in the admin panel applies at once.
	Icon func() (data []byte, ext string, ok bool)
}

type Sender struct {
	cfg Config
}

func New(cfg Config) *Sender {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	cfg.TLSMode = strings.ToLower(strings.TrimSpace(cfg.TLSMode))
	if cfg.TLSMode == "" {
		cfg.TLSMode = "starttls"
	}
	if strings.TrimSpace(cfg.From) == "" {
		cfg.From = cfg.Username
	}
	if strings.TrimSpace(cfg.AppName) == "" {
		cfg.AppName = "telesrv"
	}
	return &Sender{cfg: cfg}
}

func (s *Sender) Deliver(ctx context.Context, req otpdelivery.Request) (otpdelivery.Result, error) {
	if err := req.Validate(time.Now()); err != nil {
		return otpdelivery.Result{}, err
	}
	if req.Channel != otpdelivery.ChannelEmail {
		return otpdelivery.Result{}, fmt.Errorf("smtp cannot deliver channel %q", req.Channel)
	}
	ttl := time.Until(req.ExpiresAt)
	var logo *inlineImage
	if s.cfg.Icon != nil {
		if data, ext, ok := s.cfg.Icon(); ok && len(data) > 0 && len(data) <= maxInlineIconBytes {
			if ct := mime.TypeByExtension(strings.ToLower(ext)); strings.HasPrefix(ct, "image/") {
				logo = &inlineImage{contentType: ct, ext: strings.ToLower(ext), data: data}
			}
		}
	}
	subject, text, html := emailContent(s.cfg.AppName, req.Purpose, req.Code, ttl, logo != nil)
	if err := s.send(ctx, req.Recipient, subject, text, html, logo); err != nil {
		return otpdelivery.Result{}, err
	}
	return otpdelivery.Result{}, nil
}

func (s *Sender) send(ctx context.Context, to, subject, text, html string, logo *inlineImage) error {
	if strings.TrimSpace(s.cfg.Host) == "" {
		return fmt.Errorf("smtp host is empty")
	}
	from := strings.TrimSpace(s.cfg.From)
	if from == "" {
		return fmt.Errorf("smtp from is empty")
	}
	if _, err := stdmail.ParseAddress(to); err != nil {
		return fmt.Errorf("parse recipient: %w", err)
	}
	fromAddr := from
	if s.cfg.FromName != "" {
		fromAddr = (&stdmail.Address{Name: s.cfg.FromName, Address: from}).String()
	}
	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
	var d net.Dialer
	d.Timeout = s.cfg.Timeout
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("dial smtp: %w", err)
	}
	defer conn.Close()

	mode := strings.ToLower(strings.TrimSpace(s.cfg.TLSMode))
	var c *stdsmtp.Client
	if mode == "tls" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("smtp tls handshake: %w", err)
		}
		c, err = stdsmtp.NewClient(tlsConn, s.cfg.Host)
	} else {
		c, err = stdsmtp.NewClient(conn, s.cfg.Host)
	}
	if err != nil {
		return fmt.Errorf("new smtp client: %w", err)
	}
	defer c.Close()
	if mode == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp starttls: %w", err)
			}
		} else {
			return fmt.Errorf("smtp server does not support STARTTLS")
		}
	}
	if s.cfg.Username != "" {
		if err := c.Auth(stdsmtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("smtp mail from: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("smtp rcpt: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	msg := buildMessage(fromAddr, to, subject, text, html, logo)
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp close data: %w", err)
	}
	return c.Quit()
}

// maxInlineIconBytes bounds the icon attached to every code email.
const maxInlineIconBytes = 256 << 10

// inlineImage is the server icon sent inside the message, referenced from
// the HTML part as cid:logoContentID.
type inlineImage struct {
	contentType string
	ext         string
	data        []byte
}

// buildMessage is a multipart/alternative message: the plain-text part for
// clients without HTML, then the HTML part, wrapped with the inline icon in
// multipart/related when there is one. Text is quoted-printable and the icon
// base64 in 76-column lines, which keeps every line within SMTP's 998-octet
// limit. html == "" sends text only.
func buildMessage(from, to, subject, text, html string, logo *inlineImage) []byte {
	var b bytes.Buffer
	b.WriteString("From: " + from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	if html == "" {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
		b.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		writeQuotedPrintable(&b, text)
		return b.Bytes()
	}
	alt := multipart.NewWriter(&b)
	b.WriteString("Content-Type: multipart/alternative; boundary=" + alt.Boundary() + "\r\n\r\n")
	w, _ := alt.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=utf-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	writeQuotedPrintable(w, text)
	if logo == nil {
		w, _ = alt.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"text/html; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		writeQuotedPrintable(w, html)
	} else {
		var related bytes.Buffer
		rel := multipart.NewWriter(&related)
		hw, _ := rel.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {"text/html; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		writeQuotedPrintable(hw, html)
		iw, _ := rel.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {logo.contentType},
			"Content-Transfer-Encoding": {"base64"},
			"Content-ID":                {"<" + logoContentID + ">"},
			"Content-Disposition":       {`inline; filename="icon` + logo.ext + `"`},
		})
		writeBase64Lines(iw, logo.data)
		_ = rel.Close()
		w, _ = alt.CreatePart(textproto.MIMEHeader{
			"Content-Type": {`multipart/related; type="text/html"; boundary=` + rel.Boundary()},
		})
		_, _ = w.Write(related.Bytes())
	}
	_ = alt.Close()
	return b.Bytes()
}

func writeQuotedPrintable(w io.Writer, body string) {
	qp := quotedprintable.NewWriter(w)
	_, _ = qp.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n")))
	_ = qp.Close()
}

func writeBase64Lines(w io.Writer, data []byte) {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 76 {
		_, _ = io.WriteString(w, enc[:76]+"\r\n")
		enc = enc[76:]
	}
	_, _ = io.WriteString(w, enc+"\r\n")
}

func humanTTL(ttl time.Duration) string {
	if ttl <= 0 {
		return "a short time"
	}
	// Network and processing time can shave sub-second precision off an exact
	// configured TTL. Round up so a five-minute code is not rendered as 4m59s.
	ttl = ttl.Round(time.Second)
	if ttl%time.Minute == 0 {
		minutes := int(ttl / time.Minute)
		if minutes == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", minutes)
	}
	return ttl.String()
}
