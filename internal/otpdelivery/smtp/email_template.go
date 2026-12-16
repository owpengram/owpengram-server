package smtp

import (
	"bytes"
	"fmt"
	"html/template"
	"time"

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
	note := "Don't share this code with anyone. If you didn't request it, you can ignore this email."

	text = fmt.Sprintf("%s\n\n%s It expires in %s.\n\n    %s\n\n%s\n\n-- \n%s\n", t.Title, t.Lead, expires, code, note, appName)

	var b bytes.Buffer
	if err := emailHTML.Execute(&b, map[string]any{
		"AppName": appName,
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

// emailHTML is deliberately plain: the app's name, a title, one line of text,
// the code in a quiet box, and a short note. Table layout with inline styles,
// which Gmail, Outlook and Apple Mail all render alike; `color-scheme` lets
// clients that support it switch to the dark rules.
var emailHTML = template.Must(template.New("email").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<meta name="supported-color-schemes" content="light dark">
<title>{{.Title}}</title>
<style>
  body { margin: 0; padding: 0; }
  @media (prefers-color-scheme: dark) {
    .bg { background: #17181C !important; }
    .fg { color: #EDEEF0 !important; }
    .sub { color: #A1A4AB !important; }
    .codebox { background: #24262B !important; }
    .rule { border-color: #2E3036 !important; }
  }
</style>
</head>
<body class="bg" style="margin:0;padding:0;background:#FFFFFF;">
<div style="display:none;max-height:0;overflow:hidden;opacity:0;mso-hide:all;">{{.Code}} — {{.Lead}}</div>
<table role="presentation" class="bg" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#FFFFFF;">
<tr><td style="padding:40px 24px;">
  <table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:480px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;">
  <tr><td class="fg" style="padding-bottom:32px;font-size:15px;font-weight:600;color:#111317;">{{.AppName}}</td></tr>
  <tr><td class="fg" style="padding-bottom:8px;font-size:20px;line-height:1.3;font-weight:600;color:#111317;">{{.Title}}</td></tr>
  <tr><td class="sub" style="padding-bottom:24px;font-size:15px;line-height:1.5;color:#5C6068;">{{.Lead}} It expires in {{.Expires}}.</td></tr>
  <tr><td style="padding-bottom:24px;">
    <table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
      <td class="codebox fg" style="background:#F2F3F5;border-radius:8px;padding:14px 20px;font-family:'SF Mono',SFMono-Regular,Menlo,Consolas,'Liberation Mono',monospace;font-size:30px;line-height:1;font-weight:600;letter-spacing:4px;color:#111317;-webkit-user-select:all;user-select:all;">{{.Code}}</td>
    </tr></table>
  </td></tr>
  <tr><td class="sub" style="padding-bottom:24px;font-size:14px;line-height:1.5;color:#5C6068;">{{.Note}}</td></tr>
  <tr><td class="rule" style="border-top:1px solid #E6E7EA;padding-top:16px;font-size:12px;line-height:1.5;color:#8B8F97;">{{.AppName}}</td></tr>
  </table>
</td></tr>
</table>
</body>
</html>
`))
