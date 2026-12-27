// Human names for .env settings. The server's .env.example gives each key a
// comment, not a name, so the settings page derives one from the key itself
// (TELESRV_LOGIN_HISTORY_RETENTION -> "Login history retention") and shows
// the raw key underneath as a small caption. A few keys read badly that way
// and get a name of their own below.

const LABELS: Record<string, string> = {
  TELESRV_LISTEN: "Listen address",
  TELESRV_ADVERTISE_IP: "Public IP address",
  TELESRV_DC: "Data center number",
  TELESRV_FROZEN_ACCOUNT_POLICY: "What freezing an account does",
  TELESRV_PROXY_PROTOCOL_TRUSTED_NETWORKS: "Trusted PROXY protocol senders",
  TELESRV_WEBSOCKET_TRUSTED_PROXIES: "Trusted reverse proxies (WebSocket)",
  TELESRV_EVASION_SHARED_IP_MAX_ACCOUNTS: "Shared IP threshold (linked accounts)",
  TELESRV_EVASION_IGNORE_NETWORKS: "Networks ignored for linked accounts",
  TELESRV_MONETIZATION_ENABLED: "Paid features",
  TELESRV_ADMIN_PRIVATE_VIEW_SILENT: "Silent private-view (no notice to the person)",
  TELESRV_UPDATE_CHECK: "Check for new releases",
  TELESRV_BLOB_BACKEND: "Media storage backend",
  TELESRV_BLOB_DIR: "Media folder",
  TELESRV_ADMIN_API_TOKEN: "Admin API token",
  TELESRV_ADMIN_UI_PASSWORD: "Admin panel password",
  TELESRV_ADMIN_UI_TOKEN: "Admin panel token",
  TELESRV_ADMIN_SESSION_KEY: "Admin session key",
  TELESRV_ADMIN_UI_ADDR: "Admin panel address",
  TELESRV_ADMIN_API_ADDR: "Admin API address"
};

// Words that are names or acronyms and keep their own spelling.
const WORDS: Record<string, string> = {
  ip: "IP",
  ips: "IPs",
  url: "URL",
  urls: "URLs",
  api: "API",
  smtp: "SMTP",
  ai: "AI",
  ttl: "TTL",
  asr: "ASR",
  dc: "DC",
  s3: "S3",
  ssl: "SSL",
  tls: "TLS",
  mtproto: "MTProto",
  oidc: "OIDC",
  turn: "TURN",
  stun: "STUN",
  rtmp: "RTMP",
  id: "ID",
  ids: "IDs",
  otp: "OTP",
  sms: "SMS",
  dsn: "DSN",
  ui: "UI",
  geoip: "GeoIP",
  webauthn: "WebAuthn",
  websocket: "WebSocket",
  http: "HTTP",
  https: "HTTPS",
  tcp: "TCP",
  udp: "UDP",
  gif: "GIF",
  nowpayments: "NOWPayments",
  openai: "OpenAI",
  postgres: "Postgres",
  rsa: "RSA",
  ipn: "IPN",
  cdn: "CDN",
  pg: "PG",
  tz: "TZ",
  mb: "MB",
  gb: "GB",
  kb: "KB",
  db: "DB"
};

// envKeyLabel names one .env setting for people.
export function envKeyLabel(key: string): string {
  if (LABELS[key]) return LABELS[key];
  const words = key.replace(/^TELESRV_/, "").toLowerCase().split("_").filter(Boolean);
  if (words.length === 0) return key;
  // A "_DEFAULT" / "_PREMIUM" pair reads as "... (without Premium)" / "... (Premium)".
  let suffix = "";
  const last = words[words.length - 1];
  if (words.length > 1 && (last === "default" || last === "premium")) {
    words.pop();
    suffix = last === "default" ? " (without Premium)" : " (Premium)";
  }
  if (words.length > 1 && words[words.length - 1] === "enable") {
    words.pop();
  }
  const text = words.map((word) => WORDS[word] ?? word).join(" ");
  return text.charAt(0).toUpperCase() + text.slice(1) + suffix;
}

// cleanEnvDescription tidies a comment copied from .env.example for the
// panel: section rulers ("--- Login history (docs/...) ---"), protocol method
// names in brackets ("(help.getAppConfig)") and a "--" used as a dash.
export function cleanEnvDescription(text: string): string {
  let out = text;
  // "--- Title (docs/x.md) ---" rulers left over from the file's layout.
  out = out.replace(/-{3,}.*?-{3,}/g, " ");
  // Protocol method names: "(help.getAppConfig)", "(story_expiring_limit_*)".
  out = out.replace(/\s*\((?:[a-z]+\.[a-z][A-Za-z]+|[a-z]+(?:_[a-z*]+)+)(?:,\s*[a-z]+\.[a-z][A-Za-z]+)*\)/g, "");
  // A sentence that starts with a bare method name: "messages.getX (dictation ..." -> "Dictation ...".
  out = out.replace(/^\s*[a-z]+\.[a-z][A-Za-z]+\s*\(([^)]*)\)\s*/, (_m, inner: string) => inner.charAt(0).toUpperCase() + inner.slice(1) + ". ");
  out = out.replace(/\s+--\s+/g, " — ");
  out = out.replace(/^\s*--\s*/, "");
  return out.replace(/\s{2,}/g, " ").trim();
}

// fieldDescriptions returns what to show under each field of a group: the
// cleaned description, or "" where it only repeats the field above (a
// "_DEFAULT" / "_PREMIUM" pair shares one comment in .env.example).
export function fieldDescriptions(fields: { key: string; description: string }[]): string[] {
  let previous = "";
  return fields.map((field) => {
    const text = cleanEnvDescription(field.description);
    const shown = text && text !== previous ? text : "";
    previous = text;
    return shown;
  });
}
