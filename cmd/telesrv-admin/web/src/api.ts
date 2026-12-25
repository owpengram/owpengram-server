import type {
  PublicBranding,
  AdminConsoleUserList,
  AccountDetail,
  AccountListResponse,
  AccountStatsResponse,
  AccountStorageListResponse,
  StorageObjectListResponse,
  StorageOrphanReport,
  AuditLogListResponse,
  PremiumPlanListResponse,
  PremiumPaymentIntent,
  AccountRatingListResponse,
  StarsTopResponse,
  StarsLedgerResponse,
  StarsWalletResponse,
  CryptoInvoiceListResponse,
  CryptoProviderTestResult,
  CryptoProviderView,
  PaymentsOverview,
  AccountRatingDetail,
  StarGiftCatalogListResponse,
  StarGiftCollectiblePreview,
  GiftPack,
  SharedDeviceGroupListResponse,
  StorageStatsResponse,
  ActivityRange,
  DashboardActivity,
  OnlineCurve,
  StatsNote,
  DashboardResponse,
  AdminLoginResult,
  AdminSession,
  BotAPIRequestStatsResponse,
  BotDetail,
  BotListResponse,
  BotVerificationCountsResponse,
  BotVerifierListResponse,
  BroadcastListResponse,
  ChannelDetail,
  CustomVerificationListResponse,
  CustomVerificationRequestDetail,
  CustomVerificationRequestListResponse,
  VerificationIconListResponse,
  EmojiListResponse,
  ChannelListResponse,
  CollectibleUsernameDetail,
  CollectibleUsernameListResponse,
  CommandResult,
  ConfigIssue,
  EnvGroup,
  SignInOverview,
  ServerIdentity,
  ServerStartupLog,
  ServerStatus,
  StorageSettings,
  GroupMessageDetail,
  GroupMessageListResponse,
  MessageDetail,
  MessageListResponse,
  ModerationCaseDetail,
  ModerationCaseRow,
  ModerationReport,
  StickerSetListResponse,
  GifCatalogListResponse,
  GifPackRow,
  GifPackUpload,
  StickerPackRow,
  StickerPackUpload,
  WallpaperGalleryResponse,
  AttachMenuBotsResponse,
  VerificationApplicationDetail,
  VerificationApplicationListResponse,
  VerificationCountsResponse,
  AccountEvasion,
  EvasionCaseGroup,
  EvasionIPBan,
  EvasionLink,
  EvasionProfileChange,
  EvasionRestrictionView,
  EvasionSettings
} from "./types";
import { withBase } from "./lib/base";

export class APIError extends Error {
  status: number;

  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

// The backend publishes the CSRF token in a deliberately readable cookie and
// refuses every mutating request whose X-CSRF-Token header does not repeat it
// (cmd/telesrv-admin/security.go). Echoing it here — inside request<T> — is what
// keeps a new endpoint from silently shipping without the header.
const csrfCookieName = "telesrv_admin_csrf";
const csrfHeaderName = "X-CSRF-Token";

// Login answers with the token in the body as well as in Set-Cookie. Keeping the
// body value is the fallback for the window where the browser has not applied
// the cookie yet, or where the cookie is not readable back to the script.
let issuedCSRFToken = "";

export function rememberCSRFToken(token: string | undefined): void {
  issuedCSRFToken = (token ?? "").trim();
}

function readCSRFCookie(): string {
  if (typeof document === "undefined") return "";
  for (const chunk of document.cookie.split(";")) {
    const entry = chunk.trim();
    const separator = entry.indexOf("=");
    if (separator <= 0 || entry.slice(0, separator) !== csrfCookieName) continue;
    try {
      return decodeURIComponent(entry.slice(separator + 1));
    } catch {
      return entry.slice(separator + 1);
    }
  }
  return "";
}

// The cookie wins: it is the value the server compares against, and it survives
// a page reload that the in-memory copy does not.
export function csrfToken(): string {
  return readCSRFCookie() || issuedCSRFToken;
}

// Same classification the backend uses: GET/HEAD/OPTIONS are safe, everything
// else carries a token.
function mutatingMethod(method: string | undefined): boolean {
  const verb = (method ?? "GET").toUpperCase();
  return verb !== "GET" && verb !== "HEAD" && verb !== "OPTIONS";
}

function plainHeaders(source: HeadersInit | undefined): Record<string, string> {
  if (!source) return {};
  if (source instanceof Headers) {
    const out: Record<string, string> = {};
    source.forEach((value, key) => {
      out[key] = value;
    });
    return out;
  }
  if (Array.isArray(source)) {
    return Object.fromEntries(source);
  }
  return { ...source };
}

async function request<T>(url: string, init: RequestInit = {}): Promise<T> {
	const isForm = typeof FormData !== "undefined" && init.body instanceof FormData;
  // A multipart body must keep the boundary the browser generates, so its
  // Content-Type is left alone; the CSRF header is added either way.
  const headers: Record<string, string> = isForm ? {} : { "Content-Type": "application/json" };
  Object.assign(headers, plainHeaders(init.headers));
  if (mutatingMethod(init.method)) {
    const token = csrfToken();
    if (token) {
      headers[csrfHeaderName] = token;
    }
  }
  const response = await fetch(withBase(url), {
    credentials: "same-origin",
    // This is an operator console showing live server state -- GET /api/session
    // in particular is polled by the Restart/Update overlay specifically to
    // notice a new process (a fresh boot_id) came up, and a browser serving a
    // cached response for it (no Cache-Control/ETag on the server's side to
    // tell it not to) means that poll can sit reporting the *old* boot_id
    // forever, never reloading -- "Still restarting..." even though the new
    // process has been up and answering for minutes. Nothing this panel calls
    // should ever be served from the HTTP cache.
    cache: "no-store",
    ...init,
    headers
  });
  const text = await response.text();
  let data: any = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    // Not the panel's own answer: a reverse proxy in front of it replied with an
    // HTML page. Say what happened instead of surfacing a JSON syntax error.
    throw new APIError(response.status, response.status === 413
      ? "The file is too large for the web server in front of the panel (HTTP 413). Raise its upload limit (nginx: client_max_body_size) or choose a smaller file."
      : `Unexpected non-JSON response from the server (HTTP ${response.status})`);
  }
  if (!response.ok) {
    const message = data?.error || data?.Error || data?.message || response.statusText;
    throw new APIError(response.status, message);
  }
  return data as T;
}

// uploadWithProgress posts a multipart form like request<T>, but over
// XMLHttpRequest so a big upload (a GIF pack is ~100 MB) can report progress.
function uploadWithProgress<T>(url: string, form: FormData, onProgress?: (loaded: number, total: number) => void): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", withBase(url));
    xhr.withCredentials = true;
    const token = csrfToken();
    if (token) xhr.setRequestHeader(csrfHeaderName, token);
    if (onProgress) xhr.upload.onprogress = (event) => onProgress(event.loaded, event.lengthComputable ? event.total : 0);
    xhr.onerror = () => reject(new APIError(0, "The upload failed: the connection to the panel was lost."));
    xhr.onload = () => {
      let data: any = null;
      try {
        data = xhr.responseText ? JSON.parse(xhr.responseText) : null;
      } catch {
        reject(new APIError(xhr.status, xhr.status === 413
          ? "The file is too large for the web server in front of the panel (HTTP 413). Raise its upload limit (nginx: client_max_body_size) or choose a smaller file."
          : `Unexpected non-JSON response from the server (HTTP ${xhr.status})`));
        return;
      }
      if (xhr.status < 200 || xhr.status >= 300) {
        reject(new APIError(xhr.status, data?.error || data?.Error || data?.message || xhr.statusText));
        return;
      }
      resolve(data as T);
    };
    xhr.send(form);
  });
}

export function errorMessage(error: unknown): string {
  if (error instanceof Error) {
    return error.message;
  }
  return String(error);
}

export const api = {
  session: () => request<AdminSession>("/api/session"),
  // Reachable before login: the sign-in screen says which server it belongs to.
  publicBranding: () => request<PublicBranding>("/api/public/branding"),
  publicIconURL: () => withBase(`/api/public/icon?t=${Date.now()}`),
  // The built-in operator is named "owpengram" and is checked against the
  // configured TELESRV_ADMIN_UI_PASSWORD / _TOKEN -- the break-glass login
  // that still works when the database is unreachable. A blank username is
  // rejected: there is no anonymous way in.
  login: async (secret: string, username = "") => {
    const result = await request<AdminLoginResult>("/api/login", {
      method: "POST",
      body: JSON.stringify({ username, secret })
    });
    // Stashed here rather than in the caller so no login path can forget it.
    rememberCSRFToken(result.csrf_token);
    return result;
  },
  logout: () => request<{ ok: boolean }>("/api/logout", { method: "POST", body: "{}" }),
  adminUsers: () => request<AdminConsoleUserList>("/api/admin-users"),
  accounts: (params: URLSearchParams) => request<AccountListResponse>(`/api/accounts?${params.toString()}`),
  accountStats: () => request<AccountStatsResponse>("/api/accounts/stats"),
  sharedDeviceGroups: (params: URLSearchParams) => request<SharedDeviceGroupListResponse>(`/api/accounts/shared-devices?${params.toString()}`),
  account: (id: number) => request<AccountDetail>(`/api/accounts/${id}`),
  channels: (params: URLSearchParams) => request<ChannelListResponse>(`/api/channels?${params.toString()}`),
  channel: (id: number) => request<ChannelDetail>(`/api/channels/${id}`),
  bots: (params: URLSearchParams) => request<BotListResponse>(`/api/bots?${params.toString()}`),
  broadcasts: (params: URLSearchParams) => request<BroadcastListResponse>(`/api/broadcasts?${params.toString()}`),
  bot: (id: number) => request<BotDetail>(`/api/bots/${id}`),
  botAPIStats: (days: number, botID?: number) =>
    request<BotAPIRequestStatsResponse>(`/api/bot-api-stats?days=${days}${botID !== undefined ? `&bot_id=${botID}` : ""}`),
  collectibleUsernames: (params: URLSearchParams) =>
    request<CollectibleUsernameListResponse>(`/api/collectible-usernames?${params.toString()}`),
  collectibleUsername: (id: string) =>
    request<CollectibleUsernameDetail>(`/api/collectible-usernames/${encodeURIComponent(id)}`),
  dashboard: () => request<DashboardResponse>("/api/dashboard"),
  dashboardActivity: (range: ActivityRange = "30") =>
    request<DashboardActivity>(`/api/dashboard/activity?range=${encodeURIComponent(range)}`),
  dashboardOnline: () => request<OnlineCurve>("/api/dashboard/online"),
  // Day notes on the statistics. Adding/deleting is one confirmed step: the
  // server still records each as a command in the audit log.
  dashboardNotes: (range: ActivityRange = "30") =>
    request<{ notes: StatsNote[] }>(`/api/dashboard/notes?range=${encodeURIComponent(range)}`),
  addStatsNote: (day: string, text: string) =>
    request<CommandResult>("/api/actions/add-stats-note", {
      method: "POST",
      body: JSON.stringify({ day, text, confirm: true })
    }),
  deleteStatsNote: (id: number) =>
    request<CommandResult>("/api/actions/delete-stats-note", {
      method: "POST",
      body: JSON.stringify({ id, confirm: true })
    }),
  auditLogs: (params: URLSearchParams) => request<AuditLogListResponse>(`/api/audit-logs?${params.toString()}`),
  premiumPlans: () => request<PremiumPlanListResponse>("/api/premium/plans"),
  premiumPayment: (id: string) => request<PremiumPaymentIntent>(`/api/premium/payments/${encodeURIComponent(id)}`),
  cryptoInvoices: (params: URLSearchParams) =>
    request<CryptoInvoiceListResponse>(`/api/cryptopay/invoices?${params.toString()}`),
  payments: () => request<PaymentsOverview>("/api/payments"),
  cryptoProvider: () => request<CryptoProviderView>("/api/cryptopay/provider"),
  cryptoProviderTest: (body: { api_key?: string; sandbox?: boolean }) =>
    request<CryptoProviderTestResult>("/api/actions/cryptopay-provider-test", { method: "POST", body: JSON.stringify(body) }),
  starsTop: (params: URLSearchParams) => request<StarsTopResponse>(`/api/stars/top?${params.toString()}`),
  starsLedger: (userID: string, params: URLSearchParams) =>
    request<StarsLedgerResponse>(`/api/stars/ledger/${encodeURIComponent(userID)}?${params.toString()}`),
  starsWallet: (kind: "bots" | "channels", id: number, params: URLSearchParams) =>
    request<StarsWalletResponse>(`/api/stars/${kind}/${id}?${params.toString()}`),
  accountRatings: (params: URLSearchParams) => request<AccountRatingListResponse>(`/api/account-ratings?${params.toString()}`),
  accountRating: (userID: string) => request<AccountRatingDetail>(`/api/account-ratings/${encodeURIComponent(userID)}`),
  storageStats: () => request<StorageStatsResponse>("/api/storage/stats"),
  storageAccounts: (params: URLSearchParams) =>
    request<AccountStorageListResponse>(`/api/storage/accounts?${params.toString()}`),
  storageObjects: (params: URLSearchParams) => request<StorageObjectListResponse>(`/api/storage/objects?${params.toString()}`),
  storageOrphans: (limit = 200) => request<StorageOrphanReport>(`/api/storage/orphans?limit=${limit}`),
  verificationApplications: (params: URLSearchParams) =>
    request<VerificationApplicationListResponse>(`/api/verification/applications?${params.toString()}`),
  // The application id is an int64 decimal string end to end, so it is never
  // parsed into a number on the way to the URL.
  verificationApplication: (id: string) =>
    request<VerificationApplicationDetail>(`/api/verification/applications/${encodeURIComponent(id)}`),
  verificationCounts: () => request<VerificationCountsResponse>("/api/verification/counts"),
  // Third-party verification lives under its own prefix: the two mechanisms share
  // no state, so they share no route either.
  botVerifiers: (params: URLSearchParams) =>
    request<BotVerifierListResponse>(`/api/botverification/verifiers?${params.toString()}`),
  verificationIcons: (params: URLSearchParams) =>
    request<VerificationIconListResponse>(`/api/botverification/icons?${params.toString()}`),
  customVerifications: (params: URLSearchParams) =>
    request<CustomVerificationListResponse>(`/api/botverification/marks?${params.toString()}`),
  customVerificationRequests: (params: URLSearchParams) =>
    request<CustomVerificationRequestListResponse>(`/api/botverification/requests?${params.toString()}`),
  // The application id is an int64 decimal string end to end, so it is never parsed
  // into a number on the way to the URL.
  customVerificationRequest: (id: string) =>
    request<CustomVerificationRequestDetail>(`/api/botverification/requests/${encodeURIComponent(id)}`),
  botVerificationCounts: () => request<BotVerificationCountsResponse>("/api/botverification/counts"),
  emoji: (params: URLSearchParams) => request<EmojiListResponse>(`/api/emoji?${params.toString()}`),
  emojiAnimation: (documentID: string) => request<Record<string, unknown>>(`/api/emoji/${encodeURIComponent(documentID)}/animation`),
  messages: (params: URLSearchParams) => request<MessageListResponse>(`/api/messages?${params.toString()}`),
  message: (ownerUserID: number, msgID: number) => {
    const params = new URLSearchParams({ owner_user_id: String(ownerUserID), msg_id: String(msgID) });
    return request<MessageDetail>(`/api/messages/detail?${params.toString()}`);
  },
  groupMessages: (params: URLSearchParams) => request<GroupMessageListResponse>(`/api/messages/groups?${params.toString()}`),
  groupMessage: (channelID: number, msgID: number) => {
    const params = new URLSearchParams({ channel_id: String(channelID), msg_id: String(msgID) });
    return request<GroupMessageDetail>(`/api/messages/groups/detail?${params.toString()}`);
  },
  moderationCases: (params: URLSearchParams) =>
    request<{ cases: ModerationCaseRow[] }>(`/api/moderation/cases?${params.toString()}`),
  moderationCase: (id: number) =>
    request<ModerationCaseDetail>(`/api/moderation/cases/${id}`),
  moderationReport: (id: number) =>
    request<ModerationReport>(`/api/moderation/reports/${id}`),
  claimModerationCase: (id: number, expectedVersion: number) =>
    request<ModerationCaseRow>(`/api/moderation/cases/${id}/claim`, {
      method: "POST",
      body: JSON.stringify({ expected_version: expectedVersion })
    }),
  decideModerationCase: (id: number, payload: Record<string, unknown>) =>
    request<{ created: boolean; case: ModerationCaseDetail }>(`/api/moderation/cases/${id}/decide`, {
      method: "POST",
      body: JSON.stringify(payload)
    }),
  reviewModerationAppeal: (caseID: number, appealID: number, payload: Record<string, unknown>) =>
    request<{ created: boolean; case: ModerationCaseDetail }>(`/api/moderation/cases/${caseID}/appeals/${appealID}/review`, {
      method: "POST",
      body: JSON.stringify(payload)
    }),
	stickerSets: (kind: string) => request<StickerSetListResponse>(`/api/stickers?kind=${encodeURIComponent(kind)}`),
	stickerSetDocuments: (setID: string) => request<{ document_ids: string[] }>(`/api/stickers/${encodeURIComponent(setID)}/documents`),
	stickerDocumentAnimationURL: (documentID: string) => withBase(`/api/stickers/documents/${encodeURIComponent(documentID)}/animation`),
	gifCatalogDocumentPreviewURL: (documentID: string) => withBase(`/api/gif-catalog/documents/${encodeURIComponent(documentID)}/preview`),
	createStickerSet: (form: FormData) => request<CommandResult>("/api/actions/create-sticker-set", { method: "POST", body: form }),
	setAccountAvatar: (form: FormData) => request<CommandResult>("/api/actions/set-account-avatar", { method: "POST", body: form }),
	setAccountAvatarVideo: (form: FormData) => request<CommandResult>("/api/actions/set-account-avatar-video", { method: "POST", body: form }),
	setChannelAvatar: (form: FormData) => request<CommandResult>("/api/actions/set-channel-avatar", { method: "POST", body: form }),
	addStickerToSet: (form: FormData) => request<CommandResult>("/api/actions/add-sticker-to-set", { method: "POST", body: form }),
	stickerPacks: (kind: string) => request<{ packs: StickerPackRow[] }>(`/api/sticker-packs?kind=${encodeURIComponent(kind)}`),
	uploadStickerPack: (form: FormData, onProgress?: (loaded: number, total: number) => void) =>
		uploadWithProgress<CommandResult>("/api/actions/upload-sticker-pack", form, onProgress),
	stickerPackUpload: (uploadID: string) => request<StickerPackUpload>(`/api/sticker-packs/uploads/${encodeURIComponent(uploadID)}`),
	stickerPackUploadFileURL: (uploadID: string, documentID: string, thumb = false) =>
		withBase(`/api/sticker-packs/uploads/${encodeURIComponent(uploadID)}/files/${encodeURIComponent(documentID)}${thumb ? "?thumb=1" : ""}`),
	gifCatalog: () => request<GifCatalogListResponse>("/api/gif-catalog"),
	gifPacks: () => request<{ packs: GifPackRow[] }>("/api/gif-packs"),
	uploadGifPack: (form: FormData, onProgress?: (loaded: number, total: number) => void) =>
		uploadWithProgress<CommandResult>("/api/actions/upload-gif-pack", form, onProgress),
	gifPackUpload: (uploadID: string) => request<GifPackUpload>(`/api/gif-packs/uploads/${encodeURIComponent(uploadID)}`),
	gifPackUploadGifURL: (uploadID: string, gifID: string) =>
		withBase(`/api/gif-packs/uploads/${encodeURIComponent(uploadID)}/gifs/${encodeURIComponent(gifID)}`),
	createGifCatalogEntry: (form: FormData) => request<CommandResult>("/api/actions/create-gif-catalog-entry", { method: "POST", body: form }),
	wallpaperGallery: () => request<WallpaperGalleryResponse>("/api/wallpapers"),
	attachMenuBots: () => request<AttachMenuBotsResponse>("/api/attach-menu-bots"),
	wallpaperThumbURL: (id: string) => withBase(`/api/wallpapers/${encodeURIComponent(id)}/thumb`),
	createGalleryWallpaper: (form: FormData) => request<CommandResult>("/api/actions/create-gallery-wallpaper", { method: "POST", body: form }),
	starGiftCatalog: () => request<StarGiftCatalogListResponse>("/api/star-gift-catalog"),
	starGiftCatalogAnimationURL: (giftID: string) => withBase(`/api/star-gift-catalog/${encodeURIComponent(giftID)}/animation`),
	giftAnimation: (giftID: string) => request<Record<string, unknown>>(`/api/star-gift-catalog/${encodeURIComponent(giftID)}/animation`),
	createStarGiftCatalogEntry: (form: FormData) => request<CommandResult>("/api/actions/create-star-gift-catalog-entry", { method: "POST", body: form }),
	giftCollectibles: (giftID: string) => request<StarGiftCollectiblePreview>(`/api/star-gift-catalog/${encodeURIComponent(giftID)}/collectibles`),
	giftCollectibleAnimation: (giftID: string, kind: "model" | "pattern", attributeID: string) =>
		request<Record<string, unknown>>(`/api/star-gift-catalog/${encodeURIComponent(giftID)}/collectibles/${kind}/${encodeURIComponent(attributeID)}/animation`),
	publishGiftCollectibles: (form: FormData) => request<CommandResult>("/api/actions/publish-star-gift-collectibles", { method: "POST", body: form }),
	giftPacks: () => request<{ packs: GiftPack[] }>("/api/gift-packs"),
	giftPackAnimation: (packID: string, slug: string) =>
		request<Record<string, unknown>>(`/api/gift-packs/${encodeURIComponent(packID)}/animations/${encodeURIComponent(slug)}`),
	uploadGiftPack: (form: FormData) => request<CommandResult>("/api/actions/upload-gift-pack", { method: "POST", body: form }),
  serverIdentity: () => request<ServerIdentity>("/api/server/identity"),
  // share_url is the https page carrying the same link; absent when no public URL is set.
  addServerLink: () => request<{ link: string; share_url?: string }>("/api/server/add-server-link"),
  uploadServerIcon: (form: FormData) => request<CommandResult>("/api/actions/upload-server-icon", { method: "POST", body: form }),
  serverIconURL: () => withBase(`/api/server/icon?t=${Date.now()}`),
  serverEnv: () => request<EnvGroup[]>("/api/server/env"),
  // Invalid .env settings: blocking ones stop owpengram-server, the rest it
  // ignores in favour of the default. Re-read from .env on every call.
  configIssues: () => request<{ issues: ConfigIssue[] }>("/api/server/config-issues"),
  // The save-time check on values being edited, without saving anything.
  validateServerEnv: (values: Record<string, string>) =>
    request<{ ok: boolean; key?: string; error?: string }>("/api/server/env/validate", {
      method: "POST",
      body: JSON.stringify({ values })
    }),
  signInOverview: () => request<SignInOverview>("/api/server/sign-in"),
  serverStatus: () => request<ServerStatus>("/api/server/status"),
  serverStartupLog: () => request<ServerStartupLog>("/api/server/startup-log"),
  serverStorage: () => request<StorageSettings>("/api/server/storage"),
  checkServerUpdates: () => request<{ commits_behind: number; release_latest?: string; release_available?: boolean }>("/api/server/check-updates"),
  // Ban evasion. live=false skips the on-demand scan for linked accounts.
  accountEvasion: (id: number | string, live: boolean) =>
    request<AccountEvasion>(`/api/evasion/accounts/${id}${live ? "" : "?live=0"}`),
  channelNameHistory: (id: number | string) =>
    request<{ changes: EvasionProfileChange[] | null }>(`/api/evasion/channels/${id}/name-history`),
  evasionSettings: () => request<EvasionSettings>("/api/evasion/settings"),
  evasionLinks: (params: URLSearchParams) => request<{ links: EvasionLink[] | null }>(`/api/evasion/links?${params.toString()}`),
  evasionRestrictions: (all: boolean) =>
    request<{ restrictions: EvasionRestrictionView[] | null }>(`/api/evasion/restrictions${all ? "?all=1" : ""}`),
  evasionIPBans: (all: boolean) => request<{ bans: EvasionIPBan[] | null }>(`/api/evasion/ip-bans${all ? "?all=1" : ""}`),
  evasionCaseGroups: () => request<{ groups: EvasionCaseGroup[] | null }>("/api/evasion/case-groups"),
  action: (path: string, payload: Record<string, unknown>) => request<CommandResult>(path, {
    method: "POST",
    body: JSON.stringify(payload)
  })
};
