package domain

import "strings"

// vCard helpers for shared contacts on servers whose identity hides phones
// (release/EMAIL_IDENTITY_CONTRACT.md §3–§4), shared by MTProto and Bot API.

// OwnIdentityVcard is the vCard 3.0 the server stores for an own-contact
// share on an email server: name plus EMAIL, no TEL.
func OwnIdentityVcard(first, last, email string) string {
	first, last = strings.TrimSpace(first), strings.TrimSpace(last)
	full := strings.TrimSpace(first + " " + last)
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\r\nVERSION:3.0\r\n")
	b.WriteString("N:" + vcardEscape(last) + ";" + vcardEscape(first) + ";;;\r\n")
	b.WriteString("FN:" + vcardEscape(full) + "\r\n")
	b.WriteString("EMAIL;TYPE=INTERNET:" + vcardEscape(NormalizeEmailForPhone(email)) + "\r\n")
	b.WriteString("END:VCARD")
	return b.String()
}

func vcardEscape(value string) string {
	value = strings.NewReplacer("\\", "\\\\", "\r\n", "\\n", "\n", "\\n", "\r", "\\n", ",", "\\,", ";", "\\;").Replace(value)
	return value
}

// vcardLines splits a vCard into logical lines, unfolding RFC 6350 folded
// continuation lines (a line starting with a space or tab).
func vcardLines(vcard string) []string {
	raw := strings.Split(strings.ReplaceAll(vcard, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(raw))
	for _, line := range raw {
		line = strings.TrimRight(line, "\r")
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && len(out) > 0 {
			out[len(out)-1] += line[1:]
			continue
		}
		out = append(out, line)
	}
	return out
}

// vcardProperty returns the upper-cased property name of a vCard line
// ("item1.TEL;TYPE=CELL:..." -> "TEL") and its value.
func vcardProperty(line string) (string, string) {
	colon := strings.IndexByte(line, ':')
	if colon <= 0 {
		return "", ""
	}
	name := line[:colon]
	if semi := strings.IndexByte(name, ';'); semi >= 0 {
		name = name[:semi]
	}
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		name = name[dot+1:]
	}
	return strings.ToUpper(strings.TrimSpace(name)), line[colon+1:]
}

// StripStandInVcardPhones drops TEL lines carrying a stand-in phone, so a
// client-built vcard can't carry the number the card itself no longer has.
func (identity IdentityMethod) StripStandInVcardPhones(vcard string) string {
	if vcard == "" || !identity.Kind.HidesPhone() {
		return vcard
	}
	lines := vcardLines(vcard)
	kept := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		name, value := vcardProperty(line)
		if name == "TEL" {
			value = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), "tel:"))
			if identity.IsStandInPhone(value) {
				changed = true
				continue
			}
		}
		kept = append(kept, line)
	}
	if !changed {
		return vcard
	}
	return strings.Join(kept, "\r\n")
}

// VcardEmail returns the first EMAIL value of a vcard, unescaped.
func VcardEmail(vcard string) string {
	for _, line := range vcardLines(vcard) {
		if name, value := vcardProperty(line); name == "EMAIL" {
			value = strings.NewReplacer("\\,", ",", "\\;", ";", "\\\\", "\\").Replace(strings.TrimSpace(value))
			if strings.Contains(value, "@") {
				return value
			}
		}
	}
	return ""
}
