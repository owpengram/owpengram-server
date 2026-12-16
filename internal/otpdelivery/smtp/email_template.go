package smtp

import (
	"bytes"
	"fmt"
	"html/template"
	"time"

	"telesrv/internal/otpdelivery"
)

// logoContentID is the Content-ID of the server icon attached inline to the
// HTML part (multipart/related): mail apps show it without loading anything
// from the network.
const logoContentID = "server-icon@telesrv"

// emailText is what one code email says, by purpose. The subject starts with
// the code, which is where iOS/macOS Mail and Gmail look for a code to offer
// "Copy code" / AutoFill from the notification; in the body the code stands
// alone in its box, so a tap or a double-click selects exactly the code.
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
// HTML part, branded with the operator's configured product name
// (Config.AppName). withLogo puts the inline server icon (logoContentID) in
// the HTML header.
func emailContent(appName string, purpose otpdelivery.Purpose, code string, ttl time.Duration, withLogo bool) (subject, text, html string) {
	t := emailTextFor(appName, purpose, code)
	expires := humanTTL(ttl)
	note := "Don't share this code with anyone. If you didn't request it, you can ignore this email."

	text = fmt.Sprintf("%s\n\n%s It expires in %s.\n\n    %s\n\n%s\n\n-- \n%s\n", t.Title, t.Lead, expires, code, note, appName)

	var logo template.URL
	if withLogo {
		logo = template.URL("cid:" + logoContentID)
	}
	var b bytes.Buffer
	if err := emailHTML.Execute(&b, map[string]any{
		"AppName": appName,
		"Logo":    logo,
		"Title":   t.Title,
		"Lead":    t.Lead,
		"Code":    code,
		"Expires": expires,
		"Note":    note,
	}); err != nil {
		// The template is fixed and its data are strings: this cannot fail at
		// run time; the plain-text part still goes out if it ever did.
		return t.Subject, text, ""
	}
	return t.Subject, text, b.String()
}

// emailHTML follows the project website's look: its dark palette, a quiet
// card, the server's own icon and name, the code in one calm box. Table
// layout with inline styles, which Gmail, Outlook and Apple Mail render alike;
// the page declares itself dark so clients don't invert it.
var emailHTML = template.Must(template.New("email").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark">
<meta name="supported-color-schemes" content="dark">
<title>{{.Title}}</title>
<style>
  :root { color-scheme: dark; supported-color-schemes: dark; }
  body { margin: 0; padding: 0; }
  @media (max-width: 520px) {
    .card { padding: 28px 22px !important; }
    .code { font-size: 30px !important; letter-spacing: 5px !important; }
  }
</style>
</head>
<body style="margin:0;padding:0;background:#08080E;">
<div style="display:none;max-height:0;overflow:hidden;opacity:0;mso-hide:all;">{{.Code}} — {{.Lead}}</div>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#08080E;">
<tr><td align="center" style="padding:40px 16px;">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:520px;font-family:'Plus Jakarta Sans',-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <tr><td style="padding:0 4px 24px 4px;">
    <table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
      {{if .Logo}}<td valign="middle" style="padding-right:12px;"><img src="{{.Logo}}" width="36" height="36" alt="" style="display:block;width:36px;height:36px;border-radius:10px;border:0;"></td>{{end}}
      <td valign="middle" style="font-size:17px;font-weight:700;letter-spacing:-0.01em;color:#F8FAFC;">{{.AppName}}</td>
    </tr></table>
  </td></tr>
  <tr><td class="card" style="background:#12121A;border:1px solid #222228;border-radius:18px;padding:36px 36px 32px 36px;">
    <div style="font-size:24px;line-height:1.25;font-weight:700;letter-spacing:-0.02em;color:#F8FAFC;">{{.Title}}</div>
    <div style="padding-top:10px;font-size:15px;line-height:1.6;color:#A8B4C4;">{{.Lead}}</div>
    <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin-top:28px;"><tr>
      <td align="center" style="background:#181822;border:1px solid #2E2E36;border-radius:12px;padding:22px 12px;">
        <span class="code" style="font-family:'SF Mono',SFMono-Regular,Menlo,Consolas,'Liberation Mono',monospace;font-size:36px;line-height:1;font-weight:700;letter-spacing:8px;color:#7DB4FF;-webkit-user-select:all;user-select:all;">{{.Code}}</span>
      </td>
    </tr></table>
    <div style="padding-top:20px;font-size:14px;line-height:1.6;color:#A8B4C4;">This code expires in {{.Expires}}.</div>
    <div style="margin-top:24px;padding-top:20px;border-top:1px solid #222228;font-size:13px;line-height:1.6;color:#7B8798;">{{.Note}}</div>
  </td></tr>
  <tr><td align="center" style="padding:20px 4px 0 4px;font-size:12px;line-height:1.5;color:#5A6474;">{{.AppName}}</td></tr>
  </table>
</td></tr>
</table>
</body>
</html>
`))
