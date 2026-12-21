package rpc

import (
	"net/url"
	"strings"

	"telesrv/internal/links"
)

// inviteDownloadSection is the download section of the website's one page.
const inviteDownloadSection = "download"

// inviteDownloadURL is help.getInviteText's answer. The Android app keeps
// that answer as the LINK of its SMS invite ("... Download it here: %1$s",
// default https://telegram.org/dl), so it must be a URL, never a sentence:
// the server's website (TELESRV_PUBLIC_SITE_URL) at its download section,
// else the download page (TELESRV_PUBLIC_DOWNLOAD_URL, built-in
// https://owpengram.org). A bare origin gets "/#download"; a URL with its
// own path or fragment is used as it is.
func inviteDownloadURL(siteURL, downloadURL string) string {
	for _, candidate := range []string{siteURL, downloadURL, links.DefaultDownloadURL} {
		candidate = strings.TrimSpace(candidate)
		parsed, err := url.Parse(candidate)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			continue
		}
		if parsed.Fragment != "" || parsed.RawQuery != "" || strings.Trim(parsed.Path, "/") != "" {
			return candidate
		}
		parsed.Path = "/"
		parsed.Fragment = inviteDownloadSection
		return parsed.String()
	}
	return "https://owpengram.org/#" + inviteDownloadSection
}
