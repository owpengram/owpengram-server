package help

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"
	"sync"

	compatandroid "telesrv/internal/compat/android"
	"telesrv/internal/domain"
	"telesrv/internal/premiumtext"
	"telesrv/internal/seed/catalog"
	"telesrv/internal/store"
)

const tdesktopClient = "tdesktop"

// upload_markup_video=true 即官方默认（emoji/sticker 头像由客户端本地渲染 mp4 后随
// markup 一起上传）。显式下发是为了把曾收到过 false 的客户端持久化配置洗回默认——
// 客户端对缺失的 key 会保留本地旧值，仅删除 key 无法恢复。
// emojies_send_dice 是客户端把「单 emoji 消息」转成 InputMediaDice 的白名单；
// 必须与 rpc 层 diceValueSides 的取值表保持同步（⚽ 用裸码点，客户端会自行匹配变体形态）。
// tdesktop_config_map 是 TDesktop 位置选点器（WebView+Mapbox GL）与 business 位置设置的
// Mapbox access token：maps/geo=聊天附件选点（地图瓦片/地理编码），bmaps/bgeo=business 位置。
// 该 token 必须来自运行期配置；未配置时不下发 tdesktop_config_map，避免公共源码携带第三方 token。
// premium 相关 key（docs/premium-module.md）：
//   - premium_purchase_blocked=false 必须显式下发：DrKLO(ProfileActivity:12059)与 TDesktop
//     (window_peer_menu.cpp:1549)把「Send a Gift」(star gift)入口与 premiumCanBuy()=
//     !premium_purchase_blocked 耦合在同一 flag——置 true 会同时隐藏送礼入口。star gift
//     已实现(Stars 账本)，故必须 false 才能送礼；副作用是 premium 购买 UI 重现，但 premium
//     已自动授予(0094)、购买流走 stub getPaymentForm 优雅报错，可接受。
//   - stars_purchase_blocked=false 必须显式下发：DrKLO 缺省 starsLocked=true，余额不足
//     送礼时若缺此 key 会走 showNoSupportDialog，误弹「所在国家无法购买星星」。该 flag 只解
//     客户端充值/购买入口，实际 gift 扣款仍由 Stars 账本余额与 BALANCE_TOO_LOW 约束。
//   - stargifts_blocked=false 必须显式下发：DrKLO MessagesController:1752 缺省 stargiftsBlocked=
//     true(屏蔽)，GiftSheet:967 据此隐藏整个 star gift 送礼网格——缺 key 则送礼选择器恒空。
//   - reactions_user_max_premium=3 与服务端 domain.MaxMessageReactionsPerUserPremium
//     联动：premium 用户可在同一消息放 3 个 reaction，服务端档位必须 ≥ 该宣告值。
//   - boosts_channel_level_max=100 必须显式下发：DrKLO 的频道自定义 reaction 编辑页
//     用它作为可选 reaction 个数的本地 LengthFilter 上限。缺 key 会保留旧偏好值；实测
//     旧值为 4 时，频道已选 4 个 reaction 后继续点新 emoji 会被客户端本地静默挡掉。
//   - dialog_filters_enabled=true 必须显式下发：TDesktop settings_main.cpp:394 据此(或账号
//     已有文件夹)才在 Settings 显示「Folders」入口，缺 key → 新账号看不到文件夹管理、无法
//     建文件夹/采纳 getSuggestedDialogFilters 模板。
//   - The two-tier *_limit_default/_premium keys of domain.PremiumLimits
//     (upload_max_fileparts, channels_limit, channels_public_limit,
//     dialog_filters_limit, dialog_filters_chats_limit, caption_length_limit,
//     saved_gifs_limit, stickers_faved_limit, dialogs_pinned_limit,
//     dialogs_folder_pinned_limit, saved_dialogs_pinned_limit,
//     about_length_limit) are all enforced server-side and configured per
//     server (TELESRV_*_LIMIT_DEFAULT/_PREMIUM, TELESRV_UPLOAD_MAX_FILE_BYTES_*).
//     The literals below are the code defaults; withPremiumLimits overwrites
//     them with domain.CurrentPremiumLimits() on top of the default or an
//     operator's DB row, so clients always show the limits the server
//     enforces. bots_create_limit 故意不下发（服务端统一 20，见
//     compatibility-matrix todo）；chatlist_update_period 与 chatlist 双档限额
//     对齐 shared folders 最小真实实现。story 发布配额与语音转文字试用的 key
//     见 premium_gating.go（服务端 enforce）。stories_stealth_* 是客户端
//     隐身模式本地 UI/乐观状态用的时间常量，与 domain.StoryStealth*Period（真实 stealth mode 实现）一致；
//     story_viewers_expire_period=86400：非 Premium 作者在 story 过期后该时长内保留完整观看者列表
//     （domain.StoryViewersListGracePeriod）。
//     autoarchive_setting_available=false：新非联系人会话自动归档+静音是 Premium 设置
//     （客户端对 premium 或该 key=true 显示开关；服务端对非 premium 返回 AUTOARCHIVE_NOT_AVAILABLE）。
//   - aicompose_tone_* 与 domain/app/ai 默认值一致：TDesktop/DrKLO 创建/预览 tone 时
//     直接读取这些 key 做本地输入限制和示例数量。
//   - gif_search_username="gif" must be present: the client's GIF picker
//     (trending panel + search-as-you-type) only fires messages.getInlineBotResults
//     against the bot named here — without this key the picker falls back to
//     showing nothing but the user's own Saved GIFs. Matches the built-in
//     @gif system bot (domain.GifBotUserID), whose inline results are served
//     synchronously in-process (see rpc.ServiceBotInlineResults) from the
//     admin-curated gif_catalog table.
//   - stories_venue_search_username="geo": the story location sticker's place
//     search (iOS StoriesConfiguration.venueSearchBot, default "foursquare")
//     asks this bot; it is the built-in @geo (domain.VenueBotUsername), the same
//     bot help.getConfig advertises as venue_search_username, answered
//     in-process from OpenStreetMap (internal/venuesearch).
//
// WebK directly calls Array.some on fragment_prefixes while rendering user profiles,
// so this compatibility key must always remain an array, even when it is empty.
const tdesktopDefaultAppConfigBase = `{"chat_read_mark_expire_period":604800,"chat_read_mark_size_threshold":50,"pm_read_date_expire_period":604800,"story_viewers_expire_period":86400,"autoarchive_setting_available":false,"quote_length_max":1024,"telegram_antispam_group_size_min":1000000000,"telegram_antispam_user_id":"5434988373","fragment_prefixes":["888"],"forum_upgrade_participants_min":2,"reactions_default":{"_":"reactionEmoji","emoticon":"👍"},"reactions_uniq_max":11,"reactions_user_max_default":1,"reactions_user_max_premium":3,"reactions_in_chat_max":3,"boosts_channel_level_max":100,"rich_message_posting":"enabled","ephemeral_welcome_messages_max":5,"upload_markup_video":true,"emojies_send_dice":["🎲","🎯","🏀","⚽","⚽️","🎳","🎰"],"premium_purchase_blocked":false,"stars_purchase_blocked":false,"stargifts_blocked":false,"stargifts_pinned_to_top_limit":6,"giveaway_gifts_purchase_available":true,"giveaway_boosts_per_premium":4,"giveaway_countries_max":10,"giveaway_add_peers_max":10,"giveaway_period_max":604800,"stories_stealth_future_period":1500,"stories_stealth_past_period":300,"stories_stealth_cooldown_period":10800,"quick_replies_limit":100,"quick_reply_messages_limit":20,"business_chat_links_limit":100,"dialog_filters_enabled":true,"chatlist_update_period":3600,"chatlist_invites_limit_default":3,"chatlist_invites_limit_premium":20,"chatlists_joined_limit_default":2,"chatlists_joined_limit_premium":20,"about_length_limit_default":70,"about_length_limit_premium":140,"bot_verification_description_length_limit":128,"caption_length_limit_default":1024,"caption_length_limit_premium":4096,"channels_limit_default":500,"channels_limit_premium":1000,"channels_public_limit_default":5,"channels_public_limit_premium":20,"dialog_filters_limit_default":10,"dialog_filters_limit_premium":30,"dialog_filters_chats_limit_default":100,"dialog_filters_chats_limit_premium":200,"dialogs_pinned_limit_default":5,"dialogs_pinned_limit_premium":10,"dialogs_folder_pinned_limit_default":100,"dialogs_folder_pinned_limit_premium":200,"saved_dialogs_pinned_limit_default":5,"saved_dialogs_pinned_limit_premium":100,"saved_gifs_limit_default":200,"saved_gifs_limit_premium":400,"stickers_faved_limit_default":5,"stickers_faved_limit_premium":10,"recommended_channels_limit_default":10,"recommended_channels_limit_premium":100,"aicompose_tone_examples_num":3,"aicompose_tone_title_length_max":12,"aicompose_tone_prompt_length_max":1024,"aicompose_tone_saved_limit_default":5,"aicompose_tone_saved_limit_premium":20,"upload_max_fileparts_default":512,"upload_max_fileparts_premium":2048,"settings_display_passkeys":true,"can_edit_factcheck":true,"factcheck_length_limit":1024,"gift_text_length_max":128,"stars_paid_reaction_amount_max":10000,"wallet_available":false,"premium_bot_username":"premiumbot","gif_search_username":"gif","stories_venue_search_username":"geo"`
const tdesktopNoForwardsAppConfig = `,"no_forwards_request_expire_period":86400`

const defaultAppConfigHash = 38 // 默认 app config 内容变更时必须递增，否则缓存端只会收到 notModified。

// Service 提供客户端启动配置与国家区号目录。
//
// app config 与国家区号属「启动后基本不变」的参考目录:运行期无写入(UpsertAppConfig/
// UpsertCountries 仅 seed/迁移用),故各加载一次缓存进内存,之后所有 RPC 走内存、不再查库
// (登录页/启动配置是高频握手路径)。运维改库需重启生效。timezones/emoji 等其余目录走
// internal/seed/catalog(go:embed 一次解析),本就在内存。
type Service struct {
	appConfigs               store.AppConfigStore
	countries                store.CountryStore
	accountFreeze            AccountFreezeProvider
	accountUsers             AccountUserProvider
	mapboxToken              string
	emailSignupEnable        bool
	emailSignupPhonePrefixes []string
	newsEnabled              bool
	walletEnabled            bool
	premiumLimits            *domain.PremiumLimits
	premiumGating            domain.PremiumGatingLimits
	transcribeTrials         TranscribeTrialProvider
	mapTileURL               string
	mapAttribution           string
	premiumPromoHide         []string
	premiumPromoSet          bool
	translationsAvailable    bool
	termsURLs                TermsURLs

	appConfigOnce  sync.Once
	appConfigCache domain.AppConfig
	countriesOnce  sync.Once
	countriesCache domain.CountriesList
}

// Option 配置 help 服务运行期默认目录。
type Option func(*Service)

// AccountFreezeProvider supplies account-specific read-only state without
// exposing protocol types to the help application service.
type AccountFreezeProvider interface {
	AccountFreeze(ctx context.Context, userID int64) (domain.AccountFreeze, bool, error)
}

func WithAccountFreezeProvider(provider AccountFreezeProvider) Option {
	return func(s *Service) {
		s.accountFreeze = provider
	}
}

// AccountEmailKey is the per-account app config key carrying the email an
// email-signup account signed up with. Such an account's phone is a random
// display number, so OwpenGram clients show this email in its place.
const AccountEmailKey = "owpengram_account_email"

// AccountUserProvider looks up the requesting account for per-account app
// config values.
type AccountUserProvider interface {
	ByID(ctx context.Context, id int64) (domain.User, bool, error)
}

func WithAccountUsers(provider AccountUserProvider) Option {
	return func(s *Service) {
		s.accountUsers = provider
	}
}

// WithMapboxToken 设置 TDesktop appConfig 与地图缩略图代理共用的 Mapbox token。
func WithMapboxToken(token string) Option {
	return func(s *Service) {
		s.mapboxToken = token
	}
}

// App config keys for the OpenStreetMap tile proxy (internal/maptiles).
// MapTileURLKey carries the absolute tile URL template on this server, e.g.
// "https://me.owpengram.org/maptiles/{z}/{x}/{y}.png"; MapAttributionKey the
// credit clients must show over the map. Both are absent when tiles are off
// or the server's public address is unknown.
const (
	MapTileURLKey     = "owpengram_map_tile_url"
	MapAttributionKey = "owpengram_map_attribution"
)

// WithMapTiles sets owpengram_map_tile_url / owpengram_map_attribution. An
// empty tileURL leaves both keys out.
func WithMapTiles(tileURL, attribution string) Option {
	return func(s *Service) {
		s.mapTileURL = strings.TrimSpace(tileURL)
		s.mapAttribution = strings.TrimSpace(attribution)
	}
}

// App config keys with the absolute URLs of this server's own terms pages
// (internal/terms): the general Terms of Service, the Stars terms and the
// Premium terms. All three are absent when the server does not serve them.
const (
	TOSURLKey        = "tos_url"
	StarsTOSURLKey   = "stars_tos_url"
	PremiumTOSURLKey = "premium_tos_url"
)

// TermsURLs are the terms page URLs advertised in the app config.
type TermsURLs struct {
	TOS     string
	Stars   string
	Premium string
}

// WithTermsURLs sets tos_url / stars_tos_url / premium_tos_url. An empty
// TOS leaves all three keys out.
func WithTermsURLs(urls TermsURLs) Option {
	return func(s *Service) {
		s.termsURLs = TermsURLs{
			TOS:     strings.TrimSpace(urls.TOS),
			Stars:   strings.TrimSpace(urls.Stars),
			Premium: strings.TrimSpace(urls.Premium),
		}
	}
}

// WithClientFeatures sets the client sections this server turns on: the
// app config's news_feed ("enabled"/"disabled", TELESRV_NEWS_ENABLED) and
// wallet_available (TELESRV_WALLET_ENABLED). Both keys are always sent:
// layer 235+ clients treat a missing news_feed as enabled.
func WithClientFeatures(newsEnabled, walletEnabled bool) Option {
	return func(s *Service) {
		s.newsEnabled = newsEnabled
		s.walletEnabled = walletEnabled
	}
}

// WithTranslations sets translations_manual_enabled and
// translations_auto_enabled ("enabled"/"disabled"): whether this server
// translates at all (it needs a translation provider). Web K shows no
// translate buttons unless the keys say "enabled"; Android shows them unless
// they say "disabled", so both are always sent. Who may translate whole chats
// (Premium, or channels with autotranslation) is decided by the clients and
// enforced by messages.translateText.
func WithTranslations(available bool) Option {
	return func(s *Service) {
		s.translationsAvailable = available
	}
}

// WithPremiumLimits sets the two-tier limits advertised in the app config
// (domain.PremiumLimits.AppConfigValues). Without it the service advertises
// domain.CurrentPremiumLimits(), the limits every enforcement point reads.
func WithPremiumLimits(limits domain.PremiumLimits) Option {
	return func(s *Service) {
		s.premiumLimits = &limits
	}
}

func (s *Service) advertisedPremiumLimits() domain.PremiumLimits {
	if s != nil && s.premiumLimits != nil {
		return *s.premiumLimits
	}
	return domain.CurrentPremiumLimits()
}

// WithPremiumPromoHide sets the features left out of the app config key
// premium_promo_order and of help.getPremiumPromo's videos
// (TELESRV_PREMIUM_PROMO_HIDE). Without this option the code default
// premiumtext.DefaultPromoHide applies.
func WithPremiumPromoHide(hide []string) Option {
	return func(s *Service) {
		s.premiumPromoHide = append([]string(nil), hide...)
		s.premiumPromoSet = true
	}
}

func (s *Service) promoHide() []string {
	if s == nil || !s.premiumPromoSet {
		return premiumtext.DefaultPromoHide
	}
	return s.premiumPromoHide
}

// PremiumPromoSectionVisible reports whether a help.getPremiumPromo video
// section belongs to a feature this server lists.
func (s *Service) PremiumPromoSectionVisible(section string) bool {
	return premiumtext.PromoSectionVisible(section, s.promoHide())
}

func premiumPromoOrderJSON(hide []string) string {
	encoded, err := json.Marshal(premiumtext.PromoOrder(hide))
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// withPremiumPromoOrder sets premium_promo_order -- the Premium screen's
// feature list, which Desktop, Android, iOS and Web all follow -- on top of
// the code default or an operator's DB row. The hash moves only when the
// list differs from what the config already carries.
func withPremiumPromoOrder(cfg domain.AppConfig, hide []string) domain.AppConfig {
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	order := premiumPromoOrderJSON(hide)
	if string(values["premium_promo_order"]) == order {
		return cfg
	}
	values["premium_promo_order"] = json.RawMessage(order)
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	hash := cfg.Hash + 6000023 + int(crc32.ChecksumIEEE([]byte(order))&0x3fffff)
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

// WithEmailSignupEnable 下发 email_signup_enabled，供已适配的客户端在登录/注册入口
// 用邮箱输入替代手机号输入（见 domain.EncodeEmailPhone）。
func WithEmailSignupEnable(enabled bool) Option {
	return func(s *Service) {
		s.emailSignupEnable = enabled
	}
}

// WithEmailSignupPhonePrefixes 下发 email_signup_phone_prefixes：账号展示号码
// （domain.NewEmailSignupDisplayPhone）随机挑选的号段前缀列表，纯信息性——当前
// 客户端并不需要读它就能工作（该号码全程由服务端生成/下发），暴露出来只是让
// 管理员改动列表天然对所有已适配客户端可见，不需要客户端升级。
func WithEmailSignupPhonePrefixes(prefixes []string) Option {
	return func(s *Service) {
		s.emailSignupPhonePrefixes = prefixes
	}
}

// NewService 创建 help 服务。
func NewService(appConfigs store.AppConfigStore, countries store.CountryStore, opts ...Option) *Service {
	s := &Service{
		appConfigs: appConfigs,
		countries:  countries,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

func defaultAppConfig(mapboxToken string, emailSignupEnable bool, emailSignupPhonePrefixes []string) domain.AppConfig {
	jsonBytes := defaultAppConfigJSON(mapboxToken, emailSignupEnable, emailSignupPhonePrefixes)
	return domain.AppConfig{Client: tdesktopClient, Hash: defaultAppConfigHashFor(mapboxToken, emailSignupEnable, emailSignupPhonePrefixes), JSON: jsonBytes}
}

func defaultAppConfigJSON(mapboxToken string, emailSignupEnable bool, emailSignupPhonePrefixes []string) []byte {
	androidInvoiceBilling := `,"premium_playmarket_direct_currency_list":` + compatandroid.DirectInvoiceCurrenciesJSON()
	base := tdesktopDefaultAppConfigBase + tdesktopNoForwardsAppConfig + premiumGatingAppConfig + androidInvoiceBilling + `,"premium_promo_order":` + premiumPromoOrderJSON(premiumtext.DefaultPromoHide)
	if emailSignupEnable {
		base += `,"email_signup_enabled":true`
		if len(emailSignupPhonePrefixes) > 0 {
			if prefixesJSON, err := json.Marshal(emailSignupPhonePrefixes); err == nil {
				base += `,"email_signup_phone_prefixes":` + string(prefixesJSON)
			}
		}
	}
	if mapboxToken == "" {
		return []byte(base + `}`)
	}
	token, err := json.Marshal(mapboxToken)
	if err != nil {
		return []byte(base + `}`)
	}
	tokenJSON := string(token)
	return []byte(base + `,"tdesktop_config_map":{"maps":` + tokenJSON + `,"geo":` + tokenJSON + `,"bmaps":` + tokenJSON + `,"bgeo":` + tokenJSON + `}}`)
}

func defaultAppConfigHashFor(mapboxToken string, emailSignupEnable bool, emailSignupPhonePrefixes []string) int {
	h := defaultAppConfigHash
	if emailSignupEnable {
		h += 1000003 // large odd offset so toggling the flag always changes the hash
		if len(emailSignupPhonePrefixes) > 0 {
			h += 1 + int(crc32.ChecksumIEEE([]byte(strings.Join(emailSignupPhonePrefixes, ",")))&0x3fffffff)
		}
	}
	if mapboxToken == "" {
		return h
	}
	return h + 1 + int(crc32.ChecksumIEEE([]byte(mapboxToken))&0x3fffffff)
}

// GetAppConfig returns the cached global app config plus an authenticated,
// per-account freeze overlay. Only active freezes add account fields; an
// inactive account receives the field-free base config. The overlay owns its
// own deterministic hash so a FROZEN_METHOD_INVALID-triggered refresh and a
// later unfreeze can never be answered notModified against the other state.
func (s *Service) GetAppConfig(ctx context.Context, userID int64, hash int) (domain.AppConfig, bool, error) {
	cfg := s.loadAppConfig(ctx)
	var err error
	cfg, err = s.accountAppConfig(ctx, userID, cfg)
	if err != nil {
		return domain.AppConfig{}, false, err
	}
	return cfg, hash != 0 && hash == cfg.Hash, nil
}

func (s *Service) accountAppConfig(ctx context.Context, userID int64, base domain.AppConfig) (domain.AppConfig, error) {
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(base.JSON, &values); err != nil {
		return domain.AppConfig{}, fmt.Errorf("decode base app config: %w", err)
	}
	changed := false
	for _, key := range []string{"freeze_since_date", "freeze_until_date", "freeze_appeal_url", AccountEmailKey} {
		if _, exists := values[key]; exists {
			delete(values, key)
			changed = true
		}
	}
	if userID > 0 {
		if s != nil && s.accountFreeze != nil {
			freeze, found, err := s.accountFreeze.AccountFreeze(ctx, userID)
			if err != nil {
				return domain.AppConfig{}, fmt.Errorf("load account freeze: %w", err)
			}
			if found && freeze.Frozen {
				values["freeze_since_date"] = json.RawMessage(strconv.FormatInt(freeze.Since.Unix(), 10))
				values["freeze_until_date"] = json.RawMessage(strconv.FormatInt(freeze.Until.Unix(), 10))
				appeal, _ := json.Marshal(freeze.AppealURL)
				values["freeze_appeal_url"] = appeal
				changed = true
			}
		}
		if s.transcribeTrialOverlay(ctx, userID, values) {
			changed = true
		}
		// Best effort: a lookup failure only means the client keeps showing
		// the display phone, so it must not fail the whole app config.
		if s != nil && s.accountUsers != nil {
			if user, found, err := s.accountUsers.ByID(ctx, userID); err == nil && found && user.SignupEmail != "" {
				email, _ := json.Marshal(user.SignupEmail)
				values[AccountEmailKey] = email
				changed = true
			}
		}
	}
	if !changed {
		return base, nil
	}
	body, err := json.Marshal(values)
	if err != nil {
		return domain.AppConfig{}, fmt.Errorf("encode account app config: %w", err)
	}
	hashInput := append([]byte(strconv.Itoa(base.Hash)+"\x00"), body...)
	overlayHash := int(crc32.ChecksumIEEE(hashInput) & 0x7fffffff)
	if overlayHash == 0 || overlayHash == base.Hash {
		overlayHash = base.Hash + 1
	}
	return domain.AppConfig{Client: base.Client, Hash: overlayHash, JSON: body}, nil
}

// withClientFeatures sets news_feed and wallet_available on top of the code
// default or an operator's DB row, so TELESRV_NEWS_ENABLED and
// TELESRV_WALLET_ENABLED always win. Like email_signup_enabled, each enabled
// feature adds its own large odd offset to the hash, so toggling either one
// makes clients with a cached app config fetch the new one instead of getting
// notModified (adding news_feed at all bumped defaultAppConfigHash).
func withClientFeatures(cfg domain.AppConfig, newsEnabled, walletEnabled bool) domain.AppConfig {
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	hash := cfg.Hash
	news, wallet := `"disabled"`, "false"
	if newsEnabled {
		news = `"enabled"`
		hash += 2000029
	}
	if walletEnabled {
		wallet = "true"
		hash += 3000017
	}
	values["news_feed"] = json.RawMessage(news)
	values["wallet_available"] = json.RawMessage(wallet)
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

// IdentityKey is the app config key naming the server's identity method
// (release/EMAIL_IDENTITY_CONTRACT.md): "email" on email servers (later
// "login", "mnemonic"). Phone servers don't send it; clients read its absence
// as email_signup_enabled ? "email" : "phone".
const IdentityKey = "owpengram_identity"

// withIdentity adds owpengram_identity and points fragment_prefixes at the
// stand-in prefixes (email_signup_phone_prefixes) on servers whose identity
// is not the phone, on top of the code default or an operator's DB row. Phone
// servers get cfg back unchanged, byte for byte.
func withIdentity(cfg domain.AppConfig, emailSignupEnable bool, prefixes []string) domain.AppConfig {
	kind := domain.IdentityKindFor(emailSignupEnable)
	if !kind.HidesPhone() {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	kindJSON, err := json.Marshal(string(kind))
	if err != nil {
		return cfg
	}
	values[IdentityKey] = kindJSON
	signature := string(kind)
	if len(prefixes) > 0 {
		if prefixesJSON, err := json.Marshal(prefixes); err == nil {
			// WebK calls Array.some on fragment_prefixes: it stays an array.
			values["fragment_prefixes"] = prefixesJSON
			signature += "\x00" + string(prefixesJSON)
		}
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	hash := cfg.Hash + 8000009 + int(crc32.ChecksumIEEE([]byte(signature))&0x3fffff)
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

// withPremiumLimits overwrites every two-tier limit key
// (domain.PremiumLimits.AppConfigValues) with the enforced limits, on top of
// the code default or an operator's DB row, so the advertised values always
// match the server-side checks. When that changes the content, the hash
// moves by a deterministic offset derived from the values so cached clients
// refetch instead of getting notModified.
func withPremiumLimits(cfg domain.AppConfig, limits domain.PremiumLimits) domain.AppConfig {
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	changed := false
	var signature strings.Builder
	for _, item := range limits.AppConfigValues() {
		v := strconv.FormatInt(item.Value, 10)
		signature.WriteString(item.Key)
		signature.WriteByte('=')
		signature.WriteString(v)
		signature.WriteByte(';')
		if string(values[item.Key]) == v {
			continue
		}
		values[item.Key] = json.RawMessage(v)
		changed = true
	}
	if !changed {
		return cfg
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	hash := cfg.Hash + 4000037 + int(crc32.ChecksumIEEE([]byte(signature.String()))&0x3fffff)
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

// withMapTiles adds the tile URL template and attribution on top of the code
// default or an operator's DB row. The hash moves by an offset derived from
// both values, so cached clients refetch when they appear or change.
func withMapTiles(cfg domain.AppConfig, tileURL, attribution string) domain.AppConfig {
	if tileURL == "" {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	urlJSON, err := json.Marshal(tileURL)
	if err != nil {
		return cfg
	}
	values[MapTileURLKey] = urlJSON
	if attribution != "" {
		attrJSON, err := json.Marshal(attribution)
		if err != nil {
			return cfg
		}
		values[MapAttributionKey] = attrJSON
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	hash := cfg.Hash + 5000011 + int(crc32.ChecksumIEEE([]byte(tileURL+"\x00"+attribution))&0x3fffff)
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

// withTranslations sets translations_manual_enabled/translations_auto_enabled
// on top of the code default or an operator's DB row. Turning translation on
// moves the hash so cached clients refetch and show their translate buttons.
func withTranslations(cfg domain.AppConfig, available bool) domain.AppConfig {
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	state := `"disabled"`
	hash := cfg.Hash
	if available {
		state = `"enabled"`
		hash += 6000013
	}
	values["translations_manual_enabled"] = json.RawMessage(state)
	values["translations_auto_enabled"] = json.RawMessage(state)
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

// withTermsURLs adds the terms page URLs on top of the code default or an
// operator's DB row. The hash moves by an offset derived from the URLs, so
// cached clients refetch when they appear or change.
func withTermsURLs(cfg domain.AppConfig, urls TermsURLs) domain.AppConfig {
	if urls.TOS == "" {
		return cfg
	}
	values := make(map[string]json.RawMessage)
	if err := json.Unmarshal(cfg.JSON, &values); err != nil {
		return cfg
	}
	for key, value := range map[string]string{TOSURLKey: urls.TOS, StarsTOSURLKey: urls.Stars, PremiumTOSURLKey: urls.Premium} {
		if value == "" {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return cfg
		}
		values[key] = encoded
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(values); err != nil {
		return cfg
	}
	hash := cfg.Hash + 7000003 + int(crc32.ChecksumIEEE([]byte(urls.TOS+"\x00"+urls.Stars+"\x00"+urls.Premium))&0x3fffff)
	return domain.AppConfig{Client: cfg.Client, Hash: hash, JSON: bytes.TrimRight(body.Bytes(), "\n")}
}

func (s *Service) loadAppConfig(ctx context.Context) domain.AppConfig {
	if s == nil {
		return withPremiumLimits(withClientFeatures(defaultAppConfig("", false, nil), false, false), domain.CurrentPremiumLimits())
	}
	defaultCfg := defaultAppConfig(s.mapboxToken, s.emailSignupEnable, s.emailSignupPhonePrefixes)
	limits := s.advertisedPremiumLimits()
	s.appConfigOnce.Do(func() {
		if s.appConfigs == nil {
			s.appConfigCache = withIdentity(withTermsURLs(withTranslations(withPremiumPromoOrder(withPremiumGating(withMapTiles(withPremiumLimits(withClientFeatures(defaultCfg, s.newsEnabled, s.walletEnabled), limits), s.mapTileURL, s.mapAttribution), s.premiumGating), s.promoHide()), s.translationsAvailable), s.termsURLs), s.emailSignupEnable, s.emailSignupPhonePrefixes)
			return
		}
		cfg, found, err := s.appConfigs.GetAppConfig(ctx, tdesktopClient)
		// DB 行允许运维覆盖，但 hash 落后于代码默认值时视为陈旧（历史 seed 残留），
		// 以默认值为准——否则新增配置 key 永远被旧行遮蔽（曾导致 emojies_send_dice 未下发）。
		// 读失败也回退默认值(默认值恒有效),不让一次瞬时 DB 抖动污染整个进程生命周期的缓存。
		if err != nil || !found || cfg.Hash < defaultAppConfigHash {
			cfg = defaultCfg
		}
		s.appConfigCache = withIdentity(withTermsURLs(withTranslations(withPremiumPromoOrder(withPremiumGating(withMapTiles(withPremiumLimits(withClientFeatures(cfg, s.newsEnabled, s.walletEnabled), limits), s.mapTileURL, s.mapAttribution), s.premiumGating), s.promoHide()), s.translationsAvailable), s.termsURLs), s.emailSignupEnable, s.emailSignupPhonePrefixes)
	})
	return s.appConfigCache
}

// GetCountries 返回国家区号目录，hash 命中时返回 notModified。首次调用加载一次后缓存。
func (s *Service) GetCountries(ctx context.Context, langCode string, hash int) (domain.CountriesList, bool, error) {
	list := s.loadCountries(ctx)
	return list, hash != 0 && hash == list.Hash, nil
}

func (s *Service) loadCountries(ctx context.Context) domain.CountriesList {
	if s == nil || s.countries == nil {
		return defaultCountries()
	}
	s.countriesOnce.Do(func() {
		list, err := s.countries.ListCountries(ctx, "")
		if err != nil || len(list.Countries) == 0 {
			list = defaultCountries()
		}
		s.countriesCache = list
	})
	return s.countriesCache
}

// defaultCountries 返回内置国家区号目录:优先用 catalog 固化的官方全量(~235 国),
// 未 seed 时回退最小集(US/CN)。countries 表通常为空,故这就是生产实际下发的目录。
func defaultCountries() domain.CountriesList {
	if c := catalog.Countries(); len(c.Countries) > 0 {
		return c
	}
	return domain.CountriesList{
		Hash: 1,
		Countries: []domain.Country{
			{
				ISO2:        "US",
				DefaultName: "United States",
				CountryCodes: []domain.CountryCode{
					{CountryCode: "1", Prefixes: []string{""}, Patterns: []string{"XXX XXX XXXX"}},
				},
			},
			{
				ISO2:        "CN",
				DefaultName: "China",
				CountryCodes: []domain.CountryCode{
					{CountryCode: "86", Prefixes: []string{""}, Patterns: []string{"XXX XXXX XXXX"}},
				},
			},
		},
	}
}
