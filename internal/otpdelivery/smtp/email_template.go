package smtp

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode/utf8"

	"telesrv/internal/otpdelivery"
)

// emailText is what one code email says, by purpose. The code itself is shown
// once, large and on its own, so it is easy to read and to select: mail apps
// select it whole on a tap (`user-select: all`), and the subject starts with
// it, which is where iOS/macOS Mail and Gmail look for a code to offer
// "Copy code" / AutoFill from the notification.
type emailText struct {
	Subject string
	Title   string
	Lead    string
}

func emailTextFor(appName string, purpose otpdelivery.Purpose, code string) emailText {
	switch purpose {
	case otpdelivery.PurposeLoginEmailSetup:
		return emailText{
			Subject: fmt.Sprintf("%s is your %s email confirmation code", code, appName),
			Title:   "Confirm your login email",
			Lead:    fmt.Sprintf("Enter this code in %s to use this address as your login email.", appName),
		}
	case otpdelivery.PurposeLoginEmailChange:
		return emailText{
			Subject: fmt.Sprintf("%s is your %s email confirmation code", code, appName),
			Title:   "Confirm your new login email",
			Lead:    fmt.Sprintf("Enter this code in %s to switch your login email to this address.", appName),
		}
	case otpdelivery.PurposePasswordRecovery:
		return emailText{
			Subject: fmt.Sprintf("%s is your %s password recovery code", code, appName),
			Title:   "Reset your password",
			Lead:    fmt.Sprintf("Enter this code in %s to reset your two-step verification password.", appName),
		}
	case otpdelivery.PurposeChangePhone, otpdelivery.PurposeConfirmPhone:
		return emailText{
			Subject: fmt.Sprintf("%s is your %s confirmation code", code, appName),
			Title:   "Your confirmation code",
			Lead:    fmt.Sprintf("Enter this code in %s to confirm the change.", appName),
		}
	default:
		return emailText{
			Subject: fmt.Sprintf("%s is your %s login code", code, appName),
			Title:   "Your login code",
			Lead:    fmt.Sprintf("Enter this code in %s to sign in.", appName),
		}
	}
}

// emailContent builds the code email: its subject, a plain-text part and an
// HTML part (multipart/alternative), branded with the operator's configured
// product name (Config.AppName).
func emailContent(appName string, purpose otpdelivery.Purpose, code string, ttl time.Duration) (subject, text, html string) {
	t := emailTextFor(appName, purpose, code)
	expires := humanTTL(ttl)
	warning := fmt.Sprintf("Never share this code with anyone. %s will never ask you for it.", appName)
	ignore := "If you didn't request this code, you can safely ignore this email — no one can sign in without it."

	text = fmt.Sprintf("%s\n\n%s\n\n    %s\n\nThis code expires in %s.\n\n%s\n%s\n", t.Title, t.Lead, code, expires, warning, ignore)

	var b bytes.Buffer
	if err := emailHTML.Execute(&b, map[string]any{
		"AppName": appName,
		"Initial": appInitial(appName),
		"Title":   t.Title,
		"Lead":    t.Lead,
		"Code":    code,
		"Expires": expires,
		"Warning": warning,
		"Ignore":  ignore,
		"Year":    time.Now().UTC().Year(),
	}); err != nil {
		// The template is fixed and its data are strings: this cannot fail at
		// run time; the plain-text part still goes out if it ever did.
		return t.Subject, text, ""
	}
	return t.Subject, text, b.String()
}

func appInitial(appName string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(appName))
	if r == utf8.RuneError {
		return "•"
	}
	return strings.ToUpper(string(r))
}

// emailHTML is table-based with inline styles: the layout mail clients
// (Gmail, Outlook, Apple Mail) all render alike. Dark mode: the card keeps its
// own colours (`color-scheme: light dark` lets Apple Mail and others switch
// to the dark rules below; clients that invert colours get a readable card
// either way).
var emailHTML = template.Must(template.New("email").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<meta name="supported-color-schemes" content="light dark">
<title>{{.Title}}</title>
<style>
  :root { color-scheme: light dark; supported-color-schemes: light dark; }
  body { margin: 0; padding: 0; }
  .code { -webkit-user-select: all; user-select: all; }
  @media (prefers-color-scheme: dark) {
    .bg { background: #0B1220 !important; }
    .card { background: #131C2E !important; border-color: #22304A !important; }
    .title { color: #F1F5F9 !important; }
    .text { color: #B6C2D4 !important; }
    .muted { color: #7F8DA3 !important; }
    .codebox { background: #0B1220 !important; border-color: #2B4A66 !important; }
    .code { color: #7DD3FC !important; }
    .rule { border-color: #22304A !important; }
  }
  @media (max-width: 480px) {
    .card { padding: 28px 20px !important; }
    .code { font-size: 34px !important; letter-spacing: 6px !important; }
  }
</style>
</head>
<body class="bg" style="margin:0;padding:0;background:#EEF2F7;">
<div style="display:none;max-height:0;overflow:hidden;opacity:0;mso-hide:all;">{{.Code}} — {{.Lead}}&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;&#8199;&#847;</div>
<table role="presentation" class="bg" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#EEF2F7;">
<tr><td align="center" style="padding:40px 16px;">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:480px;">
  <tr><td align="center" style="padding:0 0 20px 0;">
    <table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
      <td width="40" height="40" align="center" valign="middle" style="width:40px;height:40px;border-radius:12px;background:#38BDF8;background-image:linear-gradient(135deg,#38BDF8,#2563EB);color:#FFFFFF;font:700 20px/40px -apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">{{.Initial}}</td>
      <td style="padding-left:12px;font:700 20px/1 -apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#0B1220;" class="title">{{.AppName}}</td>
    </tr></table>
  </td></tr>
  <tr><td class="card" style="background:#FFFFFF;border:1px solid #E2E8F0;border-radius:20px;padding:36px 32px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
    <h1 class="title" style="margin:0 0 10px 0;font-size:22px;line-height:1.3;font-weight:700;color:#0B1220;">{{.Title}}</h1>
    <p class="text" style="margin:0 0 24px 0;font-size:15px;line-height:1.55;color:#475569;">{{.Lead}}</p>
    <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0">
    <tr><td align="center" class="codebox" style="background:#F0F9FF;border:1px dashed #7DD3FC;border-radius:14px;padding:22px 12px;">
      <div class="code" style="-webkit-user-select:all;user-select:all;font-family:'SF Mono',SFMono-Regular,Menlo,Consolas,'Liberation Mono',monospace;font-size:40px;line-height:1.1;font-weight:700;letter-spacing:10px;color:#0369A1;padding-left:10px;">{{.Code}}</div>
      <div class="muted" style="margin-top:10px;font-size:12px;line-height:1.4;color:#64748B;">Double-click or long-press the code to copy it</div>
    </td></tr>
    </table>
    <p class="text" style="margin:24px 0 0 0;font-size:14px;line-height:1.55;color:#475569;">This code expires in <strong>{{.Expires}}</strong>.</p>
    <hr class="rule" style="border:0;border-top:1px solid #E2E8F0;margin:24px 0;">
    <p class="muted" style="margin:0 0 8px 0;font-size:13px;line-height:1.55;color:#64748B;">🔒 {{.Warning}}</p>
    <p class="muted" style="margin:0;font-size:13px;line-height:1.55;color:#64748B;">{{.Ignore}}</p>
  </td></tr>
  <tr><td align="center" class="muted" style="padding:20px 8px 0 8px;font:12px/1.5 -apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#94A3B8;">
    Sent by {{.AppName}} because a code was requested for this address.<br>© {{.Year}} {{.AppName}}
  </td></tr>
  </table>
</td></tr>
</table>
</body>
</html>
`))
