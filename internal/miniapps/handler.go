// Package miniapps serves the built-in bots' Mini Apps -- the @BotFather and
// @PremiumBot web apps opened from the "Open" menu button of their chats --
// and their small JSON APIs. Pages and scripts are embedded; nothing is
// loaded from a CDN or from telegram.org. Every API request is authenticated
// by the Mini App launch data (initData) signed for that bot, and acts only
// for the user named in it.
package miniapps

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"telesrv/internal/branding"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
)

//go:embed assets
var assetsFS embed.FS

const (
	staticPrefix    = PathPrefix + "static/"
	apiPrefix       = PathPrefix + "api/"
	botFatherAPI    = apiPrefix + "botfather/"
	premiumAPI      = apiPrefix + "premium/"
	maxRequestBytes = 64 << 10
	// DefaultMaxAge is how long a launch is accepted by the API. The data
	// travels in the page URL, so it is kept short; reopening the app gets a
	// fresh one.
	DefaultMaxAge = time.Hour
	// writeBurst/writeWindow bound how many writes one user can make.
	writeBurst  = 30
	writeWindow = time.Minute
)

// BotFatherBackend is the bot management surface the @BotFather app uses.
// app/bots.Service satisfies it as-is: these are the same functions the chat
// flow calls, so the app and the chat cannot diverge.
type BotFatherBackend interface {
	ListOwnedBots(ctx context.Context, ownerUserID int64) ([]domain.User, error)
	CheckUsername(ctx context.Context, ownerUserID int64, username string) (bool, error)
	CreateBot(ctx context.Context, ownerUserID int64, name, username string) (domain.User, string, error)
	OwnsBot(ctx context.Context, ownerUserID, botUserID int64) (bool, error)
	BotInfo(ctx context.Context, botUserID int64) (domain.BotProfile, bool, error)
	GetBotInfo(ctx context.Context, botUserID int64) (name, about, description string, err error)
	ExportBotToken(ctx context.Context, ownerUserID, botUserID int64, revoke bool) (string, error)
	RevokeBotToken(ctx context.Context, ownerUserID, botUserID int64) (string, error)
	SetBotInfo(ctx context.Context, botUserID int64, upd domain.BotInfoUpdate) (int, error)
	SetBotCommands(ctx context.Context, botUserID int64, commands []domain.BotCommand) (int, error)
	SetInlinePlaceholder(ctx context.Context, botUserID int64, placeholder string) (int, error)
	SetInlineGeo(ctx context.Context, botUserID int64, enabled bool) (int, error)
	SetJoinGroups(ctx context.Context, botUserID int64, allow bool) (int, error)
	SetPrivacy(ctx context.Context, botUserID int64, enabled bool) (int, error)
	SetBotMenuButton(ctx context.Context, botUserID int64, button domain.BotMenuButton) (int, error)
	GetMainBotApp(ctx context.Context, botUserID int64) (domain.BotApp, bool, error)
	DeleteBot(ctx context.Context, botUserID int64) (domain.User, error)
}

// PremiumBackend is the @PremiumBot app's surface (app/bots.Service).
type PremiumBackend interface {
	PremiumPlans(ctx context.Context) ([]domain.PremiumPlan, error)
	PremiumEntitlements(ctx context.Context, userID int64, limit int) ([]domain.PremiumEntitlement, error)
	StarsBalance(ctx context.Context, userID int64) (domain.StarsBalance, bool, error)
	StarsClaimConfig() (int64, time.Duration, bool)
	ClaimMonthlyStars(ctx context.Context, userID int64) (domain.StarsClaimResult, error)
	SendPremiumInvoice(ctx context.Context, userID int64, months int) error
}

// Users resolves the account of a validated launch.
type Users interface {
	MiniAppUser(ctx context.Context, userID int64) (domain.User, bool, error)
}

// Tokens returns the token a built-in bot's launch data is signed with.
type Tokens interface {
	BuiltinWebAppToken(ctx context.Context, botUserID int64) (string, error)
}

// Config configures the handler.
type Config struct {
	// Enabled is TELESRV_BUILTIN_MINIAPPS_ENABLED. Off: every path answers 404.
	Enabled   bool
	BotFather BotFatherBackend
	Premium   PremiumBackend
	// PremiumLimits overrides the per-tier limits the Premium feature list
	// shows (tests); zero means premiumtext.Current(), the limits this
	// server enforces (domain.CurrentPremiumLimits).
	PremiumLimits premiumtext.Limits
	Users         Users
	Tokens        Tokens
	// FrameAncestors are the origins allowed to embed the pages in an iframe
	// (the web client); see FrameAncestors.
	FrameAncestors []string
	// BotAPIURL is shown next to a token (TELESRV_BOT_API_PUBLIC_URL).
	BotAPIURL string
	// PublicBaseURL builds a bot's public link (<base>/<username>).
	PublicBaseURL string
	// MaxAge bounds the age of accepted launch data (DefaultMaxAge if zero).
	MaxAge time.Duration
	Now    func() time.Time
	Logger *zap.Logger
}

// Handler serves PathPrefix.
type Handler struct {
	cfg       Config
	pages     map[string]*template.Template
	static    map[string]staticAsset
	pageCSP   string
	limiterMu sync.Mutex
	limiter   map[int64]*writeBucket
}

type staticAsset struct {
	body        []byte
	contentType string
	version     string
}

type writeBucket struct {
	start time.Time
	count int
}

// NewHandler builds the handler. It is returned even when disabled, so the
// paths answer 404 instead of falling through to the username pages.
func NewHandler(cfg Config) (*Handler, error) {
	if cfg.Logger == nil {
		cfg.Logger = zap.NewNop()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxAge <= 0 {
		cfg.MaxAge = DefaultMaxAge
	}
	cfg.BotAPIURL = strings.TrimRight(strings.TrimSpace(cfg.BotAPIURL), "/")
	cfg.PublicBaseURL = strings.TrimRight(strings.TrimSpace(cfg.PublicBaseURL), "/")
	h := &Handler{
		cfg:     cfg,
		pages:   map[string]*template.Template{},
		static:  map[string]staticAsset{},
		limiter: map[int64]*writeBucket{},
	}
	staticFS, err := fs.Sub(assetsFS, "assets/static")
	if err != nil {
		return nil, err
	}
	err = fs.WalkDir(staticFS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(staticFS, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		ctype := mime.TypeByExtension(path.Ext(p))
		switch path.Ext(p) {
		case ".js":
			ctype = "text/javascript; charset=utf-8"
		case ".css":
			ctype = "text/css; charset=utf-8"
		case ".svg":
			ctype = "image/svg+xml"
		}
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		h.static[p] = staticAsset{body: body, contentType: ctype, version: hex.EncodeToString(sum[:6])}
		return nil
	})
	if err != nil {
		return nil, err
	}
	funcs := template.FuncMap{"static": h.staticURL}
	for _, name := range []string{"botfather", "premium"} {
		page, err := template.New(name+".html").Funcs(funcs).ParseFS(assetsFS, "assets/"+name+".html")
		if err != nil {
			return nil, err
		}
		h.pages[name] = page
	}
	ancestors := "'self'"
	for _, origin := range cfg.FrameAncestors {
		ancestors += " " + origin
	}
	h.pageCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; " +
		"base-uri 'none'; form-action 'none'; frame-ancestors " + ancestors
	return h, nil
}

// staticURL is the page-relative URL of a static asset, versioned by content
// so it can be cached for good.
func (h *Handler) staticURL(name string) string {
	asset, ok := h.static[name]
	if !ok {
		return "../static/" + name
	}
	return "../static/" + name + "?v=" + asset.version
}

// ServeHTTP routes PathPrefix.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !h.cfg.Enabled {
		apiHeaders(w)
		http.NotFound(w, r)
		return
	}
	p := r.URL.Path
	switch {
	case p == strings.TrimSuffix(BotFatherPath, "/") || p == strings.TrimSuffix(PremiumPath, "/"):
		target := p + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		apiHeaders(w)
		http.Redirect(w, r, target, http.StatusMovedPermanently)
	case p == BotFatherPath && h.cfg.BotFather != nil:
		h.servePage(w, r, "botfather", domain.BotFatherUser().Username)
	case p == PremiumPath && h.cfg.Premium != nil:
		h.servePage(w, r, "premium", domain.PremiumBotUser().Username)
	case strings.HasPrefix(p, staticPrefix):
		h.serveStatic(w, r, strings.TrimPrefix(p, staticPrefix))
	case strings.HasPrefix(p, botFatherAPI) && h.cfg.BotFather != nil:
		apiHeaders(w)
		h.serveBotFatherAPI(w, r, strings.TrimPrefix(p, botFatherAPI))
	case strings.HasPrefix(p, premiumAPI) && h.cfg.Premium != nil:
		apiHeaders(w)
		h.servePremiumAPI(w, r, strings.TrimPrefix(p, premiumAPI))
	default:
		apiHeaders(w)
		http.NotFound(w, r)
	}
}

type pageData struct {
	App         string
	BotUsername string
	ProductName string
	PremiumName string
	StarsName   string
}

func (h *Handler) servePage(w http.ResponseWriter, r *http.Request, name, botUsername string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		apiHeaders(w)
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	hdr := w.Header()
	// No X-Frame-Options here: it cannot name the web client's origin
	// (ALLOW-FROM is gone), and SAMEORIGIN would block the web client's
	// iframe. CSP frame-ancestors (which browsers apply instead of
	// X-Frame-Options) limits embedding to this origin and the web client.
	hdr.Set("Content-Security-Policy", h.pageCSP)
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
	// The launch data rides in the URL: keep the page out of every cache.
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	data := pageData{
		App:         name,
		BotUsername: botUsername,
		ProductName: branding.ProductName(),
		PremiumName: branding.PremiumName(),
		StarsName:   branding.StarsName(),
	}
	if err := h.pages[name].Execute(w, data); err != nil {
		h.cfg.Logger.Warn("mini app page", zap.String("app", name), zap.Error(err))
	}
}

func (h *Handler) serveStatic(w http.ResponseWriter, r *http.Request, name string) {
	apiHeaders(w)
	asset, ok := h.static[name]
	if !ok || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", asset.contentType)
	if r.URL.Query().Get("v") == asset.version {
		hdr.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		hdr.Set("Cache-Control", "public, max-age=300")
	}
	etag := `"` + asset.version + `"`
	hdr.Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(asset.body)
}

// apiHeaders are the headers of everything but the pages: nothing here is
// meant to be framed or sniffed.
func apiHeaders(w http.ResponseWriter) {
	hdr := w.Header()
	hdr.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "no-referrer")
}

// apiError is the JSON error body: a stable code for the app plus a message
// it can show as-is.
type apiError struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Error: code, Message: message})
}

// launchFromRequest reads the raw launch data: "Authorization: tma <data>",
// the convention Mini App backends use.
func launchFromRequest(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 4 && strings.EqualFold(auth[:4], "tma ") {
		return strings.TrimSpace(auth[4:])
	}
	return ""
}

// authenticate validates the launch data for botUserID and returns the user
// it names. The user id comes from the signed data only -- never from the
// request body or URL.
func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request, botUserID int64) (domain.User, bool) {
	ctx := r.Context()
	if h.cfg.Tokens == nil || h.cfg.Users == nil {
		writeError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "This mini app is not available right now.")
		return domain.User{}, false
	}
	token, err := h.cfg.Tokens.BuiltinWebAppToken(ctx, botUserID)
	if err != nil {
		h.cfg.Logger.Warn("mini app: bot token unavailable", zap.Int64("bot_user_id", botUserID), zap.Error(err))
		writeError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "This mini app is not available right now.")
		return domain.User{}, false
	}
	launch, err := ValidateInitData(launchFromRequest(r), token, h.cfg.Now(), h.cfg.MaxAge)
	switch {
	case errors.Is(err, ErrInitDataMissing):
		writeError(w, http.StatusUnauthorized, "INIT_DATA_MISSING", "Open this mini app from the bot's chat.")
		return domain.User{}, false
	case errors.Is(err, ErrInitDataExpired):
		writeError(w, http.StatusUnauthorized, "INIT_DATA_EXPIRED", "This session has expired. Close the mini app and open it again.")
		return domain.User{}, false
	case err != nil:
		writeError(w, http.StatusUnauthorized, "INIT_DATA_INVALID", "Open this mini app from the bot's chat.")
		return domain.User{}, false
	}
	user, found, err := h.cfg.Users.MiniAppUser(ctx, launch.User.ID)
	if err != nil {
		h.internalError(w, "resolve mini app user", err)
		return domain.User{}, false
	}
	if !found || user.Deleted || user.Bot || domain.IsSystemUserID(user.ID) {
		writeError(w, http.StatusUnauthorized, "USER_INVALID", "This account cannot use the mini app.")
		return domain.User{}, false
	}
	return user, true
}

// allowWrite is a per-user bound on writes (bot creation, invoices, ...),
// on top of the limits the service functions enforce themselves.
func (h *Handler) allowWrite(w http.ResponseWriter, userID int64) bool {
	now := h.cfg.Now()
	h.limiterMu.Lock()
	defer h.limiterMu.Unlock()
	if len(h.limiter) > 10000 {
		for id, b := range h.limiter {
			if now.Sub(b.start) >= writeWindow {
				delete(h.limiter, id)
			}
		}
	}
	b := h.limiter[userID]
	if b == nil || now.Sub(b.start) >= writeWindow {
		b = &writeBucket{start: now}
		h.limiter[userID] = b
	}
	if b.count >= writeBurst {
		writeError(w, http.StatusTooManyRequests, "FLOOD", "Too many changes at once. Please wait a minute and try again.")
		return false
	}
	b.count++
	return true
}

func (h *Handler) internalError(w http.ResponseWriter, what string, err error) {
	h.cfg.Logger.Error("mini app: "+what, zap.Error(err))
	writeError(w, http.StatusInternalServerError, "INTERNAL", "Something went wrong on our side. Please try again later.")
}

// decodeBody decodes a bounded JSON request body into v.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, "BODY_INVALID", "The request is too large.")
		return false
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		body = []byte("{}")
	}
	if err := json.Unmarshal(body, v); err != nil {
		writeError(w, http.StatusBadRequest, "BODY_INVALID", "The request is malformed.")
		return false
	}
	return true
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed.")
}
