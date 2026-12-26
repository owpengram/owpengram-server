package auth

import (
	"context"
	"crypto/aes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotd/ige"
	"github.com/owpengram/owpengram-td/bin"
	mtcrypto "github.com/owpengram/owpengram-td/crypto"

	"telesrv/internal/domain"
	"telesrv/internal/geoip"
	"telesrv/internal/identity"
	"telesrv/internal/otpdelivery"
	"telesrv/internal/store"
)

// 登录错误。
var (
	ErrCodeExpired             = errors.New("phone code expired or not found")
	ErrCodeInvalid             = errors.New("phone code invalid")
	ErrEncryptedMessageInvalid = errors.New("encrypted message invalid")
	ErrExpiresAtInvalid        = errors.New("temporary auth key request expiry invalid")
	ErrTempAuthKeyEmpty        = errors.New("temporary auth key missing or expired")
	ErrTempAuthKeyAlreadyBound = errors.New("temporary auth key already bound")
	ErrAuthKeyPermEmpty        = errors.New("permanent auth key required")
	// ErrLoginCodeDeliveryUnavailable 表示已有账号的 app-code 没有可用的
	// durable message/event/outbox 投递边界。这是服务端配置错误，不能降级成
	// “继续返回 sentCode，等 signIn 后补发”。
	ErrLoginCodeDeliveryUnavailable = errors.New("login code durable delivery unavailable")
	// ErrLoginCodeDeliveryFailed 表示 durable 投递未成功。SendCode/ResendCode
	// 必须同时撤销刚写入的 CodeStore hash，防止客户拿到无法送达的码。
	ErrLoginCodeDeliveryFailed = errors.New("login code durable delivery failed")
	// ErrPhoneNumberInvalid 表示手机号为空或非纯数字/长度越界。
	// 0090 把 users.phone 唯一约束改为忽略空串的部分索引（bot 行 phone=''），
	// 因此 phone 校验必须前移到 auth 入口，否则 sendCode/signUp 可无限铸造
	// phone='' 的幽灵人类账号（且因 ByPhone('') 短路永远无法再登录）。
	ErrPhoneNumberInvalid = errors.New("phone number invalid")
	// ErrSystemUserLoginForbidden 表示内置系统账号被尝试绑定为普通业务会话。
	ErrSystemUserLoginForbidden = errors.New("system user login forbidden")
	// ErrAccountBanned: the account is frozen by moderation and the server
	// runs with frozen accounts banned (WithFrozenLoginBlock) -- no login code
	// is issued and no new authorization is bound. RPC maps it to
	// PHONE_NUMBER_BANNED.
	ErrAccountBanned = errors.New("account banned")
)

// AccountFreezeReader reads a user's moderation freeze state.
type AccountFreezeReader interface {
	AccountFreeze(ctx context.Context, userID int64) (domain.AccountFreeze, bool, error)
}

// WithFrozenLoginBlock makes every login path refuse frozen accounts: SendCode
// returns ErrAccountBanned for a frozen phone owner, and bind (the single
// choke point of sign-in, sign-up, password, QR/login-token, passkey,
// verified and bot logins) refuses to create an authorization for one.
func WithFrozenLoginBlock(freezes AccountFreezeReader) Option {
	return func(s *Service) { s.freezes = freezes }
}

// checkLoginNotFrozen returns ErrAccountBanned when frozen-login blocking is
// enabled and the user is frozen.
func (s *Service) checkLoginNotFrozen(ctx context.Context, userID int64) error {
	if s == nil || s.freezes == nil || userID == 0 {
		return nil
	}
	freeze, found, err := s.freezes.AccountFreeze(ctx, userID)
	if err != nil {
		return err
	}
	if found && freeze.Frozen {
		return ErrAccountBanned
	}
	return nil
}

const (
	codeChannelPhone              = store.PhoneCodeChannelPhone
	codeChannelSMS                = store.PhoneCodeChannelSMS
	codeChannelEmailLogin         = store.PhoneCodeChannelEmailLogin
	codeChannelEmailSetupRequired = store.PhoneCodeChannelEmailSetupRequired
	loginCodeRollbackTimeout      = 2 * time.Second
)

// validPhone 校验规范化后的手机号：5-32 位纯数字（上限对齐 users.phone 列宽）。
// 核心目的是拒绝空/非数字 phone（防 0090 partial index 下无限铸造幽灵账号），
// 长度上限从宽，不强求 E.164 精确位数（测试常用更长的唯一 phone）。
func validPhone(phone string) bool {
	return domain.ValidPhone(phone)
}

func systemUserLoginForbidden(u domain.User) bool {
	// Login-facing callers deliberately use the same non-enumerating error for
	// reserved identities and irreversible tombstones. The durable authorization
	// store repeats the deleted check under the user lock to close the TOCTOU gap.
	return u.Deleted || domain.IsSystemUserID(u.ID)
}

func systemLoginPhoneForbidden(phone string) bool {
	_, ok := domain.SystemUserByPhone(phone)
	return ok
}

// Service 实现登录/注册业务。默认保留开发固定码；配置外部 provider
// 后生成随机验证码并通过 otpdelivery 投递。已有账号的外部投递是 durable
// 777000 App-code 的附加渠道，不能替换或削弱原有消息事实。
type Service struct {
	// freezes, when set, bans frozen accounts from logging in (see
	// WithFrozenLoginBlock).
	freezes                AccountFreezeReader
	users                  store.UserStore
	auths                  store.AuthorizationStore
	codes                  store.CodeStore
	authKeys               store.AuthKeyStore
	tempKeys               store.TempAuthKeyBindingStore
	passwords              store.PasswordStore
	messages               store.MessageStore
	dialogs                store.DialogStore
	loginCodeDelivery      store.LoginCodeDeliveryStore
	bots                   store.BotStore
	fixedCode              string
	codeTTL                time.Duration
	codeMaxAttempts        int
	loginEmails            loginEmailStore
	loginEmailSender       otpdelivery.Sender
	phoneCodeSender        otpdelivery.Sender
	otpDeliveryFailure     func(context.Context, otpdelivery.Request, error)
	phoneCodeLength        int
	loginEmailEnabled      bool
	loginEmailRequireSetup bool
	loginEmailCodeLength   int
	// emailSignupEnabled 打开后，888 前缀的合成号码（domain.EncodeEmailPhone）
	// 在 sendCode 阶段直接解码出邮箱、复用登录邮箱同一投递通道发码，与
	// loginEmailEnabled（手机号账号的第二验证渠道）是两条独立开关。
	emailSignupEnabled bool
	// emailSignupPhonePrefixes 是 SignUp 时随机挑选的账号展示号码号段前缀
	// 列表（domain.NewEmailSignupDisplayPhone）；与 emailSignupEnabled 本身
	// 用的合成 wire 号码前缀（固定 "888"，见 domain.EncodeEmailPhone）无关。
	// 为空时退回默认 "0"（domain.AnonymousPhonePrefix）。
	emailSignupPhonePrefixes []string
	// emailDomains (TELESRV_EMAIL_ALLOWED_DOMAINS) gates which email domains
	// may create a new email-signup account; empty allows all. Existing
	// accounts sign in regardless.
	emailDomains domain.EmailDomainAllowlist
	// premiumGrantMonths 是新注册账号默认赠送的会员月数；0 表示关闭赠送。
	premiumGrantMonths int
	// geo resolves {{location}} in login notices; nil leaves it as the IP.
	geo geoip.Resolver
	// starsGuard, when set (WithStarsGrantGuard), lets SignUp withhold the
	// Stars starting grant for a device+IP fingerprint that already
	// received one on a different account. nil skips the check entirely.
	starsGuard starsGrantGuard
	// stickerSets/defaultStickerSetID：新注册账号默认安装的贴纸集（见 WithDefaultStickerSet）。
	stickerSets         userStickerSetInstaller
	defaultStickerSetID int64
	// welcomeMessageIdentity 是 identity.Store 的共享实例，recordWelcomeMessage
	// 每次调用都重新读取（不缓存），使 admin 面板对登录通知模板的修改无需重启即可
	// 生效 -- 与 identity 包自身的设计契约一致。nil 时该来源被跳过，直接落到
	// welcomeMessage{Phone,Email}Default。
	welcomeMessageIdentity     *identity.Store
	welcomeMessagePhoneDefault string
	welcomeMessageEmailDefault string
	// loginCodeMessageIdentity/loginCodeMessageEnvDefault mirror
	// welcomeMessageIdentity/welcomeMessage{Phone,Email}Default above, for
	// the 777000 login-code delivery message instead of the post-sign-in
	// welcome notification -- see WithLoginCodeMessageTemplate and
	// resolveLoginCodeMessageTemplate. There is only one env default (not
	// per-method) because the login-code message never varies by channel.
	loginCodeMessageIdentity   *identity.Store
	loginCodeMessageEnvDefault string
	// autoSubscribeJoiner/IDs join every newly registered account into the
	// configured channels (best effort). nil or empty disables it.
	autoSubscribeJoiner AutoSubscribeJoiner
	autoSubscribeIDs    []int64
	// loginGuard is the login-history / IP-ban hook (WithLoginGuard); nil disables it.
	loginGuard LoginGuard
}

type loginEmailStore interface {
	LoginEmailByPhone(ctx context.Context, phone string) (string, bool, error)
	SetLoginEmail(ctx context.Context, userID int64, email string) error
}

// loginEmailOwnerLookup is the optional loginEmailStore capability that finds
// the account whose login email is a given address (account.Service).
type loginEmailOwnerLookup interface {
	LoginEmailOwner(ctx context.Context, email string) (int64, bool, error)
}

// loginEmailAvailability is the optional loginEmailStore capability
// (account.Service) that reports whether email may become userID's login
// email (userID 0: a new account), without writing anything.
type loginEmailAvailability interface {
	LoginEmailAvailable(ctx context.Context, userID int64, email string) error
}

type LoginEmailOptions struct {
	Enabled      bool
	RequireSetup bool
	CodeLength   int
	Store        loginEmailStore
	Sender       otpdelivery.Sender
}

type authorizationRevoker interface {
	RevokeByHash(ctx context.Context, userID, hash int64) (domain.Authorization, bool, error)
	RevokeByUserExcept(ctx context.Context, userID int64, keepAuthKeyID [8]byte) ([]domain.Authorization, error)
}

// Option 调整登录服务的可选依赖。
type Option func(*Service)

// WithLoginMessages 在新用户注册成功后写入官方系统账号的首条登录消息与会话摘要。
// 已有账号的 app 验证码必须在 auth.sendCode/resendCode 阶段通过
// WithLoginCodeDelivery 持久化，禁止在 signIn 成功后补发。
// AutoSubscribeJoiner is the channel-join capability the sign-up
// auto-subscribe hook needs; *channels.Service satisfies it.
type AutoSubscribeJoiner interface {
	JoinChannel(ctx context.Context, userID, channelID int64, date int) (domain.CreateChannelResult, error)
}

// WithAutoSubscribe joins every newly registered account into channelIDs
// (TELESRV_AUTOSUBSCRIBE_CHANNELS). Ported from gramsrv e14c550d.
func WithAutoSubscribe(joiner AutoSubscribeJoiner, channelIDs []int64) Option {
	return func(s *Service) {
		s.autoSubscribeJoiner = joiner
		s.autoSubscribeIDs = channelIDs
	}
}

// WithGeoIP lets login notices show a country/region for {{location}}. The
// lookup only runs when the template actually uses {{location}}.
func WithGeoIP(resolver geoip.Resolver) Option {
	return func(s *Service) { s.geo = resolver }
}

func WithLoginMessages(messages store.MessageStore, dialogs store.DialogStore) Option {
	return func(s *Service) {
		s.messages = messages
		s.dialogs = dialogs
	}
}

// WithLoginWelcomeMessages configures the resolution chain for the 777000
// login-notification message's template text (see
// domain.ResolveWelcomeMessageTemplate): store is read fresh on every
// recordWelcomeMessage call (never cached, so admin-panel edits apply with
// no restart), and phoneDefault/emailDefault are the config-supplied env-var
// fallbacks (Config.WelcomeMessage{Phone,Email}Template), used whenever the
// panel hasn't set an override. A nil store just skips that source.
func WithLoginWelcomeMessages(store *identity.Store, phoneDefault, emailDefault string) Option {
	return func(s *Service) {
		s.welcomeMessageIdentity = store
		s.welcomeMessagePhoneDefault = phoneDefault
		s.welcomeMessageEmailDefault = emailDefault
	}
}

// WithLoginCodeMessageTemplate configures the resolution chain for the
// 777000 login-code delivery message's template text (see
// domain.ResolveLoginCodeMessageTemplate): store is read fresh on every
// deliverLoginCode/recordLoginMessage call (never cached, so admin-panel
// edits apply with no restart), and envDefault is the config-supplied
// env-var fallback (Config.LoginCodeMessageTemplate), used whenever the
// panel hasn't set an override. A nil store just skips that source. Callers
// normally pass the same *identity.Store instance already wired via
// WithLoginWelcomeMessages, since both read/write the same identity.json.
func WithLoginCodeMessageTemplate(store *identity.Store, envDefault string) Option {
	return func(s *Service) {
		s.loginCodeMessageIdentity = store
		s.loginCodeMessageEnvDefault = envDefault
	}
}

// resolveLoginCodeMessageTemplate resolves the 777000 login-code message
// template fresh on every call (never cached), mirroring
// recordWelcomeMessage's "always read fresh" contract so an admin-panel
// edit takes effect with no restart. Every caller of
// domain.OfficialLoginCodeMessage in this service must go through here
// rather than hardcoding its own copy of the template.
func (s *Service) resolveLoginCodeMessageTemplate() string {
	panelOverride := ""
	if s.loginCodeMessageIdentity != nil {
		if info, err := s.loginCodeMessageIdentity.Get(); err == nil {
			panelOverride = info.LoginCodeMessageTemplate
		}
	}
	return domain.ResolveLoginCodeMessageTemplate(panelOverride, s.loginCodeMessageEnvDefault)
}

// WithLoginCodeDelivery 注入已有账号 app-code 的 durable 投递边界。
// 实现必须以 user_id + phone_code_hash 幂等，并原子写入 777000
// message/dialog/user update event/dispatch outbox。
func WithLoginCodeDelivery(delivery store.LoginCodeDeliveryStore) Option {
	return func(s *Service) {
		s.loginCodeDelivery = delivery
	}
}

// WithPasswords lets sign-in stop at SESSION_PASSWORD_NEEDED for 2FA accounts.
func WithPasswords(passwords store.PasswordStore) Option {
	return func(s *Service) {
		s.passwords = passwords
	}
}

// WithBotLogin 启用 auth.importBotAuthorization 的 bot token 登录。
func WithBotLogin(bots store.BotStore) Option {
	return func(s *Service) {
		s.bots = bots
	}
}

// WithPremiumGrant 让新注册账号默认获得 months 个月会员（0 = 关闭赠送）。
// 存量账号的同等赠送由迁移 0094 一次性 backfill。
func WithPremiumGrant(months int) Option {
	return func(s *Service) {
		s.premiumGrantMonths = months
	}
}

// starsGrantGuard lets SignUp withhold the Stars starting grant when the
// new account's device+IP fingerprint was already used by another account
// (app/stars.Service.GuardStartingGrant satisfies it as-is). A narrow port,
// primitives only, for the same reason every other cross-app dependency in
// this file is: it must not import app/stars just to call one method.
// Optional -- nil (the default) leaves the grant fully lazy, exactly as
// before this guard existed.
type starsGrantGuard interface {
	GuardStartingGrant(ctx context.Context, userID int64, deviceModel, systemVersion, platform, ip string) (bool, error)
}

// WithStarsGrantGuard enables the device+IP duplicate check on the starting
// grant. See starsGrantGuard's doc comment.
func WithStarsGrantGuard(g starsGrantGuard) Option {
	return func(s *Service) {
		s.starsGuard = g
	}
}

// userStickerSetInstaller 是 WithDefaultStickerSet 所需的最小写入面。
type userStickerSetInstaller interface {
	InstallUserStickerSet(ctx context.Context, userID int64, setID int64, kind domain.StickerSetKind, archived bool, installedDate int) error
}

// WithDefaultStickerSet 让新注册账号自动安装一个默认贴纸集（setID<=0 关闭）。
// 存量账号的同等安装由迁移 20260721202007 一次性 backfill。
func WithDefaultStickerSet(installer userStickerSetInstaller, setID int64) Option {
	return func(s *Service) {
		s.stickerSets = installer
		s.defaultStickerSetID = setID
	}
}

func WithCodeTTL(ttl time.Duration) Option {
	return func(s *Service) {
		if ttl > 0 {
			s.codeTTL = ttl
		}
	}
}

func WithCodeMaxAttempts(max int) Option {
	return func(s *Service) {
		if max > 0 {
			s.codeMaxAttempts = max
		}
	}
}

func WithLoginEmail(opts LoginEmailOptions) Option {
	return func(s *Service) {
		s.loginEmailEnabled = opts.Enabled
		s.loginEmailRequireSetup = opts.RequireSetup
		s.loginEmailCodeLength = opts.CodeLength
		if s.loginEmailCodeLength <= 0 {
			s.loginEmailCodeLength = 6
		}
		s.loginEmails = opts.Store
		s.loginEmailSender = opts.Sender
	}
}

// WithEmailSignup 打开「邮箱即身份」登录方式：见 emailSignupEnabled 字段注释。
// 邮件投递复用 WithLoginEmail 注入的 loginEmailSender，调用方需保证两条配置
// 共用同一组 SMTP 设置时任一开关打开都会构造好 sender（见 internal/config 校验）。
func WithEmailSignup(enabled bool) Option {
	return func(s *Service) {
		s.emailSignupEnabled = enabled
	}
}

// WithEmailAllowedDomains restricts new email-signup accounts to these email
// domains (exact match, see domain.EmailDomainAllowlist). Empty = no limit.
func WithEmailAllowedDomains(domains []string) Option {
	return func(s *Service) {
		s.emailDomains = domain.NewEmailDomainAllowlist(domains)
	}
}

// WithEmailSignupPhonePrefixes 设置 SignUp 展示号码随机挑选的号段前缀列表
// （见 emailSignupPhonePrefixes 字段注释）。
func WithEmailSignupPhonePrefixes(prefixes []string) Option {
	return func(s *Service) {
		s.emailSignupPhonePrefixes = prefixes
	}
}

// WithPhoneCodeDelivery enables an external SMS delivery provider. Existing
// accounts keep their durable 777000 App-code and receive the same code through
// the provider as an additional channel. A nil sender preserves development
// behavior.
func WithPhoneCodeDelivery(sender otpdelivery.Sender, length int) Option {
	return func(s *Service) {
		s.phoneCodeSender = sender
		if length > 0 {
			s.phoneCodeLength = length
		}
	}
}

// WithOTPDeliveryFailureObserver observes failures of an additional provider
// delivery after an existing account already has a durable 777000 App-code.
// Observers must not log the recipient or code.
func WithOTPDeliveryFailureObserver(observer func(context.Context, otpdelivery.Request, error)) Option {
	return func(s *Service) {
		s.otpDeliveryFailure = observer
	}
}

// NewService 创建登录服务。fixedCode 为开发固定验证码。
func NewService(users store.UserStore, auths store.AuthorizationStore, codes store.CodeStore, authKeys store.AuthKeyStore, tempKeys store.TempAuthKeyBindingStore, fixedCode string, opts ...Option) *Service {
	s := &Service{users: users, auths: auths, codes: codes, authKeys: authKeys, tempKeys: tempKeys, fixedCode: fixedCode, codeTTL: 5 * time.Minute, codeMaxAttempts: 5, loginEmailCodeLength: 6, phoneCodeLength: 5}
	if linker, ok := auths.(store.AuthKeyAuthorityLinker); ok && authKeys != nil {
		linker.LinkAuthKeyAuthority(authKeys)
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// BindTempAuthKey 校验并记录 TDesktop PFS temp→perm auth key 绑定。
func (s *Service) BindTempAuthKey(ctx context.Context, sessionID int64, binding domain.TempAuthKeyBinding) (domain.TempAuthKeyBindingResult, error) {
	var validated domain.TempAuthKeyBindingResult
	if s.authKeys != nil {
		inner, protocolExpiresAt, result, err := s.validateBindTempAuthKey(ctx, sessionID, binding)
		if err != nil {
			return domain.TempAuthKeyBindingResult{}, err
		}
		validated = result
		binding.TempSessionID = inner.TempSessionID
		// The bind request's expires_at is a signed client assertion. TDesktop
		// intentionally adds a small grace interval, while Android derives its
		// value at handshake completion. Retention and edge admission must use the
		// server's p_q_inner_data_temp lifetime, never the client value.
		binding.ExpiresAt = protocolExpiresAt
	}
	if binding.ExpiresAt <= int(time.Now().Unix()) {
		// The edge may admit the frame immediately before the temporary key's
		// absolute boundary and the encrypted proof may cross it. This is a temp-key
		// rotation condition, never a destructive permanent-key proof failure.
		return domain.TempAuthKeyBindingResult{}, ErrTempAuthKeyEmpty
	}
	if s.tempKeys == nil {
		return validated, nil
	}
	result, err := s.tempKeys.SaveWithState(ctx, binding)
	if err != nil {
		if errors.Is(err, store.ErrTempAuthKeyAlreadyBound) {
			return domain.TempAuthKeyBindingResult{}, ErrTempAuthKeyAlreadyBound
		}
		if errors.Is(err, store.ErrAuthKeyBindingInvalid) {
			return domain.TempAuthKeyBindingResult{}, s.classifyBindingStoreInvalid(ctx, binding)
		}
		return domain.TempAuthKeyBindingResult{}, err
	}
	return result, nil
}

// ResolveAuthKey 将已绑定的 temp auth_key 解析为对应 perm auth_key。
//
// temp→perm 是握手/绑定形成的协议身份关系，与 perm 当前是否登录完全无关。即使
// auth.logOut 已删除 authorization，只要绑定仍存在，后续登录 RPC 也必须继续落到同一
// perm key，绝不能把 raw temp key 当成新的业务身份。协议过期由 mtprotoedge 在解密/RPC
// 之前返回 -404 并关闭连接；这里不再用 authorization 状态猜测 key 类型。
func (s *Service) ResolveAuthKey(ctx context.Context, authKeyID [8]byte) ([8]byte, bool, error) {
	if s == nil || s.tempKeys == nil {
		return [8]byte{}, false, nil
	}
	binding, found, err := s.tempKeys.GetByTemp(ctx, authKeyID)
	if err != nil || !found {
		return [8]byte{}, found, err
	}
	return authKeyIDFromInt64(binding.PermAuthKeyID), true, nil
}

// UserID 返回 auth_key 当前绑定的用户。未登录、或两步验证未完成时 found=false。
func (s *Service) UserID(ctx context.Context, authKeyID [8]byte) (int64, bool, error) {
	if s == nil || s.auths == nil || s.users == nil {
		return 0, false, nil
	}
	a, found, err := s.auths.ByAuthKey(ctx, authKeyID)
	if err != nil {
		return 0, false, err
	}
	if !found {
		// A key with no login of its own may still be a secondary (media/file
		// DC) key bound by auth.importAuthorization to a live parent login.
		return s.importedUserID(ctx, authKeyID)
	}
	if a.PasswordPending {
		// 两步验证未完成：业务鉴权视为未登录，仅允许 auth.checkPassword 继续。
		return 0, false, nil
	}
	u, userFound, err := s.users.ByID(ctx, a.UserID)
	if err != nil {
		return 0, false, err
	}
	if !userFound || systemUserLoginForbidden(u) {
		// A stale row can exist only after an interrupted/legacy path. Fail closed
		// before it reaches the Router auth cache and retire it opportunistically.
		_ = s.auths.Delete(ctx, authKeyID)
		return 0, false, nil
	}
	return a.UserID, true, nil
}

// PendingPasswordUserID 返回处于"待两步验证"状态的 auth_key 对应的用户。
// UserID 对 password_pending 的 auth_key 返回未登录，auth.checkPassword 借此仍能定位待验证用户。
func (s *Service) PendingPasswordUserID(ctx context.Context, authKeyID [8]byte) (int64, bool, error) {
	if s == nil || s.auths == nil || s.users == nil {
		return 0, false, nil
	}
	a, found, err := s.auths.ByAuthKey(ctx, authKeyID)
	if err != nil || !found || !a.PasswordPending {
		return 0, false, err
	}
	u, userFound, err := s.users.ByID(ctx, a.UserID)
	if err != nil {
		return 0, false, err
	}
	if !userFound || systemUserLoginForbidden(u) {
		_ = s.auths.Delete(ctx, authKeyID)
		return 0, false, nil
	}
	return a.UserID, true, nil
}

// CompletePasswordSignIn 在两步验证通过后清除 password_pending，使 auth_key 转为完全授权。
func (s *Service) CompletePasswordSignIn(ctx context.Context, authKeyID [8]byte, expectedUserID int64) error {
	if s == nil || s.auths == nil {
		return nil
	}
	if expectedUserID == 0 {
		return store.ErrAuthorizationStateChanged
	}
	if err := s.auths.MarkPasswordPassed(ctx, authKeyID, expectedUserID); err != nil {
		return err
	}
	// Revalidate the active account after the CAS promotion before Router caches
	// or binds the session. Account deletion can still linearize immediately
	// after the update and must leave the caller unauthorized.
	if userID, found, err := s.UserID(ctx, authKeyID); err != nil {
		return err
	} else if !found || userID != expectedUserID {
		return ErrSystemUserLoginForbidden
	}
	// This is where a 2FA account's sign-in actually finishes — finishSignIn
	// deliberately skipped the welcome message while password_pending.
	if a, found, err := s.auths.ByAuthKey(ctx, authKeyID); err == nil && found {
		if u, found, err := s.users.ByID(ctx, a.UserID); err == nil && found {
			s.recordWelcomeMessage(ctx, u, loginClientInfo(a))
		}
	}
	return nil
}

// SendCode 为 phone 生成 phone_code_hash，按配置选择开发 app code、登录邮箱 code
// 或登录邮箱 setup-required 状态，返回 hash。
func (s *Service) SendCode(ctx context.Context, phone string) (string, error) {
	phone = normalizePhone(phone)
	if !validPhone(phone) {
		return "", ErrPhoneNumberInvalid
	}
	if systemLoginPhoneForbidden(phone) {
		return "", ErrSystemUserLoginForbidden
	}
	existing, found, err := s.currentPhoneOwner(ctx, phone)
	if err != nil {
		return "", fmt.Errorf("lookup login-code recipient: %w", err)
	}
	if found && systemUserLoginForbidden(existing) {
		return "", ErrSystemUserLoginForbidden
	}
	if found {
		if err := s.checkLoginNotFrozen(ctx, existing.ID); err != nil {
			return "", err
		}
	}
	if err := s.checkLoginGuard(ctx, ""); err != nil {
		return "", err
	}
	issuedUserID := int64(0)
	if found {
		issuedUserID = existing.ID
	}
	if s.emailSignupEnabled {
		if email, ok := domain.DecodeEmailPhone(phone); ok {
			// A new account may only be created with an allowed email
			// domain (TELESRV_EMAIL_ALLOWED_DOMAINS); an existing account
			// keeps signing in whatever its domain. PHONE_NUMBER_INVALID is
			// what the email-signup screens of both clients show as
			// "invalid email".
			if !found && !s.emailDomains.Allows(email) {
				return "", ErrPhoneNumberInvalid
			}
			return s.createEmailLoginCode(ctx, phone, email, issuedUserID)
		}
		// On an email-signup server new accounts are created by email only.
		// A real phone number that no account owns yet is refused up front:
		// the server never sends SMS, so it cannot prove the number exists,
		// and letting it through would let anyone register made-up numbers.
		// Existing phone accounts still sign in through the fallback below.
		if !found {
			return "", ErrPhoneNumberInvalid
		}
		// An existing real-phone account signs in through the login email it
		// already has bound (resolved below), or by a real SMS code when an SMS
		// gateway is configured. Without either there is no way to prove
		// ownership: the phone-code fallback would hand out the fixed dev code.
		if s.loginEmails == nil && s.phoneCodeSender == nil {
			return "", ErrPhoneNumberInvalid
		}
	}
	// A real (non-encoded) phone number reaching here on an email-signup
	// server is someone using the client's explicit "log in by phone number"
	// fallback (see EmailSignupWidget) — a real phone is otherwise
	// unreachable from the intro flow. This server never sends real SMS, so
	// that account must get a login email bound immediately: force the setup
	// gate on regardless of the raw TELESRV_LOGIN_EMAIL_REQUIRE_SETUP config.
	if (s.loginEmailEnabled || s.emailSignupEnabled) && s.loginEmails != nil {
		email, found, err := s.loginEmails.LoginEmailByPhone(ctx, phone)
		if err != nil {
			return "", err
		}
		if found && strings.TrimSpace(email) != "" {
			return s.createEmailLoginCode(ctx, phone, email, issuedUserID)
		}
		if s.requireLoginEmailSetup() {
			if issuedUserID != 0 {
				// The setup flow proves nothing about the phone: whoever types
				// an existing account's number could bind their own email to
				// it and sign in. An existing account without a login email
				// proves ownership by a phone code instead. An email-signup
				// server without an SMS gateway has only the fixed dev code,
				// so there it cannot sign in on a new device at all -- it binds
				// an email from a logged-in session or uses QR login. Same
				// error as an unknown number, so the answer does not reveal
				// which numbers have accounts.
				if s.emailSignupEnabled && s.phoneCodeSender == nil {
					return "", ErrPhoneNumberInvalid
				}
				return s.createPhoneCode(ctx, phone, issuedUserID)
			}
			return s.createSetupRequiredCode(ctx, phone, issuedUserID)
		}
	}
	return s.createPhoneCode(ctx, phone, issuedUserID)
}

// requireLoginEmailSetup reports whether a phone-number account without a
// bound login email must set one up before it can finish signing in/up. This
// is forced on for every real phone number once email-signup is enabled —
// see SendCode — independent of the raw TELESRV_LOGIN_EMAIL_REQUIRE_SETUP
// config value, since this server has no real SMS delivery to fall back to.
func (s *Service) requireLoginEmailSetup() bool {
	return s.loginEmailRequireSetup || s.emailSignupEnabled
}

// currentPhoneOwner resolves the account currently identified by a wire
// phone value. For email-signup phones (see domain.EncodeEmailPhone) the
// account's real users.phone is a short, unrelated "888" display number
// (domain.NewEmailSignupDisplayPhone) assigned at SignUp — the wire value
// itself is never stored — so lookup goes through the decoded email and
// User.SignupEmail instead of ByPhone. Every owner-drift/idempotency
// invariant elsewhere in this file (issuedOwnerMatches, verifyLoginCode,
// SignUp's occupied checks, ...) is expressed purely in terms of "the
// account currentPhoneOwner resolves to", so fixing this one lookup keeps
// all of them correct for email-signup phones with no further changes.
func (s *Service) currentPhoneOwner(ctx context.Context, phone string) (domain.User, bool, error) {
	if s == nil || s.users == nil {
		return domain.User{}, false, fmt.Errorf("user store is not configured")
	}
	if s.emailSignupEnabled {
		if email, ok := domain.DecodeEmailPhone(phone); ok {
			return s.accountByEmail(ctx, email)
		}
	}
	return s.users.ByPhone(ctx, phone)
}

// accountByEmail resolves email sign-in. The account whose signup email it
// is comes first; otherwise an account registered with a phone number whose
// login email (the code channel) it is. Those accounts used to be reachable
// only by typing their number, and their numbers are anonymous placeholders
// that may change, so the address they verified must reach them too.
//
// One inbox is one identity: both lookups also match any other address of
// the same inbox (domain.CanonicalEmail -- Gmail dots, "+tag"), so moving
// the dots of an existing address signs in to that account instead of
// creating a new one. Inboxes that already hold several accounts (made
// before this rule) resolve in this order: the exact address as a signup
// email, the exact address as a login email, then the same inbox as a signup
// email (oldest live account first), then as a login email; a deleted
// account only when nothing live matches (its address stays burned).
func (s *Service) accountByEmail(ctx context.Context, email string) (domain.User, bool, error) {
	u, found, err := s.users.ByEmail(ctx, email)
	if err != nil {
		return domain.User{}, false, err
	}
	if found && strings.EqualFold(strings.TrimSpace(u.SignupEmail), strings.TrimSpace(email)) {
		return u, true, nil
	}
	owner, ownerFound, ownerExact, err := s.loginEmailOwnerAccount(ctx, email)
	if err != nil {
		return domain.User{}, false, err
	}
	switch {
	case ownerFound && ownerExact:
		return owner, true, nil
	case found && !u.Deleted:
		return u, true, nil
	case ownerFound:
		return owner, true, nil
	case found:
		return u, true, nil
	}
	return domain.User{}, false, nil
}

// loginEmailOf is the optional loginEmailStore capability (account.Service)
// that returns an account's own login email.
type loginEmailOf interface {
	LoginEmail(ctx context.Context, userID int64) (string, bool, error)
}

// loginEmailOwnerAccount finds the live account whose login email is email's
// inbox; exact reports whether its login email is email itself.
func (s *Service) loginEmailOwnerAccount(ctx context.Context, email string) (domain.User, bool, bool, error) {
	lookup, ok := s.loginEmails.(loginEmailOwnerLookup)
	if !ok || s.loginEmails == nil {
		return domain.User{}, false, false, nil
	}
	userID, found, err := lookup.LoginEmailOwner(ctx, email)
	if err != nil || !found || userID == 0 {
		return domain.User{}, false, false, err
	}
	u, found, err := s.users.ByID(ctx, userID)
	if err != nil || !found || u.Deleted || u.Bot {
		return domain.User{}, false, false, err
	}
	exact := false
	if of, ok := s.loginEmails.(loginEmailOf); ok {
		current, has, err := of.LoginEmail(ctx, userID)
		if err != nil {
			return domain.User{}, false, false, err
		}
		exact = has && strings.EqualFold(strings.TrimSpace(current), strings.TrimSpace(email))
	}
	return u, true, exact, nil
}

func (s *Service) issuedOwnerMatches(ctx context.Context, phone string, issuedUserID int64) (bool, error) {
	current, found, err := s.currentPhoneOwner(ctx, phone)
	if err != nil {
		return false, err
	}
	currentUserID := int64(0)
	if found {
		currentUserID = current.ID
	}
	return currentUserID == issuedUserID, nil
}

func (s *Service) ensureIssuedOwnerAfterSet(ctx context.Context, hash string, rec store.PhoneCode) error {
	matches, err := s.issuedOwnerMatches(ctx, rec.Phone, rec.IssuedUserID)
	if err == nil && matches {
		return nil
	}
	cause := err
	if cause == nil {
		cause = ErrCodeInvalid
	}
	return s.rollbackUndeliveredCode(ctx, hash, cause)
}

func (s *Service) invalidateLoginCodeDetached(ctx context.Context, hash, phone string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginCodeRollbackTimeout)
	defer cancel()
	_, _ = s.codes.InvalidateLoginCode(cleanupCtx, hash, phone)
}

func (s *Service) createPhoneCode(ctx context.Context, phone string, existingUserID int64) (string, error) {
	hash, err := randomHex(8)
	if err != nil {
		return "", err
	}
	code := s.fixedCode
	channel := codeChannelPhone
	deliveryID := ""
	if s.phoneCodeSender != nil {
		code, err = randomDigits(s.phoneCodeLength)
		if err != nil {
			return "", err
		}
		deliveryID, err = otpdelivery.NewDeliveryID()
		if err != nil {
			return "", err
		}
		channel = codeChannelSMS
	}
	rec := store.PhoneCode{
		Version:      store.PhoneCodeVersionCurrent,
		IssuedUserID: existingUserID,
		Phone:        phone,
		Code:         code,
		DeliveryID:   deliveryID,
		Channel:      channel,
		MaxAttempts:  s.codeMaxAttempts,
	}
	expiresAt := time.Now().Add(s.codeTTL)
	if err := s.codes.Set(ctx, hash, rec, s.codeTTL); err != nil {
		return "", fmt.Errorf("store code: %w", err)
	}
	if err := s.ensureIssuedOwnerAfterSet(ctx, hash, rec); err != nil {
		return "", err
	}
	// Existing accounts always retain the original durable App-code path. Commit
	// it before attempting the external mirror so a provider cannot replace the
	// message fact or leave an externally disclosed code without local state.
	if existingUserID != 0 {
		if err := s.deliverLoginCode(ctx, existingUserID, hash, code); err != nil {
			return "", s.rollbackUndeliveredCode(ctx, hash, err)
		}
		if err := s.ensureIssuedOwnerAfterSet(ctx, hash, rec); err != nil {
			return "", err
		}
	}
	if s.phoneCodeSender != nil {
		request := otpdelivery.Request{
			DeliveryID: deliveryID,
			Purpose:    otpdelivery.PurposeLoginSMS,
			Channel:    otpdelivery.ChannelSMS,
			Recipient:  phone,
			Code:       code,
			ExpiresAt:  expiresAt,
		}
		if existingUserID != 0 {
			s.deliverOTPWithAppFallback(ctx, s.phoneCodeSender, request)
		} else if err := deliverOTP(ctx, s.phoneCodeSender, request); err != nil {
			return "", s.rollbackUndeliveredCode(ctx, hash, fmt.Errorf("send login SMS code: %w", err))
		}
		if err := s.ensureIssuedOwnerAfterSet(ctx, hash, rec); err != nil {
			return "", err
		}
		return hash, nil
	}
	// 新手机号还没有 owner/dialog，不能在签发阶段创建 777000 消息；
	// 已有账号的 App-code 已在上面的 provider 分支之前 durable 提交。
	return hash, nil
}

func (s *Service) deliverLoginCode(ctx context.Context, userID int64, phoneCodeHash, code string) error {
	if s.loginCodeDelivery == nil {
		return ErrLoginCodeDeliveryUnavailable
	}
	now := time.Now()
	if _, err := s.loginCodeDelivery.DeliverLoginCodeMessage(ctx, domain.LoginCodeDeliveryRequest{
		UserID:        userID,
		PhoneCodeHash: phoneCodeHash,
		Code:          code,
		Template:      s.resolveLoginCodeMessageTemplate(),
		Date:          int(now.Unix()),
		ExpiresAt:     now.Add(s.codeTTL).Unix(),
	}); err != nil {
		return errors.Join(ErrLoginCodeDeliveryFailed, err)
	}
	return nil
}

func (s *Service) rollbackUndeliveredCode(ctx context.Context, phoneCodeHash string, cause error) error {
	// lib/pq can report an I/O failure after COMMIT reached PostgreSQL. In that
	// state deleting the code could turn an already delivered 777000 message
	// into an unusable login attempt. Preserve it and let the delivery receipt
	// make the retry idempotent.
	if errors.Is(cause, domain.ErrLoginCodeDeliveryCommitAmbiguous) {
		return cause
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginCodeRollbackTimeout)
	defer cancel()
	if err := s.codes.Del(cleanupCtx, phoneCodeHash); err != nil {
		return errors.Join(cause, fmt.Errorf("rollback undelivered login code: %w", err))
	}
	return cause
}

func (s *Service) createSetupRequiredCode(ctx context.Context, phone string, issuedUserID int64) (string, error) {
	// Login-email setup is only for a number that has no account yet: for an
	// existing account it would let anyone who knows the number take it over
	// (see SendCode). Also guards ResendCode re-issuing an old setup record.
	if issuedUserID != 0 {
		return "", ErrPhoneNumberInvalid
	}
	hash, err := randomHex(8)
	if err != nil {
		return "", err
	}
	if err := s.codes.Set(ctx, hash, store.PhoneCode{
		Version:      store.PhoneCodeVersionCurrent,
		IssuedUserID: issuedUserID,
		Phone:        phone,
		Channel:      codeChannelEmailSetupRequired,
		MaxAttempts:  s.codeMaxAttempts,
	}, s.codeTTL); err != nil {
		return "", fmt.Errorf("store code: %w", err)
	}
	if err := s.ensureIssuedOwnerAfterSet(ctx, hash, store.PhoneCode{Phone: phone, IssuedUserID: issuedUserID}); err != nil {
		return "", err
	}
	return hash, nil
}

func (s *Service) createEmailLoginCode(ctx context.Context, phone, email string, issuedUserID int64) (string, error) {
	hash, err := randomHex(8)
	if err != nil {
		return "", err
	}
	code, err := randomDigits(s.loginEmailCodeLength)
	if err != nil {
		return "", err
	}
	deliveryID, err := otpdelivery.NewDeliveryID()
	if err != nil {
		return "", err
	}
	rec := store.PhoneCode{
		Version:      store.PhoneCodeVersionCurrent,
		IssuedUserID: issuedUserID,
		Phone:        phone,
		Code:         code,
		DeliveryID:   deliveryID,
		Channel:      codeChannelEmailLogin,
		Email:        strings.TrimSpace(email),
		MaxAttempts:  s.codeMaxAttempts,
	}
	expiresAt := time.Now().Add(s.codeTTL)
	if err := s.codes.Set(ctx, hash, rec, s.codeTTL); err != nil {
		return "", fmt.Errorf("store email code: %w", err)
	}
	if err := s.ensureIssuedOwnerAfterSet(ctx, hash, rec); err != nil {
		return "", err
	}
	if issuedUserID != 0 {
		if err := s.deliverLoginCode(ctx, issuedUserID, hash, code); err != nil {
			return "", s.rollbackUndeliveredCode(ctx, hash, err)
		}
		if err := s.ensureIssuedOwnerAfterSet(ctx, hash, rec); err != nil {
			return "", err
		}
	}
	if s.loginEmailSender == nil {
		if issuedUserID != 0 {
			s.reportOTPDeliveryFailure(ctx, otpdelivery.Request{
				DeliveryID: deliveryID,
				Purpose:    otpdelivery.PurposeLoginEmail,
				Channel:    otpdelivery.ChannelEmail,
				Recipient:  rec.Email,
				Code:       code,
				ExpiresAt:  expiresAt,
			}, fmt.Errorf("login email sender is not configured"))
			return hash, nil
		}
		return "", s.rollbackUndeliveredCode(ctx, hash, fmt.Errorf("login email sender is not configured"))
	}
	request := otpdelivery.Request{
		DeliveryID: deliveryID,
		Purpose:    otpdelivery.PurposeLoginEmail,
		Channel:    otpdelivery.ChannelEmail,
		Recipient:  rec.Email,
		Code:       code,
		ExpiresAt:  expiresAt,
	}
	if issuedUserID != 0 {
		s.deliverOTPWithAppFallback(ctx, s.loginEmailSender, request)
	} else if err := deliverOTP(ctx, s.loginEmailSender, request); err != nil {
		return "", s.rollbackUndeliveredCode(ctx, hash, fmt.Errorf("send login email code: %w", err))
	}
	if err := s.ensureIssuedOwnerAfterSet(ctx, hash, rec); err != nil {
		return "", err
	}
	return hash, nil
}

// deliverOTPWithAppFallback performs an additional provider delivery only
// after the same code is durably visible through 777000. A provider failure
// must not invalidate that visible code or fail the RPC; it remains observable
// through the injected failure observer.
func (s *Service) deliverOTPWithAppFallback(ctx context.Context, sender otpdelivery.Sender, req otpdelivery.Request) {
	if _, err := sender.Deliver(ctx, req); err != nil {
		s.reportOTPDeliveryFailure(ctx, req, err)
	}
}

func (s *Service) reportOTPDeliveryFailure(ctx context.Context, req otpdelivery.Request, err error) {
	if s.otpDeliveryFailure != nil && err != nil {
		s.otpDeliveryFailure(ctx, req, err)
	}
}

// deliverOTP treats a transport-level unknown outcome as a successful issue:
// the provider may already have accepted the request, so the code must remain
// usable and the client needs the hash in order to verify or explicitly resend
// it. Only an explicit provider rejection is safe to roll back.
func deliverOTP(ctx context.Context, sender otpdelivery.Sender, req otpdelivery.Request) error {
	_, err := sender.Deliver(ctx, req)
	if errors.Is(err, otpdelivery.ErrOutcomeUnknown) {
		return nil
	}
	return err
}

func (s *Service) CodeDelivery(ctx context.Context, phoneCodeHash string) (domain.AuthCodeDelivery, bool, error) {
	rec, found, err := s.codes.Get(ctx, phoneCodeHash)
	if err != nil || !found {
		return domain.AuthCodeDelivery{}, found, err
	}
	return codeDelivery(rec), true, nil
}

func codeDelivery(rec store.PhoneCode) domain.AuthCodeDelivery {
	if rec.Purpose == store.PhoneCodePurposeChangePhone {
		return domain.AuthCodeDelivery{Kind: domain.AuthCodeDeliverySMS, Length: len(rec.Code)}
	}
	switch rec.Channel {
	case codeChannelSMS:
		return domain.AuthCodeDelivery{Kind: domain.AuthCodeDeliverySMS, Length: len(rec.Code)}
	case codeChannelEmailLogin:
		return domain.AuthCodeDelivery{
			Kind:         domain.AuthCodeDeliveryEmail,
			EmailPattern: domain.MaskEmail(rec.Email),
			Length:       len(rec.Code),
		}
	case codeChannelEmailSetupRequired:
		return domain.AuthCodeDelivery{Kind: domain.AuthCodeDeliveryEmailSetupRequired}
	default:
		return domain.AuthCodeDelivery{Kind: domain.AuthCodeDeliveryPhone, Length: len(rec.Code)}
	}
}

// ResendCode invalidates an existing code hash and sends a fresh code to the same phone.
func (s *Service) ResendCode(ctx context.Context, phone, phoneCodeHash string) (string, error) {
	return s.resendCode(ctx, [8]byte{}, phone, phoneCodeHash)
}

// ResendCodeForAuthKey 对已登录敏感操作额外校验发起 auth key；普通登录码
// 没有 AuthKeyID 作用域，行为与 ResendCode 相同。
func (s *Service) ResendCodeForAuthKey(ctx context.Context, authKeyID [8]byte, phone, phoneCodeHash string) (string, error) {
	return s.resendCode(ctx, authKeyID, phone, phoneCodeHash)
}

func (s *Service) resendCode(ctx context.Context, authKeyID [8]byte, phone, phoneCodeHash string) (string, error) {
	phone = normalizePhone(phone)
	rec, found, err := s.codes.Get(ctx, phoneCodeHash)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrCodeExpired
	}
	if rec.Phone != phone {
		return "", ErrCodeInvalid
	}
	if rec.Purpose == store.PhoneCodePurposeChangePhone {
		if authKeyID == ([8]byte{}) || rec.AuthKeyID != authKeyID {
			return "", ErrCodeInvalid
		}
		consumed, ok, err := s.codes.ConsumeScoped(ctx, phoneCodeHash, rec.Scope())
		if err != nil {
			return "", err
		}
		if !ok {
			return "", ErrCodeExpired
		}
		return s.recreateChangePhoneCode(ctx, consumed)
	}
	if rec.Version != store.PhoneCodeVersionCurrent {
		_, _, _ = s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
		return "", ErrCodeExpired
	}
	if matches, err := s.issuedOwnerMatches(ctx, phone, rec.IssuedUserID); err != nil {
		return "", err
	} else if !matches {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return "", ErrCodeInvalid
	}
	consumed, ok, err := s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrCodeExpired
	}
	rec = consumed
	if matches, err := s.issuedOwnerMatches(ctx, phone, rec.IssuedUserID); err != nil {
		return "", err
	} else if !matches {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return "", ErrCodeInvalid
	}
	if rec.Channel == codeChannelEmailLogin && strings.TrimSpace(rec.Email) != "" {
		return s.createEmailLoginCode(ctx, phone, rec.Email, rec.IssuedUserID)
	}
	if rec.Channel == codeChannelEmailSetupRequired {
		return s.createSetupRequiredCode(ctx, phone, rec.IssuedUserID)
	}
	if rec.Channel != codeChannelPhone && rec.Channel != codeChannelSMS {
		return "", ErrCodeInvalid
	}
	return s.createPhoneCode(ctx, phone, rec.IssuedUserID)
}

func (s *Service) recreateChangePhoneCode(ctx context.Context, rec store.PhoneCode) (string, error) {
	hash, err := randomHex(8)
	if err != nil {
		return "", err
	}
	rec.Code = s.fixedCode
	rec.DeliveryID = ""
	rec.Channel = codeChannelPhone
	if s.phoneCodeSender != nil {
		rec.Code, err = randomDigits(s.phoneCodeLength)
		if err != nil {
			return "", err
		}
		rec.DeliveryID, err = otpdelivery.NewDeliveryID()
		if err != nil {
			return "", err
		}
		rec.Channel = codeChannelSMS
	}
	rec.Attempts = 0
	if rec.MaxAttempts <= 0 {
		rec.MaxAttempts = s.codeMaxAttempts
	}
	expiresAt := time.Now().Add(s.codeTTL)
	if err := s.codes.Set(ctx, hash, rec, s.codeTTL); err != nil {
		return "", fmt.Errorf("store resent phone change code: %w", err)
	}
	if s.phoneCodeSender != nil {
		if err := deliverOTP(ctx, s.phoneCodeSender, otpdelivery.Request{
			DeliveryID: rec.DeliveryID,
			Purpose:    otpdelivery.PurposeChangePhone,
			Channel:    otpdelivery.ChannelSMS,
			Recipient:  rec.Phone,
			Code:       rec.Code,
			ExpiresAt:  expiresAt,
		}); err != nil {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginCodeRollbackTimeout)
			defer cancel()
			if _, _, cleanupErr := s.codes.ConsumeScoped(cleanupCtx, hash, rec.Scope()); cleanupErr != nil {
				return "", errors.Join(err, fmt.Errorf("rollback undelivered phone change code: %w", cleanupErr))
			}
			return "", err
		}
	}
	return hash, nil
}

// CancelCode invalidates a pending login code hash.
func (s *Service) CancelCode(ctx context.Context, phone, phoneCodeHash string) error {
	return s.cancelCode(ctx, [8]byte{}, phone, phoneCodeHash)
}

// CancelCodeForAuthKey 是 ResendCodeForAuthKey 对应的取消路径。
func (s *Service) CancelCodeForAuthKey(ctx context.Context, authKeyID [8]byte, phone, phoneCodeHash string) error {
	return s.cancelCode(ctx, authKeyID, phone, phoneCodeHash)
}

// LoginEmailResetAvailable reports whether auth.resetLoginEmail's SMS
// fallback could actually succeed on this deployment -- the exact same
// condition ConsumeLoginEmailReset enforces. The RPC layer uses this to
// decide whether to advertise reset_available_period at all, so the client
// never offers a "Can't access this email?" escape hatch that can only ever
// fail (or, before this was locked down, silently succeed with the
// well-known fixed dev code).
//
// emailSignupEnabled accounts fail this even with a real phoneCodeSender:
// their "phone" is a synthetic 888-prefixed display number
// (domain.NewEmailSignupDisplayPhone), never a real number anyone can
// receive SMS on -- email is the actual identity there, regardless of what
// SMS infra exists for other (real-phone) accounts on this server.
func (s *Service) LoginEmailResetAvailable() bool {
	return s != nil && s.phoneCodeSender != nil && s.codes != nil && s.users != nil && !s.emailSignupEnabled
}

// ConsumeLoginEmailReset authorizes auth.resetLoginEmail with the exact
// email-login hash previously issued for this phone owner. Possession of only
// a phone number is never sufficient to remove an authentication factor.
func (s *Service) ConsumeLoginEmailReset(ctx context.Context, phone, phoneCodeHash string) (int64, error) {
	// Refuse before consuming the email proof or clearing any account state. If
	// there is no real SMS sender, the successor code would be the public
	// development code and could strip the login-email factor.
	if !s.LoginEmailResetAvailable() || s.codes == nil {
		return 0, ErrCodeInvalid
	}
	phone = normalizePhone(phone)
	rec, found, err := s.codes.Get(ctx, phoneCodeHash)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, ErrCodeExpired
	}
	if rec.Version != store.PhoneCodeVersionCurrent {
		_, _, _ = s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
		return 0, ErrCodeExpired
	}
	if rec.Purpose != "" || rec.Phone != phone || rec.Channel != codeChannelEmailLogin || rec.SignUpVerified {
		return 0, ErrCodeInvalid
	}
	before, beforeFound, err := s.currentPhoneOwner(ctx, phone)
	if err != nil {
		return 0, err
	}
	if !beforeFound || systemUserLoginForbidden(before) || rec.IssuedUserID == 0 || rec.IssuedUserID != before.ID {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return 0, ErrCodeInvalid
	}
	consumed, consumedOK, err := s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
	if err != nil {
		return 0, err
	}
	if !consumedOK {
		return 0, ErrCodeExpired
	}
	if consumed.Channel != codeChannelEmailLogin || consumed.IssuedUserID != before.ID {
		return 0, ErrCodeInvalid
	}
	after, afterFound, err := s.currentPhoneOwner(ctx, phone)
	if err != nil {
		return 0, err
	}
	if !afterFound || after.ID != before.ID {
		return 0, ErrCodeInvalid
	}
	return before.ID, nil
}

// SendPhoneCodeAfterLoginEmailReset issues the replacement app code only for
// the exact user selected by ConsumeLoginEmailReset. It deliberately bypasses
// SendCode's phone→owner reclassification so an A→B transfer cannot send B a
// code and return that hash to A's reset flow.
func (s *Service) SendPhoneCodeAfterLoginEmailReset(ctx context.Context, phone string, expectedUserID int64) (string, error) {
	phone = normalizePhone(phone)
	if !validPhone(phone) {
		return "", ErrPhoneNumberInvalid
	}
	if expectedUserID == 0 || systemLoginPhoneForbidden(phone) {
		return "", ErrCodeInvalid
	}
	owner, found, err := s.currentPhoneOwner(ctx, phone)
	if err != nil {
		return "", err
	}
	if !found || owner.ID != expectedUserID || systemUserLoginForbidden(owner) {
		return "", ErrCodeInvalid
	}
	return s.createPhoneCode(ctx, phone, expectedUserID)
}

func (s *Service) cancelCode(ctx context.Context, authKeyID [8]byte, phone, phoneCodeHash string) error {
	phone = normalizePhone(phone)
	rec, found, err := s.codes.Get(ctx, phoneCodeHash)
	if err != nil {
		return err
	}
	if !found {
		return ErrCodeExpired
	}
	if rec.Phone != phone {
		return ErrCodeInvalid
	}
	if rec.Purpose == store.PhoneCodePurposeChangePhone {
		if authKeyID == ([8]byte{}) || rec.AuthKeyID != authKeyID {
			return ErrCodeInvalid
		}
		_, consumed, err := s.codes.ConsumeScoped(ctx, phoneCodeHash, rec.Scope())
		if err != nil {
			return err
		}
		if !consumed {
			return ErrCodeExpired
		}
		return nil
	}
	if rec.Version != store.PhoneCodeVersionCurrent {
		_, _, _ = s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
		return ErrCodeExpired
	}
	if matches, err := s.issuedOwnerMatches(ctx, phone, rec.IssuedUserID); err != nil {
		return err
	} else if !matches {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return ErrCodeInvalid
	}
	_, consumed, err := s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
	if err != nil {
		return err
	}
	if !consumed {
		return ErrCodeExpired
	}
	return nil
}

// SignIn 校验验证码并尝试登录。
// needSignUp=true 表示验证码正确但用户不存在，调用方应引导注册（此时不删验证码，留给 SignUp）。
func (s *Service) SignIn(ctx context.Context, auth domain.Authorization, phone, phoneCodeHash, code string) (u domain.User, loginMessage domain.Message, needSignUp bool, err error) {
	phone = normalizePhone(phone)
	if systemLoginPhoneForbidden(phone) {
		return domain.User{}, domain.Message{}, false, ErrSystemUserLoginForbidden
	}
	_, existing, found, err := s.verifyLoginCode(ctx, phone, phoneCodeHash, code)
	if err != nil {
		return domain.User{}, domain.Message{}, false, err
	}
	if !found {
		return domain.User{}, domain.Message{}, true, nil
	}
	return s.finishSignIn(ctx, auth, existing)
}

// SignInWithEmail 处理带 email_verification 的 auth.signIn。它与 SignIn
// 共享同一个登录凭证状态机：TDesktop/Android 把邮箱码放在
// email_verification，WebK 把同一邮箱码放在 phone_code；TL 字段只是 proof
// carrier，服务端签发记录的 channel 才表示实际投递渠道。所有渠道都必须精确
// 匹配签发码，并共用 owner 绑定、原子尝试计数、一次性消费与 2FA 门控。
func (s *Service) SignInWithEmail(ctx context.Context, auth domain.Authorization, phone, phoneCodeHash, code string) (domain.User, domain.Message, bool, error) {
	phone = normalizePhone(phone)
	if systemLoginPhoneForbidden(phone) {
		return domain.User{}, domain.Message{}, false, ErrSystemUserLoginForbidden
	}
	_, existing, found, err := s.verifyLoginCode(ctx, phone, phoneCodeHash, strings.TrimSpace(code))
	if err != nil {
		return domain.User{}, domain.Message{}, false, err
	}
	if !found {
		return domain.User{}, domain.Message{}, true, nil
	}
	return s.finishSignIn(ctx, auth, existing)
}

// verifyLoginCode closes the login-code state transition around one atomic
// CodeStore verification. The phone owner is read both before and after that
// linearization point. A hash issued for an unregistered number therefore can
// never authorize whichever account happens to acquire that number later.
func (s *Service) verifyLoginCode(ctx context.Context, phone, phoneCodeHash, code string) (store.PhoneCode, domain.User, bool, error) {
	rec, found, err := s.codes.Get(ctx, phoneCodeHash)
	if err != nil {
		return store.PhoneCode{}, domain.User{}, false, err
	}
	if !found {
		return store.PhoneCode{}, domain.User{}, false, ErrCodeExpired
	}
	if rec.Version != store.PhoneCodeVersionCurrent {
		_, _, _ = s.codes.TakeLoginCode(ctx, phoneCodeHash, phone)
		return store.PhoneCode{}, domain.User{}, false, ErrCodeExpired
	}
	if rec.Phone != phone || rec.Purpose != "" {
		return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
	}
	if !store.LoginCodeChannelVerifiable(rec.Channel) {
		return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
	}

	before, beforeFound, err := s.currentPhoneOwner(ctx, phone)
	if err != nil {
		return store.PhoneCode{}, domain.User{}, false, err
	}
	beforeUserID := int64(0)
	if beforeFound {
		if systemUserLoginForbidden(before) {
			return store.PhoneCode{}, domain.User{}, false, ErrSystemUserLoginForbidden
		}
		beforeUserID = before.ID
	}
	if rec.IssuedUserID != beforeUserID {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
	}
	// A verified sign-up marker may precede auth.signIn on the email-setup
	// path, and a normal signIn response can be lost and retried. The marker is
	// already the durable authorization fact; return signUpRequired
	// idempotently without asking CodeStore to verify it a second time.
	if rec.SignUpVerified {
		if beforeFound || rec.IssuedUserID != 0 || subtle.ConstantTimeCompare([]byte(rec.Code), []byte(code)) != 1 {
			return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
		}
		after, afterFound, err := s.currentPhoneOwner(ctx, phone)
		if err != nil {
			return store.PhoneCode{}, domain.User{}, false, err
		}
		if afterFound || after.ID != 0 {
			s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
			return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
		}
		return rec, domain.User{}, false, nil
	}

	result, err := s.codes.VerifyLogin(ctx, phoneCodeHash, phone, code, !beforeFound, s.codeMaxAttempts)
	if err != nil {
		return store.PhoneCode{}, domain.User{}, false, err
	}
	after, afterFound, ownerErr := s.currentPhoneOwner(ctx, phone)
	if ownerErr != nil {
		return store.PhoneCode{}, domain.User{}, false, ownerErr
	}
	afterUserID := int64(0)
	if afterFound {
		afterUserID = after.ID
	}
	recordOwnerMismatch := result.Status != store.LoginCodeVerifyMissing && result.Record.IssuedUserID != rec.IssuedUserID
	if beforeUserID != afterUserID || recordOwnerMismatch {
		// keepForSignUp may have left a verified marker behind. Remove it on
		// owner drift so a later transfer-back cannot resurrect authorization.
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
	}
	switch result.Status {
	case store.LoginCodeVerifyMissing:
		return store.PhoneCode{}, domain.User{}, false, ErrCodeExpired
	case store.LoginCodeVerifyInvalid:
		return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
	case store.LoginCodeVerifyAccepted:
		if result.Record.Version != store.PhoneCodeVersionCurrent || result.Record.Phone != phone || result.Record.IssuedUserID != afterUserID {
			return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
		}
		if afterFound && systemUserLoginForbidden(after) {
			return store.PhoneCode{}, domain.User{}, false, ErrSystemUserLoginForbidden
		}
		return result.Record, after, afterFound, nil
	default:
		return store.PhoneCode{}, domain.User{}, false, ErrCodeInvalid
	}
}

// finishSignIn 是短信/邮箱两条登录路径在「验证码已通过、用户已存在」之后的共用收尾：
// 验证码已由 VerifyLogin 原子消费；这里只处理 2FA password_pending 绑定。已有账号的 app-code 消息已在
// SendCode/ResendCode 返回前持久化与入 outbox，这里绝不能再创建或补发；
// 否则未完成登录/2FA 的真实验证码反而不会及时到达旧设备。
func (s *Service) finishSignIn(ctx context.Context, auth domain.Authorization, existing domain.User) (domain.User, domain.Message, bool, error) {
	if systemUserLoginForbidden(existing) {
		return domain.User{}, domain.Message{}, false, ErrSystemUserLoginForbidden
	}
	// 开启两步验证的账号：把授权标记为 password_pending 再写入，业务鉴权据此拒绝该 auth_key，
	// 直到 auth.checkPassword 通过。绝不能先以完全授权写入再返回 SESSION_PASSWORD_NEEDED，
	// 否则客户端忽略该错误即可直接调用业务 RPC 绕过两步验证。
	passwordNeeded, err := s.passwordNeeded(ctx, existing.ID)
	if err != nil {
		// Password state is part of the authentication decision. Treat store
		// failures as fail-closed and leave the auth key entirely unbound.
		return domain.User{}, domain.Message{}, false, err
	}
	auth.PasswordPending = passwordNeeded
	if err := s.bind(ctx, auth, existing.ID); err != nil {
		return domain.User{}, domain.Message{}, false, err
	}
	if passwordNeeded {
		return existing, domain.Message{}, false, domain.ErrSessionPasswordNeeded
	}
	// 2FA accounts only really finish authorizing in CompletePasswordSignIn;
	// firing the welcome message here too would notify about an attempt that
	// never actually got past the password check.
	s.recordWelcomeMessage(ctx, existing, loginClientInfo(auth))
	return existing, domain.Message{}, false, nil
}

// SignUp 在 SignIn 判定需注册后创建用户并绑定授权。
// signUp 的 TL 请求不带验证码，因此只消费由正确 SignIn/email setup 原子
// 标记过的 hash。直接 SendCode→SignUp 永远不能创建账号。
func (s *Service) SignUp(ctx context.Context, auth domain.Authorization, phone, phoneCodeHash, firstName, lastName string) (domain.User, domain.Message, error) {
	phone = normalizePhone(phone)
	if !validPhone(phone) {
		return domain.User{}, domain.Message{}, ErrPhoneNumberInvalid
	}
	if systemLoginPhoneForbidden(phone) {
		return domain.User{}, domain.Message{}, ErrSystemUserLoginForbidden
	}
	// Email-signup servers create accounts by email only (see SendCode): a
	// real phone number never becomes a new account, even with a code hash
	// issued before this rule existed.
	if s.emailSignupEnabled && !domain.IsEmailSignupPhone(phone) {
		return domain.User{}, domain.Message{}, ErrPhoneNumberInvalid
	}
	firstName = strings.TrimSpace(firstName)
	lastName = strings.TrimSpace(lastName)
	if firstName == "" || utf8.RuneCountInString(firstName) > 64 || utf8.RuneCountInString(lastName) > 64 {
		return domain.User{}, domain.Message{}, domain.ErrFirstNameInvalid
	}
	rec, found, err := s.codes.Get(ctx, phoneCodeHash)
	if err != nil {
		return domain.User{}, domain.Message{}, err
	}
	if !found {
		return domain.User{}, domain.Message{}, ErrCodeExpired
	}
	if rec.Version != store.PhoneCodeVersionCurrent {
		_, _, _ = s.codes.ConsumeSignUpVerified(ctx, phoneCodeHash, phone)
		return domain.User{}, domain.Message{}, ErrCodeExpired
	}
	if rec.Phone != phone || rec.Purpose != "" {
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	if !rec.SignUpVerified {
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	if rec.IssuedUserID != 0 {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	if !store.LoginCodeChannelVerifiable(rec.Channel) {
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	// Email-signup accounts (888-encoded phone) already proved ownership of
	// their email through the code they just entered — their whole identity
	// is that email. The separate loginEmailRequireSetup gate exists to force
	// a *phone*-based account to additionally configure a recovery/login
	// email via the legacy VerifiedEmail/PendingEmail flow; it does not apply
	// here and would otherwise permanently block SignUp for every
	// email-signup account.
	if s.requireLoginEmailSetup() && !rec.VerifiedEmail && strings.TrimSpace(rec.PendingEmail) == "" && !domain.IsEmailSignupPhone(phone) {
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	if current, currentFound, err := s.currentPhoneOwner(ctx, phone); err != nil {
		return domain.User{}, domain.Message{}, err
	} else if currentFound || current.ID != 0 {
		s.invalidateLoginCodeDetached(ctx, phoneCodeHash, phone)
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	consumed, consumedOK, err := s.codes.ConsumeSignUpVerified(ctx, phoneCodeHash, phone)
	if err != nil {
		return domain.User{}, domain.Message{}, err
	}
	if !consumedOK {
		return domain.User{}, domain.Message{}, ErrCodeExpired
	}
	rec = consumed
	if rec.IssuedUserID != 0 || !rec.SignUpVerified || !store.LoginCodeChannelVerifiable(rec.Channel) {
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}
	if current, currentFound, err := s.currentPhoneOwner(ctx, phone); err != nil {
		return domain.User{}, domain.Message{}, err
	} else if currentFound || current.ID != 0 {
		return domain.User{}, domain.Message{}, ErrCodeInvalid
	}

	accessHash, err := randomInt64()
	if err != nil {
		return domain.User{}, domain.Message{}, err
	}
	newUser := domain.User{
		AccessHash: accessHash,
		Phone:      phone,
		FirstName:  firstName,
		LastName:   lastName,
	}
	// Email-signup accounts don't keep the long email-encoded wire value as
	// their permanent phone — that only ever needed to travel on the wire to
	// get here. Assign a short, normal-looking "888" number instead and
	// record the email separately (SignupEmail), which is what
	// currentPhoneOwner uses to find this account again on a later login.
	if s.emailSignupEnabled && domain.IsEmailSignupPhone(phone) {
		email, ok := domain.DecodeEmailPhone(phone)
		if !ok {
			return domain.User{}, domain.Message{}, ErrPhoneNumberInvalid
		}
		displayPhone, err := s.assignEmailSignupDisplayPhone(ctx)
		if err != nil {
			return domain.User{}, domain.Message{}, err
		}
		newUser.Phone = displayPhone
		newUser.SignupEmail = domain.NormalizeEmailForPhone(email)
	}
	// 新账号默认赠送会员：到期时间 = 注册时刻 + N 个月（与迁移 0094 对存量
	// 账号的 backfill 同一语义）。premium 状态由下发路径按该时间即时派生。
	if s.premiumGrantMonths > 0 {
		newUser.PremiumUntil = int(time.Now().AddDate(0, s.premiumGrantMonths, 0).Unix())
	}
	// Email-signup accounts have no phone number of their own to fall back
	// on — the email they just verified *is* their account identity — so
	// the "login email" shown in Settings (account_passwords.login_email,
	// the older recovery-email feature reused for delivery) must be
	// populated too, or a freshly created account looks like it has none
	// configured even though it plainly does.
	loginEmail := ""
	if rec.VerifiedEmail && strings.TrimSpace(rec.PendingEmail) != "" {
		loginEmail = rec.PendingEmail
	} else if newUser.SignupEmail != "" {
		loginEmail = newUser.SignupEmail
	}
	// Check the login email before creating the row: a failure after Create
	// used to leave an orphan user (row created, auth key never bound) that
	// still owned the phone/email (EMAIL_IDENTITY_CONTRACT §7).
	if loginEmail != "" && s.loginEmails != nil {
		if checker, ok := s.loginEmails.(loginEmailAvailability); ok {
			if err := checker.LoginEmailAvailable(ctx, 0, loginEmail); err != nil {
				return domain.User{}, domain.Message{}, err
			}
		}
	}
	if err := s.checkLoginGuard(ctx, auth.IP); err != nil {
		return domain.User{}, domain.Message{}, err
	}
	u, err := s.users.Create(ctx, newUser)
	if err != nil {
		return domain.User{}, domain.Message{}, err
	}
	if loginEmail != "" && s.loginEmails != nil {
		// Best effort once the account exists: it is complete without the
		// login email (its identity is users.phone / users.signup_email), and
		// failing here would strand the row unbound. Only a race with another
		// account taking the same address since the check above gets here.
		_ = s.loginEmails.SetLoginEmail(ctx, u.ID, loginEmail)
	}
	if err := s.bindKind(ctx, auth, u.ID, true); err != nil {
		return domain.User{}, domain.Message{}, err
	}
	// Anti-farming: withhold the Stars starting grant if this exact
	// device+IP fingerprint already received one on another account.
	// Best-effort -- a guard failure must never block account creation
	// itself, only the bonus it would have handed out.
	if s.starsGuard != nil {
		_, _ = s.starsGuard.GuardStartingGrant(ctx, u.ID, auth.DeviceModel, auth.SystemVersion, auth.Platform, auth.IP)
	}
	// 给新账号预装一个默认贴纸集，让贴纸面板不至于空空如也。best-effort：装不上不阻断注册。
	// 存量账号的同等安装见迁移 20260721202007。
	if s.stickerSets != nil && s.defaultStickerSetID > 0 {
		_ = s.stickerSets.InstallUserStickerSet(ctx, u.ID, s.defaultStickerSetID, domain.StickerSetKindStickers, false, int(time.Now().Unix()))
	}
	loginMessage := domain.Message{}
	// A new account has no owner/dialog at issuance time. Only the development
	// phone/App registration path creates its bootstrap 777000 message here;
	// external SMS, email setup, and email-signup registration retain only
	// their verified fact — every account additionally gets the welcome
	// message below regardless of channel.
	if rec.Channel == codeChannelPhone {
		loginMessage, err = s.recordLoginMessage(ctx, u.ID, rec.Code)
		if err != nil {
			return domain.User{}, domain.Message{}, err
		}
	}
	s.recordWelcomeMessage(ctx, u, loginClientInfo(auth))
	s.autoSubscribe(ctx, u.ID)
	return u, loginMessage, nil
}

// SignInBot 处理 auth.importBotAuthorization：校验 bot token 并把当前 auth_key
// 绑定到 bot 账号。token 校验必须先于 bind（bind 即授权生效）；bot 无 2FA，
// PasswordPending 恒 false；不写登录消息、不推 signIn 通知（手机登录语义）。
// 任何校验失败统一返回 domain.ErrBotTokenInvalid，不区分原因避免泄漏存在性。
func (s *Service) SignInBot(ctx context.Context, auth domain.Authorization, token string) (domain.User, error) {
	if s == nil || s.bots == nil || s.users == nil {
		return domain.User{}, domain.ErrBotTokenInvalid
	}
	botUserID, secret, ok := domain.ParseBotToken(strings.TrimSpace(token))
	if !ok {
		return domain.User{}, domain.ErrBotTokenInvalid
	}
	profile, found, err := s.bots.GetBot(ctx, botUserID)
	if err != nil {
		return domain.User{}, err
	}
	// 空 secret（内置 BotFather）永不可登录；比较走常数时间。
	if !found || profile.TokenSecret == "" ||
		subtle.ConstantTimeCompare([]byte(profile.TokenSecret), []byte(secret)) != 1 {
		return domain.User{}, domain.ErrBotTokenInvalid
	}
	// A bot of a frozen owner is banned together with its owner.
	if err := s.checkLoginNotFrozen(ctx, profile.OwnerUserID); err != nil {
		return domain.User{}, err
	}
	u, found, err := s.users.ByID(ctx, botUserID)
	if err != nil {
		return domain.User{}, err
	}
	if !found || !u.Bot {
		return domain.User{}, domain.ErrBotTokenInvalid
	}
	if systemUserLoginForbidden(u) {
		return domain.User{}, domain.ErrBotTokenInvalid
	}
	auth.PasswordPending = false
	if err := s.bind(ctx, auth, u.ID); err != nil {
		return domain.User{}, err
	}
	// check-bind-recheck：SignInBot 的「校验 secret → bind」非原子，并发 /revoke
	// 可能在两步之间换 secret 并删除已有 authorization。此处 bind 写入的新行不会被
	// 那次删除覆盖（删除发生在 bind 之前），会逃过 session 撤销。bind 后复核 secret：
	// 若已被换掉，撤销刚写入的授权并拒登，闭合竞态窗口。
	if again, found, err := s.bots.GetBot(ctx, botUserID); err != nil {
		_ = s.auths.Delete(ctx, auth.AuthKeyID)
		return domain.User{}, err
	} else if !found || again.TokenSecret == "" ||
		subtle.ConstantTimeCompare([]byte(again.TokenSecret), []byte(secret)) != 1 {
		_ = s.auths.Delete(ctx, auth.AuthKeyID)
		return domain.User{}, domain.ErrBotTokenInvalid
	}
	return u, nil
}

// BindVerifiedLogin 把当前 auth_key 绑定到一个已由外部强因子(如 passkey)验证过身份的
// 用户,直接完成授权。passkey 是独立强因子,不再叠加 2FA password(PasswordPending=false),
// 与官方"passkey 登录跳过密码步骤"一致。校验已发生在调用方(passkey 断言验证),此处只负责绑定。
func (s *Service) BindVerifiedLogin(ctx context.Context, auth domain.Authorization, userID int64) (domain.User, error) {
	if s == nil || s.users == nil || userID == 0 {
		return domain.User{}, domain.ErrPasskeyInvalid
	}
	u, found, err := s.users.ByID(ctx, userID)
	if err != nil {
		return domain.User{}, err
	}
	if !found {
		return domain.User{}, domain.ErrPasskeyNotFound
	}
	if systemUserLoginForbidden(u) {
		return domain.User{}, ErrSystemUserLoginForbidden
	}
	auth.PasswordPending = false
	if err := s.bind(ctx, auth, userID); err != nil {
		return domain.User{}, err
	}
	return u, nil
}

// AcceptLoginToken 把 QR 登录请求方的 auth_key 绑定到扫码确认的 user。
func (s *Service) AcceptLoginToken(ctx context.Context, auth domain.Authorization, userID int64) (domain.Authorization, error) {
	if s == nil || s.auths == nil || userID == 0 || auth.AuthKeyID == ([8]byte{}) {
		return domain.Authorization{}, fmt.Errorf("accept login token: invalid authorization")
	}
	if domain.IsSystemUserID(userID) {
		return domain.Authorization{}, ErrSystemUserLoginForbidden
	}
	auth.PasswordPending = false
	if err := s.bind(ctx, auth, userID); err != nil {
		return domain.Authorization{}, err
	}
	bound, found, err := s.auths.ByAuthKey(ctx, auth.AuthKeyID)
	if err != nil {
		return domain.Authorization{}, err
	}
	if found {
		return bound, nil
	}
	auth.UserID = userID
	return auth, nil
}

// LogOut 解绑当前 auth_key 的授权。
func (s *Service) LogOut(ctx context.Context, authKeyID [8]byte) error {
	if err := s.auths.Delete(ctx, authKeyID); err != nil {
		return err
	}
	// auth.logOut sent on a secondary (imported) connection — TDesktop logs out
	// every guest DC — drops only that key's import, never its parent login.
	if imported, ok := s.importedAuthorizations(); ok {
		return imported.DeleteImported(ctx, authKeyID)
	}
	return nil
}

func (s *Service) Authorization(ctx context.Context, authKeyID [8]byte) (domain.Authorization, bool, error) {
	if s == nil || s.auths == nil || authKeyID == ([8]byte{}) {
		return domain.Authorization{}, false, nil
	}
	return s.auths.ByAuthKey(ctx, authKeyID)
}

func (s *Service) AuthKeyClientInfo(ctx context.Context, authKeyID [8]byte) (domain.AuthKeyClientInfo, bool, error) {
	if s == nil || s.authKeys == nil || authKeyID == ([8]byte{}) {
		return domain.AuthKeyClientInfo{}, false, nil
	}
	// Client metadata is a read-only projection. The physical connection's
	// first-frame Get and active-key heartbeat already own the durable orphan
	// lease, so this path must not turn every init/profile read into another
	// last_used_at write.
	key, found, err := s.authKeys.Revalidate(ctx, authKeyID)
	if err != nil || !found {
		return domain.AuthKeyClientInfo{}, found, err
	}
	info := domain.AuthKeyClientInfo{
		Layer:              key.Layer,
		LayerObservationID: key.LayerObservationID,
		DeviceModel:        key.DeviceModel,
		Platform:           key.Platform,
		SystemVersion:      key.SystemVersion,
		APIID:              key.APIID,
		AppVersion:         key.AppVersion,
	}
	if info.Layer == 0 && info.DeviceModel == "" && info.Platform == "" &&
		info.SystemVersion == "" && info.APIID == 0 && info.AppVersion == "" {
		return domain.AuthKeyClientInfo{}, false, nil
	}
	return info, true, nil
}

func (s *Service) UpdateAuthKeyClientInfo(ctx context.Context, authKeyID [8]byte, info domain.AuthKeyClientInfo) error {
	if s == nil || s.authKeys == nil || authKeyID == ([8]byte{}) {
		return nil
	}
	if err := s.authKeys.UpdateClientInfo(ctx, authKeyID, store.AuthKeyClientInfo{
		Layer:         info.Layer,
		DeviceModel:   info.DeviceModel,
		Platform:      info.Platform,
		SystemVersion: info.SystemVersion,
		APIID:         info.APIID,
		AppVersion:    info.AppVersion,
	}); err != nil {
		return err
	}
	if s.auths != nil {
		// Layer is an ordered protocol fact. Its authorization-table mirror is
		// advanced atomically by the durable Layer evidence/bind transactions.
		// A generic metadata update is deliberately two-store and can race such
		// a transaction, so it must never write an older Layer after the primary
		// auth_keys row has already advanced.
		authorizationInfo := info
		authorizationInfo.Layer = 0
		authorizationInfo.LayerObservationID = 0
		if err := s.auths.UpdateClientInfo(ctx, authKeyID, authorizationInfo); err != nil {
			return err
		}
		if s.loginGuard != nil {
			// Login history: a new address of an existing session.
			s.loginGuard.ObserveClientInfo(ctx, authKeyID, info)
		}
	}
	return nil
}

func (s *Service) ListAuthorizations(ctx context.Context, userID int64) ([]domain.Authorization, error) {
	if s == nil || s.auths == nil || userID == 0 {
		return nil, nil
	}
	return s.auths.ListByUser(ctx, userID)
}

func (s *Service) ResetAuthorization(ctx context.Context, userID, hash int64) (domain.Authorization, bool, error) {
	if s == nil || s.auths == nil || userID == 0 {
		return domain.Authorization{}, false, nil
	}
	if revoker, ok := s.auths.(authorizationRevoker); ok {
		return revoker.RevokeByHash(ctx, userID, hash)
	}
	return s.auths.DeleteByHash(ctx, userID, hash)
}

// inactiveAuthorizationStore is the optional store side of the inactive-session
// sweep (account.setAuthorizationTTL).
type inactiveAuthorizationStore interface {
	ListInactiveAuthorizations(ctx context.Context, now time.Time, limit int) ([]domain.Authorization, error)
	TouchAuthorization(ctx context.Context, authKeyID [8]byte) error
}

// ListInactiveAuthorizations returns sessions inactive for longer than their
// owner's authorization TTL; nil when the store cannot tell.
func (s *Service) ListInactiveAuthorizations(ctx context.Context, now time.Time, limit int) ([]domain.Authorization, error) {
	if s == nil || s.auths == nil {
		return nil, nil
	}
	lister, ok := s.auths.(inactiveAuthorizationStore)
	if !ok {
		return nil, nil
	}
	return lister.ListInactiveAuthorizations(ctx, now, limit)
}

// TouchAuthorization marks a session active now.
func (s *Service) TouchAuthorization(ctx context.Context, authKeyID [8]byte) error {
	if s == nil || s.auths == nil {
		return nil
	}
	if toucher, ok := s.auths.(inactiveAuthorizationStore); ok {
		return toucher.TouchAuthorization(ctx, authKeyID)
	}
	return nil
}

func (s *Service) ResetAuthorizations(ctx context.Context, userID int64, keepAuthKeyID [8]byte) ([]domain.Authorization, error) {
	if s == nil || s.auths == nil || userID == 0 {
		return nil, nil
	}
	if revoker, ok := s.auths.(authorizationRevoker); ok {
		return revoker.RevokeByUserExcept(ctx, userID, keepAuthKeyID)
	}
	return s.auths.DeleteByUserExcept(ctx, userID, keepAuthKeyID)
}

func (s *Service) bind(ctx context.Context, auth domain.Authorization, userID int64) error {
	return s.bindKind(ctx, auth, userID, false)
}

// bindKind is bind; signup marks the first login of a just-created account
// for the login history.
func (s *Service) bindKind(ctx context.Context, auth domain.Authorization, userID int64, signup bool) error {
	if s == nil || s.users == nil || s.auths == nil || userID == 0 {
		return ErrSystemUserLoginForbidden
	}
	u, found, err := s.users.ByID(ctx, userID)
	if err != nil {
		return err
	}
	if !found || systemUserLoginForbidden(u) {
		return ErrSystemUserLoginForbidden
	}
	if err := s.checkLoginNotFrozen(ctx, userID); err != nil {
		return err
	}
	// Manual IP/subnet bans refuse every login method (the sign-up limit
	// was already checked before the account was created).
	if err := s.checkLoginGuard(ctx, auth.IP); err != nil {
		return err
	}
	if s.authKeys != nil {
		key, found, err := s.authKeys.Get(ctx, auth.AuthKeyID)
		if err != nil {
			return err
		}
		// Defense in depth: Router normally converts a bound temp key to its perm
		// identity and edge rejects expired temp keys. Never let an unbound/sticky
		// temp key create authorization even if either outer boundary regresses.
		if !found || key.ExpiresAt != 0 {
			return ErrAuthKeyPermEmpty
		}
	}
	auth.UserID = userID
	// Bind 是授权切换的持久化状态边界：生产 store 会先清同 auth key 的旧用户
	// update state，再原子建立新用户 baseline。RPC 层不得在 Bind 成功后清整个 key，
	// 否则会把刚建立的 retained-floor checkpoint 一并删除。
	if err := s.auths.Bind(ctx, auth); err != nil {
		if errors.Is(err, store.ErrAuthKeyNotPermanent) {
			return ErrAuthKeyPermEmpty
		}
		if errors.Is(err, domain.ErrAccountDeleted) || errors.Is(err, domain.ErrUserNotFound) {
			return ErrSystemUserLoginForbidden
		}
		return err
	}
	if !u.Bot {
		s.observeBind(ctx, auth, userID, signup)
	}
	return nil
}

func (s *Service) passwordNeeded(ctx context.Context, userID int64) (bool, error) {
	if s.passwords == nil {
		return false, nil
	}
	settings, found, err := s.passwords.GetByUser(ctx, userID)
	if err != nil {
		return false, err
	}
	return found && settings.HasPassword, nil
}

// recordLoginMessage writes the 777000 login-code message for the
// bootstrap "new phone-channel account" path (see SignUp's rec.Channel ==
// codeChannelPhone branch), where no owner/dialog exists yet so
// WithLoginCodeDelivery's durable idempotent path cannot be used. It builds
// the message the same way deliverLoginCode does -- via
// domain.OfficialLoginCodeMessage with a freshly resolved template (see
// resolveLoginCodeMessageTemplate) -- rather than keeping its own separate
// copy of the template/entity logic, so an admin-panel edit and the
// {{code}}-placeholder entity-offset fix apply here too.
func (s *Service) recordLoginMessage(ctx context.Context, userID int64, code string) (domain.Message, error) {
	if s.messages == nil || s.dialogs == nil {
		return domain.Message{}, nil
	}
	base, err := domain.OfficialLoginCodeMessage(userID, s.resolveLoginCodeMessageTemplate(), code, int(time.Now().Unix()))
	if err != nil {
		return domain.Message{}, err
	}
	msg, err := s.messages.Create(ctx, base)
	if err != nil {
		return domain.Message{}, err
	}
	if err := s.dialogs.UpsertInbox(ctx, userID, domain.Dialog{
		Peer:           msg.Peer,
		TopMessage:     msg.ID,
		TopMessageDate: msg.Date,
	}); err != nil {
		return domain.Message{}, err
	}
	return msg, nil
}

// recordWelcomeMessage writes the unconditional "Welcome to OwpenGram!"
// 777000 message for every completed sign-in (SignUp and every subsequent
// SignIn/SignInWithEmail), regardless of channel. Best-effort: a failure here
// must never fail the sign-in itself, since unlike recordLoginMessage it
// carries no secret the caller needs.
func (s *Service) recordWelcomeMessage(ctx context.Context, u domain.User, client domain.LoginClientInfo) {
	if s == nil || s.messages == nil || s.dialogs == nil {
		return
	}
	method := domain.LoginMethodFromLabel(domain.SignInMethodLabel(u))
	envDefault := s.welcomeMessagePhoneDefault
	if method == domain.LoginMethodEmail {
		envDefault = s.welcomeMessageEmailDefault
	}
	panelOverride := ""
	if s.welcomeMessageIdentity != nil {
		if info, err := s.welcomeMessageIdentity.Get(); err == nil {
			if method == domain.LoginMethodEmail {
				panelOverride = info.WelcomeMessageEmailTemplate
			} else {
				panelOverride = info.WelcomeMessagePhoneTemplate
			}
		}
	}
	template := domain.ResolveWelcomeMessageTemplate(method, panelOverride, envDefault)
	if client.Location == "" && strings.Contains(template, "{{location}}") {
		client.Location = s.loginLocation(ctx, client.IP)
	}
	body := domain.RenderWelcomeMessageTemplate(template, domain.WelcomeMessageValues{
		Name:     welcomeMessageName(u),
		Device:   client.Device,
		OS:       client.OS,
		App:      client.App,
		IP:       client.IP,
		Location: client.Location,
		Time:     time.Now().UTC().Format("2006-01-02 15:04:05 UTC"),
	})
	msg, err := domain.OfficialWelcomeMessage(u.ID, body, int(time.Now().Unix()))
	if err != nil {
		return
	}
	created, err := s.messages.Create(ctx, msg)
	if err != nil {
		return
	}
	_ = s.dialogs.UpsertInbox(ctx, u.ID, domain.Dialog{
		Peer:           created.Peer,
		TopMessage:     created.ID,
		TopMessageDate: created.Date,
	})
}

// autoSubscribe joins a freshly registered account into the auto-subscribe
// channels. Strictly best effort: an optional join must never fail sign-up,
// and "already a participant" / "join request sent" are ordinary outcomes.
func (s *Service) autoSubscribe(ctx context.Context, userID int64) {
	if s == nil || s.autoSubscribeJoiner == nil || len(s.autoSubscribeIDs) == 0 || userID == 0 {
		return
	}
	now := int(time.Now().Unix())
	for _, channelID := range s.autoSubscribeIDs {
		_, _ = s.autoSubscribeJoiner.JoinChannel(ctx, userID, channelID, now)
	}
}

// loginLocationTimeout bounds the GeoIP lookup on the sign-in path.
const loginLocationTimeout = 1500 * time.Millisecond

// loginLocation is "Country, Region" for ip, or "" (the template then falls
// back to the IP) when GeoIP is off or has no answer in time.
func (s *Service) loginLocation(ctx context.Context, ip string) string {
	ip = strings.TrimSpace(ip)
	if s.geo == nil || ip == "" {
		return ""
	}
	lookupCtx, cancel := context.WithTimeout(ctx, loginLocationTimeout)
	defer cancel()
	loc := s.geo.Resolve(lookupCtx, []string{ip})[ip]
	parts := make([]string, 0, 2)
	for _, part := range []string{loc.Country, loc.Region} {
		if part = strings.TrimSpace(part); part != "" && (len(parts) == 0 || parts[0] != part) {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

// welcomeMessageName is the {{name}} of a login notice: first + last name, or
// empty when the account has neither.
func welcomeMessageName(u domain.User) string {
	return strings.TrimSpace(strings.TrimSpace(u.FirstName) + " " + strings.TrimSpace(u.LastName))
}

// loginClientInfo projects an authorization onto what a login notice shows.
func loginClientInfo(auth domain.Authorization) domain.LoginClientInfo {
	return domain.LoginClientInfo{
		Device: auth.DeviceModel,
		OS:     auth.SystemVersion,
		App:    auth.AppVersion,
		IP:     auth.IP,
	}
}

func (s *Service) validateBindTempAuthKey(ctx context.Context, sessionID int64, binding domain.TempAuthKeyBinding) (mtcrypto.BindAuthKeyInner, int, domain.TempAuthKeyBindingResult, error) {
	if binding.ExpiresAt <= int(time.Now().Unix()) {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, ErrExpiresAtInvalid
	}
	permID := authKeyIDFromInt64(binding.PermAuthKeyID)
	pair, err := s.authKeys.LoadBindingKeys(ctx, binding.TempAuthKeyID, permID)
	if err != nil {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, err
	}
	// expires_at in auth.bindTempAuthKey is client-supplied and must only attest
	// to a still-live binding. It may never create or reclassify a protocol key;
	// the caller normalizes durable retention to this handshake-authoritative
	// temp.ExpiresAt instead of trusting the client value.
	if !pair.TemporaryFound || pair.Temporary.ExpiresAt <= int(time.Now().Unix()) {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, ErrTempAuthKeyEmpty
	}

	if !pair.PermanentFound || pair.Permanent.ExpiresAt != 0 {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, ErrEncryptedMessageInvalid
	}

	inner, err := decryptBindAuthKeyInner(pair.Permanent, binding.EncryptedMessage)
	if err != nil {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, ErrEncryptedMessageInvalid
	}
	if inner.Nonce != binding.Nonce ||
		inner.TempAuthKeyID != authKeyIDInt64(binding.TempAuthKeyID) ||
		inner.PermAuthKeyID != binding.PermAuthKeyID ||
		inner.TempSessionID != sessionID ||
		inner.ExpiresAt != binding.ExpiresAt {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, ErrEncryptedMessageInvalid
	}
	if pair.Temporary.ExpiresAt <= int(time.Now().Unix()) {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, ErrTempAuthKeyEmpty
	}
	layer, observationID, err := store.MergeAuthKeyLayerObservations(
		pair.Temporary.Layer, pair.Temporary.LayerObservationID,
		pair.Permanent.Layer, pair.Permanent.LayerObservationID,
	)
	if err != nil {
		return mtcrypto.BindAuthKeyInner{}, 0, domain.TempAuthKeyBindingResult{}, err
	}
	return inner, pair.Temporary.ExpiresAt, domain.TempAuthKeyBindingResult{
		Layer: layer, LayerObservationID: observationID,
	}, nil
}

func (s *Service) classifyBindingStoreInvalid(ctx context.Context, binding domain.TempAuthKeyBinding) error {
	if s == nil || s.authKeys == nil {
		return ErrEncryptedMessageInvalid
	}
	temp, found, err := s.authKeys.Revalidate(ctx, binding.TempAuthKeyID)
	if err != nil {
		return err
	}
	if !found || temp.ExpiresAt <= int(time.Now().Unix()) {
		return ErrTempAuthKeyEmpty
	}
	return ErrEncryptedMessageInvalid
}

func decryptBindAuthKeyInner(perm store.AuthKeyData, encrypted []byte) (mtcrypto.BindAuthKeyInner, error) {
	var msg mtcrypto.EncryptedMessage
	if err := msg.Decode(&bin.Buffer{Buf: encrypted}); err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	if msg.AuthKeyID != perm.ID || len(msg.EncryptedData) == 0 || len(msg.EncryptedData)%aes.BlockSize != 0 {
		return mtcrypto.BindAuthKeyInner{}, ErrEncryptedMessageInvalid
	}

	key, iv := mtcrypto.KeysV1(mtcrypto.Key(perm.Value), msg.MsgKey)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	plaintext := make([]byte, len(msg.EncryptedData))
	ige.DecryptBlocks(block, iv[:], plaintext, msg.EncryptedData)

	const headerLen = 16 + 8 + 4 + 4
	if len(plaintext) < headerLen {
		return mtcrypto.BindAuthKeyInner{}, ErrEncryptedMessageInvalid
	}
	b := &bin.Buffer{Buf: plaintext}
	randomPrefix := make([]byte, 16)
	if err := b.ConsumeN(randomPrefix, len(randomPrefix)); err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	if _, err := b.Long(); err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	if _, err := b.Int32(); err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	msgLen, err := b.Int32()
	if err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	if msgLen <= 0 {
		return mtcrypto.BindAuthKeyInner{}, ErrEncryptedMessageInvalid
	}
	bodyEnd := headerLen + int(msgLen)
	if bodyEnd > len(plaintext) {
		return mtcrypto.BindAuthKeyInner{}, ErrEncryptedMessageInvalid
	}
	if msg.MsgKey != mtcrypto.MessageKeyV1(plaintext[:bodyEnd]) {
		return mtcrypto.BindAuthKeyInner{}, ErrEncryptedMessageInvalid
	}

	body := plaintext[headerLen:bodyEnd]
	var inner mtcrypto.BindAuthKeyInner
	if err := inner.Decode(&bin.Buffer{Buf: body}); err != nil {
		return mtcrypto.BindAuthKeyInner{}, err
	}
	return inner, nil
}

func authKeyIDFromInt64(v int64) [8]byte {
	var id [8]byte
	binary.LittleEndian.PutUint64(id[:], uint64(v))
	return id
}

func authKeyIDInt64(id [8]byte) int64 {
	return int64(binary.LittleEndian.Uint64(id[:]))
}

func normalizePhone(phone string) string {
	return domain.NormalizePhone(phone)
}

// assignEmailSignupDisplayPhone generates a short display number (+0 by
// default) for a
// new email-signup account (see domain.NewEmailSignupDisplayPhone),
// re-rolling on the astronomically unlikely collision with an existing
// account's phone. maxEmailSignupPhoneAttempts bounds the loop so a store
// failure can't spin forever.
const maxEmailSignupPhoneAttempts = 20

func (s *Service) assignEmailSignupDisplayPhone(ctx context.Context) (string, error) {
	prefix, err := randomEmailSignupPhonePrefix(s.emailSignupPhonePrefixes)
	if err != nil {
		return "", err
	}
	for i := 0; i < maxEmailSignupPhoneAttempts; i++ {
		candidate, err := domain.NewEmailSignupDisplayPhone(prefix)
		if err != nil {
			return "", err
		}
		if _, found, err := s.users.ByPhone(ctx, candidate); err != nil {
			return "", err
		} else if !found {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("assign email signup display phone: exhausted %d attempts", maxEmailSignupPhoneAttempts)
}

// randomEmailSignupPhonePrefix picks one entry at random from prefixes,
// falling back to the anonymous +0 range (domain.AnonymousPhonePrefix) when
// the list is empty —
// config validation requires a non-empty list whenever email signup is
// enabled, but store-agnostic callers (tests, WithEmailSignupPhonePrefixes
// simply never called) shouldn't crash for lack of one.
func randomEmailSignupPhonePrefix(prefixes []string) (string, error) {
	if len(prefixes) == 0 {
		return domain.AnonymousPhonePrefix, nil
	}
	if len(prefixes) == 1 {
		return prefixes[0], nil
	}
	n, err := randomInt64()
	if err != nil {
		return "", err
	}
	idx := uint64(n) % uint64(len(prefixes))
	return prefixes[idx], nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("rand: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func randomDigits(n int) (string, error) {
	if n <= 0 {
		n = 6
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("rand: %w", err)
	}
	var out strings.Builder
	out.Grow(n)
	for _, v := range b {
		out.WriteByte(byte('0') + v%10)
	}
	return out.String(), nil
}

func randomInt64() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, fmt.Errorf("rand: %w", err)
	}
	return int64(binary.LittleEndian.Uint64(b[:])), nil
}
