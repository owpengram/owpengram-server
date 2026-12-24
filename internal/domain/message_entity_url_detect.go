package domain

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// URL entity detection lives in domain (not internal/rpc) so every
// server-generated text -- admin broadcasts, system notices -- gets the same
// clickable links an ordinary sent message gets, without importing the RPC
// layer. The detector is protocol-neutral: it yields domain MessageEntity
// values, and RPC projects them to TL. Server-configured custom app-link
// schemes are injected as a predicate, so domain never depends on
// internal/links.

// urlInTextRe matches scheme URLs in raw text (up to the first whitespace,
// angle bracket or quote). Whether a match becomes an entity is decided by
// DetectURLMessageEntities: http(s) always, other schemes only through the
// caller's predicate, so an arbitrary foo:// is never promoted.
var urlInTextRe = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s<>"'）】]+`)

// bareURLInTextRe matches the bare-domain URLs official clients linkify
// locally (for example github.com/@alice). The leading boundary excludes
// emails, the inside of scheme URLs and the middle of a domain; a candidate is
// still checked against the public suffix list so ordinary dotted text is not
// promoted to a link.
var bareURLInTextRe = regexp.MustCompile(`(?i)(^|[^a-z0-9_@./:+-])((?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z]{2,63}|xn--[a-z0-9-]{2,59})(?::[0-9]{1,5})?(?:[/?#][^\s<>"'）】]*)?)`)

// URLTrailingPunct is sentence punctuation that is not part of a URL ('/' is
// a valid path end and is kept).
const URLTrailingPunct = ".,;:!?)]}'\"。，、！？"

// URLByteSpan is a URL-like token's byte range [Start, End) in a message.
// Scheme is the lowercase scheme of a scheme URL and empty for a bare domain.
type URLByteSpan struct {
	Start  int
	End    int
	Scheme string
}

// DetectURLByteSpans returns every URL-like token (scheme URLs and valid bare
// domains) in message, sorted by position and never overlapping. It does not
// filter schemes: callers that only want clickable links use
// DetectURLMessageEntities; callers that need to keep other detectors out of
// URL text (mentions inside https://t.me/@x) use the raw spans.
func DetectURLByteSpans(message string) []URLByteSpan {
	if !strings.Contains(message, "://") && !strings.Contains(message, ".") {
		return nil
	}
	var out []URLByteSpan
	if strings.Contains(message, "://") {
		for _, loc := range urlInTextRe.FindAllStringIndex(message, -1) {
			raw := strings.TrimRight(message[loc[0]:loc[1]], URLTrailingPunct)
			if raw == "" {
				continue
			}
			schemeEnd := strings.Index(raw, "://")
			if schemeEnd <= 0 {
				continue
			}
			out = append(out, URLByteSpan{
				Start:  loc[0],
				End:    loc[0] + len(raw),
				Scheme: strings.ToLower(raw[:schemeEnd]),
			})
		}
	}
	if strings.Contains(message, ".") {
		for _, loc := range bareURLInTextRe.FindAllStringSubmatchIndex(message, -1) {
			if len(loc) < 6 || loc[4] < 0 || loc[5] <= loc[4] {
				continue
			}
			start, end := loc[4], loc[5]
			raw := strings.TrimRight(message[start:end], URLTrailingPunct)
			end = start + len(raw)
			if raw == "" || overlapsURLByteSpan(out, start, end) || !BareURLCandidateValid(raw) {
				continue
			}
			out = append(out, URLByteSpan{Start: start, End: end})
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Start == out[j].Start {
			return out[i].End < out[j].End
		}
		return out[i].Start < out[j].Start
	})
	return out
}

func overlapsURLByteSpan(spans []URLByteSpan, start, end int) bool {
	for _, span := range spans {
		if start < span.End && span.Start < end {
			return true
		}
	}
	return false
}

// DetectURLMessageEntities derives MessageEntityURL entities from raw text,
// with offsets and lengths in UTF-16 code units. Bare domains and http(s)
// URLs are always accepted; a URL with any other scheme is accepted only when
// acceptCustomScheme (the server's app-link namespace check) says so. A nil
// predicate accepts no custom scheme.
func DetectURLMessageEntities(message string, acceptCustomScheme func(raw string) bool) []MessageEntity {
	spans := DetectURLByteSpans(message)
	if len(spans) == 0 {
		return nil
	}
	out := make([]MessageEntity, 0, len(spans))
	for _, span := range spans {
		raw := message[span.Start:span.End]
		if span.Scheme != "" && span.Scheme != "http" && span.Scheme != "https" &&
			(acceptCustomScheme == nil || !acceptCustomScheme(raw)) {
			continue
		}
		out = append(out, MessageEntity{
			Type:   MessageEntityURL,
			Offset: automaticEntityUTF16Length(message[:span.Start]),
			Length: automaticEntityUTF16Length(raw),
		})
	}
	return out
}

// DetectAutomaticMessageEntitiesWithURLs is what the server applies to a
// plain-text message it composes itself: URL entities (see
// DetectURLMessageEntities) plus the lexical ones of
// DetectAutomaticMessageEntities. occupied ranges win over everything, URLs
// win over mentions/hashtags/commands inside them, and the result is sorted
// the way Telegram sends entities and capped at MaxMessageEntityCount.
func DetectAutomaticMessageEntitiesWithURLs(message string, occupied []MessageEntitySpan, acceptCustomScheme func(raw string) bool) []MessageEntity {
	if message == "" {
		return nil
	}
	blocked := make([]MessageEntitySpan, 0, len(occupied)+4)
	for _, span := range occupied {
		if span.Offset >= 0 && span.Length > 0 {
			blocked = append(blocked, span)
		}
	}
	overlaps := func(offset, length int) bool {
		for _, span := range blocked {
			if offset < span.Offset+span.Length && span.Offset < offset+length {
				return true
			}
		}
		return false
	}
	var out []MessageEntity
	for _, entity := range DetectURLMessageEntities(message, acceptCustomScheme) {
		if entity.Length <= 0 || len(out) >= MaxMessageEntityCount || overlaps(entity.Offset, entity.Length) {
			continue
		}
		out = append(out, entity)
		blocked = append(blocked, MessageEntitySpan{Offset: entity.Offset, Length: entity.Length})
	}
	for _, entity := range DetectAutomaticMessageEntities(message, blocked) {
		if len(out) >= MaxMessageEntityCount {
			break
		}
		out = append(out, entity)
	}
	if len(out) == 0 {
		return nil
	}
	SortMessageEntities(out)
	return out
}

// BareURLCandidateValid reports whether raw (no scheme) is a bare-domain URL
// official clients would linkify: a syntactically valid host with a real
// ICANN TLD, an optional valid port, no userinfo.
func BareURLCandidateValid(raw string) bool {
	if raw == "" || strings.Contains(raw, "://") || strings.ContainsAny(raw, " \t\r\n<>\"'") {
		return false
	}
	hostPort := raw
	if cut := strings.IndexAny(hostPort, "/?#"); cut >= 0 {
		hostPort = hostPort[:cut]
	}
	if hostPort == "" || strings.Contains(hostPort, "@") {
		return false
	}
	host := hostPort
	if h, port, ok := splitBareHostPort(hostPort); ok {
		host = h
		n, err := strconv.Atoi(port)
		if err != nil || n <= 0 || n > 65535 {
			return false
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !bareDomainHostValid(host) {
		return false
	}
	return bareDomainTLDValid(host)
}

func splitBareHostPort(hostPort string) (string, string, bool) {
	idx := strings.LastIndexByte(hostPort, ':')
	if idx < 0 {
		return hostPort, "", false
	}
	return hostPort[:idx], hostPort[idx+1:], true
}

func bareDomainHostValid(host string) bool {
	if host == "" || strings.Contains(host, ":") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return false
		}
	}
	return true
}

func bareDomainTLDValid(host string) bool {
	tld := host[strings.LastIndexByte(host, '.')+1:]
	suffix, icann := publicsuffix.PublicSuffix("x." + tld)
	return icann && suffix == tld
}
