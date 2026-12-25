// Package evasion keeps a ban attached to the person behind an account rather
// than to the account alone: it records the login trace (IP, subnet, device,
// client) of every account, links new sign-ups and log-ins to frozen accounts
// by those signals, and turns a strong link into a flag, a "restricted" mode
// or an automatic freeze (docs/ban-evasion.md).
//
// No single signal is proof. Mobile carriers put thousands of people behind
// one IP (CGNAT) and popular phones share a model name, so every signal has a
// weight, the weights add up to a score, and only the score decides what
// happens. IPs shared by many accounts are ignored entirely.
package evasion

import (
	"sort"
	"strings"
	"time"
	"unicode"
)

// Reason codes and their weights. The weights are deliberately fixed in code
// so a score means the same thing on every server; operators tune only the
// thresholds (Config).
const (
	ReasonSameEmail        = "same_email"          // the very same email address
	ReasonSharedSession    = "shared_session"      // one session key signed in to both accounts
	ReasonCoActiveClient   = "co_active_client"    // both accounts active in one client at the same moment
	ReasonSameIP           = "same_ip"             // a not-shared IP used by both
	ReasonSameSubnet       = "same_subnet"         // the same /24 (IPv4) or /48 (IPv6), no common IP
	ReasonSameDevice       = "same_device"         // same device model + OS version
	ReasonSameDeviceSameIP = "same_device_same_ip" // the same device model on the same IP
	ReasonEmailSameName    = "email_same_name"     // same mailbox name at another domain
	ReasonEmailStem        = "email_stem"          // mailbox names equal once digits/dots are dropped
	ReasonEmailSimilar     = "email_similar"       // mailbox names share a long piece
	ReasonUsernameStem     = "username_stem"       // usernames equal once digits/_ are dropped
	ReasonUsernameSimilar  = "username_similar"    // usernames share a long piece
)

var reasonWeights = map[string]int{
	ReasonSameEmail:        60,
	ReasonSharedSession:    60,
	ReasonCoActiveClient:   40,
	ReasonSameIP:           35,
	ReasonSameSubnet:       10,
	ReasonSameDevice:       15,
	ReasonSameDeviceSameIP: 30,
	ReasonEmailSameName:    35,
	ReasonEmailStem:        25,
	ReasonEmailSimilar:     15,
	ReasonUsernameStem:     20,
	ReasonUsernameSimilar:  10,
}

// ReasonWeight returns the fixed weight of a reason code (0 if unknown).
func ReasonWeight(code string) int { return reasonWeights[code] }

// MaxScore caps a link score.
const MaxScore = 100

const (
	minEmailNameLen     = 4
	minEmailStemLen     = 5
	minEmailCommonLen   = 6
	minUsernameStemLen  = 4
	minUsernameCommon   = 5
	defaultCoActiveSkew = 2 * time.Second
)

// Reason is one signal behind a link score.
type Reason struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
	Weight int    `json:"weight"`
}

// Session is one recorded sighting of an account: a login history row or a
// live authorization.
type Session struct {
	AuthKeyID     int64
	IP            string
	Subnet        string
	DeviceModel   string
	SystemVersion string
	AppVersion    string
	// ActiveAt is set only for live authorizations: the moment the session
	// was last active. Two accounts signed in to one multi-account client
	// are touched within milliseconds of each other.
	ActiveAt time.Time
}

// Profile is what the scorer knows about one account.
type Profile struct {
	UserID    int64
	Emails    []string
	Usernames []string
	Sessions  []Session
}

// Scorer compares two profiles. IgnoreIP/IgnoreSubnet drop addresses that say
// nothing about a person (proxies, CGNAT, addresses shared by many accounts).
type Scorer struct {
	IgnoreIP     func(ip string) bool
	IgnoreSubnet func(subnet string) bool
	// CoActiveSkew is how close two live sessions' last activity must be to
	// count as one client; 0 means 2s.
	CoActiveSkew time.Duration
}

func (sc Scorer) ignoreIP(ip string) bool {
	if ip == "" {
		return true
	}
	return sc.IgnoreIP != nil && sc.IgnoreIP(ip)
}

func (sc Scorer) ignoreSubnet(subnet string) bool {
	if subnet == "" {
		return true
	}
	return sc.IgnoreSubnet != nil && sc.IgnoreSubnet(subnet)
}

// Score returns the link score of a and b (0..MaxScore) and the reasons,
// strongest first. Each reason code counts at most once.
func (sc Scorer) Score(a, b Profile) (int, []Reason) {
	found := map[string]Reason{}
	add := func(code, detail string) {
		if _, ok := found[code]; ok {
			return
		}
		found[code] = Reason{Code: code, Detail: detail, Weight: reasonWeights[code]}
	}

	skew := sc.CoActiveSkew
	if skew <= 0 {
		skew = defaultCoActiveSkew
	}
	keys := map[int64]struct{}{}
	ips := map[string]struct{}{}
	subnets := map[string]struct{}{}
	devices := map[string]struct{}{}
	deviceOnIP := map[string]struct{}{}
	for _, s := range a.Sessions {
		if s.AuthKeyID != 0 {
			keys[s.AuthKeyID] = struct{}{}
		}
		if !sc.ignoreIP(s.IP) {
			ips[s.IP] = struct{}{}
		}
		if !sc.ignoreSubnet(s.Subnet) {
			subnets[s.Subnet] = struct{}{}
		}
		if dev := deviceKey(s); dev != "" {
			devices[dev] = struct{}{}
			if !sc.ignoreIP(s.IP) {
				deviceOnIP[dev+"|"+s.IP] = struct{}{}
			}
		}
	}
	commonIP := false
	for _, s := range b.Sessions {
		if _, ok := keys[s.AuthKeyID]; ok && s.AuthKeyID != 0 {
			add(ReasonSharedSession, "")
		}
		if _, ok := ips[s.IP]; ok && !sc.ignoreIP(s.IP) {
			add(ReasonSameIP, s.IP)
			commonIP = true
		}
		dev := deviceKey(s)
		if dev != "" {
			if _, ok := devices[dev]; ok {
				add(ReasonSameDevice, strings.TrimSpace(s.DeviceModel+" "+s.SystemVersion))
			}
			if _, ok := deviceOnIP[dev+"|"+s.IP]; ok && !sc.ignoreIP(s.IP) {
				add(ReasonSameDeviceSameIP, s.IP)
			}
		}
	}
	if !commonIP {
		for _, s := range b.Sessions {
			if _, ok := subnets[s.Subnet]; ok && !sc.ignoreSubnet(s.Subnet) {
				add(ReasonSameSubnet, s.Subnet)
				break
			}
		}
	}
	if coActive(a.Sessions, b.Sessions, skew) {
		add(ReasonCoActiveClient, "")
	}

	if code, detail := compareEmails(a.Emails, b.Emails); code != "" {
		add(code, detail)
	}
	if code, detail := compareUsernames(a.Usernames, b.Usernames); code != "" {
		add(code, detail)
	}

	reasons := make([]Reason, 0, len(found))
	score := 0
	for _, r := range found {
		reasons = append(reasons, r)
		score += r.Weight
	}
	sort.Slice(reasons, func(i, j int) bool {
		if reasons[i].Weight != reasons[j].Weight {
			return reasons[i].Weight > reasons[j].Weight
		}
		return reasons[i].Code < reasons[j].Code
	})
	if score > MaxScore {
		score = MaxScore
	}
	return score, reasons
}

func deviceKey(s Session) string {
	model := strings.ToLower(strings.TrimSpace(s.DeviceModel))
	if model == "" {
		return ""
	}
	return model + "|" + strings.ToLower(strings.TrimSpace(s.SystemVersion))
}

// coActive reports whether a live session of a and one of b ran in the same
// client build on the same device model and were last active within skew of
// each other -- what a multi-account client looks like from the server.
func coActive(a, b []Session, skew time.Duration) bool {
	for _, sa := range a {
		if sa.ActiveAt.IsZero() || deviceKey(sa) == "" {
			continue
		}
		for _, sb := range b {
			if sb.ActiveAt.IsZero() || deviceKey(sb) != deviceKey(sa) ||
				!strings.EqualFold(strings.TrimSpace(sa.AppVersion), strings.TrimSpace(sb.AppVersion)) {
				continue
			}
			d := sa.ActiveAt.Sub(sb.ActiveAt)
			if d < 0 {
				d = -d
			}
			if d <= skew {
				return true
			}
		}
	}
	return false
}

func compareEmails(a, b []string) (string, string) {
	bestCode, bestDetail := "", ""
	consider := func(code, detail string) {
		if reasonWeights[code] > reasonWeights[bestCode] {
			bestCode, bestDetail = code, detail
		}
	}
	for _, ea := range a {
		la, da := EmailLocal(ea)
		if la == "" {
			continue
		}
		for _, eb := range b {
			lb, db := EmailLocal(eb)
			if lb == "" {
				continue
			}
			if la == lb && da == db {
				consider(ReasonSameEmail, la+"@"+da)
				continue
			}
			if la == lb && len(la) >= minEmailNameLen {
				consider(ReasonEmailSameName, la)
				continue
			}
			sa, sb := LetterStem(la), LetterStem(lb)
			if sa != "" && sa == sb && len([]rune(sa)) >= minEmailStemLen {
				consider(ReasonEmailStem, sa)
				continue
			}
			if common := LongestCommon(sa, sb); len([]rune(common)) >= minEmailCommonLen {
				consider(ReasonEmailSimilar, common)
			}
		}
	}
	return bestCode, bestDetail
}

func compareUsernames(a, b []string) (string, string) {
	bestCode, bestDetail := "", ""
	consider := func(code, detail string) {
		if reasonWeights[code] > reasonWeights[bestCode] {
			bestCode, bestDetail = code, detail
		}
	}
	for _, ua := range a {
		sa := LetterStem(ua)
		if sa == "" {
			continue
		}
		for _, ub := range b {
			sb := LetterStem(ub)
			if sb == "" {
				continue
			}
			if sa == sb && len([]rune(sa)) >= minUsernameStemLen {
				consider(ReasonUsernameStem, sa)
				continue
			}
			if common := LongestCommon(sa, sb); len([]rune(common)) >= minUsernameCommon {
				consider(ReasonUsernameSimilar, common)
			}
		}
	}
	return bestCode, bestDetail
}

// EmailLocal returns the normalized mailbox name and domain of an address:
// lower case, "+tag" dropped, and dots dropped for Gmail (where they do not
// change the mailbox).
func EmailLocal(email string) (local, domain string) {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return "", ""
	}
	local, domain = email[:at], email[at+1:]
	if plus := strings.IndexByte(local, '+'); plus >= 0 {
		local = local[:plus]
	}
	if domain == "gmail.com" || domain == "googlemail.com" {
		local = strings.ReplaceAll(local, ".", "")
		domain = "gmail.com"
	}
	return local, domain
}

// LetterStem keeps only the letters of s, lower-cased: "bog_km2" -> "bogkm",
// "massed486" -> "massed".
func LetterStem(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// LongestCommon returns the longest common substring of a and b (by runes).
func LongestCommon(a, b string) string {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return ""
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	bestLen, bestEnd := 0, 0
	for i := 1; i <= len(ra); i++ {
		for j := 1; j <= len(rb); j++ {
			if ra[i-1] == rb[j-1] {
				cur[j] = prev[j-1] + 1
				if cur[j] > bestLen {
					bestLen, bestEnd = cur[j], i
				}
			} else {
				cur[j] = 0
			}
		}
		prev, cur = cur, prev
	}
	return string(ra[bestEnd-bestLen : bestEnd])
}
