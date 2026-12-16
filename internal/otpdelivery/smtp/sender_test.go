package smtp

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	stdmail "net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"telesrv/internal/otpdelivery"
)

func TestSenderRejectsNonEmailChannelBeforeDial(t *testing.T) {
	sender := New(Config{Host: "smtp.example.test", Port: 25, From: "noreply@example.test"})
	_, err := sender.Deliver(context.Background(), otpdelivery.Request{
		DeliveryID: "otp_sms",
		Purpose:    otpdelivery.PurposeLoginSMS,
		Channel:    otpdelivery.ChannelSMS,
		Recipient:  "15550001001",
		Code:       "12345",
		ExpiresAt:  time.Now().Add(time.Minute),
	})
	if err == nil || !strings.Contains(err.Error(), "cannot deliver") {
		t.Fatalf("err = %v", err)
	}
}

func TestHumanTTLRoundsNetworkSkew(t *testing.T) {
	if got := humanTTL(5*time.Minute - 200*time.Millisecond); got != "5 minutes" {
		t.Fatalf("humanTTL = %q", got)
	}
}

// TestEmailContentUsesConfiguredAppName asserts the login-code email is
// branded with the operator's configured product name, not the package's
// internal "telesrv" fallback, and starts its subject with the code (where
// mail apps look for one to offer "Copy code").
func TestEmailContentUsesConfiguredAppName(t *testing.T) {
	subject, text, html := emailContent("OwpenGram", otpdelivery.PurposeLoginEmail, "12345", 5*time.Minute, false)
	if subject != "12345 is your OwpenGram login code" {
		t.Fatalf("subject = %q", subject)
	}
	for name, body := range map[string]string{"text": text, "html": html} {
		if !strings.Contains(body, "12345") || !strings.Contains(body, "OwpenGram") || !strings.Contains(body, "5 minutes") {
			t.Fatalf("%s part misses the code, app name or expiry: %q", name, body)
		}
		if strings.Contains(body, "telesrv") {
			t.Fatalf("%s part mentions telesrv", name)
		}
	}
	if strings.Contains(subject, "telesrv") {
		t.Fatalf("subject mentions telesrv: %q", subject)
	}
}

func TestEmailContentEscapesAppNameInHTML(t *testing.T) {
	_, _, html := emailContent("<b>Evil</b> & Co", otpdelivery.PurposeLoginEmail, "12345", time.Minute, false)
	if strings.Contains(html, "<b>Evil</b>") {
		t.Fatalf("app name not escaped in html")
	}
	if !strings.Contains(html, "&lt;b&gt;Evil&lt;/b&gt; &amp; Co") {
		t.Fatalf("escaped app name missing")
	}
}

func TestEmailContentByPurpose(t *testing.T) {
	cases := map[otpdelivery.Purpose]string{
		otpdelivery.PurposeLoginEmail:       "login code",
		otpdelivery.PurposeLoginEmailSetup:  "email confirmation code",
		otpdelivery.PurposeLoginEmailChange: "email confirmation code",
		otpdelivery.PurposePasswordRecovery: "password recovery code",
	}
	for purpose, want := range cases {
		subject, _, _ := emailContent("OwpenGram", purpose, "777777", time.Minute, false)
		if !strings.HasPrefix(subject, "777777 is your OwpenGram ") || !strings.HasSuffix(subject, want) {
			t.Fatalf("%s: subject = %q", purpose, subject)
		}
	}
}

func TestBuildMessageIsMultipartAlternative(t *testing.T) {
	subject, text, html := emailContent("OwpenGram", otpdelivery.PurposeLoginEmail, "12345", 5*time.Minute, false)
	raw := buildMessage("OwpenGram <noreply@example.test>", "user@example.test", subject, text, html, nil)
	msg, err := stdmail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	mediaType, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" {
		t.Fatalf("content type = %q (%v)", msg.Header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	var types []string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		body, err := io.ReadAll(part) // NextPart decodes quoted-printable
		if err != nil {
			t.Fatalf("read part: %v", err)
		}
		if !strings.Contains(string(body), "12345") {
			t.Fatalf("part %s misses the code", part.Header.Get("Content-Type"))
		}
		types = append(types, strings.SplitN(part.Header.Get("Content-Type"), ";", 2)[0])
	}
	if strings.Join(types, ",") != "text/plain,text/html" {
		t.Fatalf("parts = %v", types)
	}
	for _, line := range strings.Split(string(raw), "\r\n") {
		if len(line) > 998 {
			t.Fatalf("line longer than 998 octets")
		}
	}
	if dir := os.Getenv("OWPG_EMAIL_PREVIEW_DIR"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "login-email.html"), []byte(html), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "login-email.eml"), raw, 0o644)
	}
}

// TestNewDefaultsAppNameToTelesrvWhenUnset asserts the package's own
// self-contained fallback (used only if a caller forgets to pass AppName)
// still works, mirroring FromName/TLSMode/Timeout's existing defaulting.
func TestNewDefaultsAppNameToTelesrvWhenUnset(t *testing.T) {
	sender := New(Config{Host: "smtp.example.test", Port: 25, From: "noreply@example.test"})
	if sender.cfg.AppName != "telesrv" {
		t.Fatalf("cfg.AppName = %q, want default %q", sender.cfg.AppName, "telesrv")
	}
}
