import type { AccountRow, ChannelRow } from "../types";

export function displayPhone(value: string): string {
  const phone = value.trim();
  if (!phone || phone.startsWith("+")) return phone;
  return /^\d+$/.test(phone) ? `+${phone}` : phone;
}

// displayContact is what identifies an account to a person: the email an
// email-signup account registered with (its phone is only a stand-in number),
// else the phone number.
export function displayContact(row: { Phone: string; SignupEmail?: string }): string {
  return row.SignupEmail?.trim() || displayPhone(row.Phone);
}

export function displayUsername(value: string): string {
  const username = value.trim();
  if (!username) return "";
  return username.startsWith("@") ? username : `@${username}`;
}

export function displayName(row: Pick<AccountRow, "FirstName" | "LastName">): string {
  return `${row.FirstName || ""} ${row.LastName || ""}`.trim() || "-";
}

export function channelKind(ch: ChannelRow): string {
  if (ch.Broadcast && !ch.Megagroup) return "Channel";
  if (ch.Megagroup && ch.Forum) return "Group (forum)";
  if (ch.Megagroup) return "Group";
  return "Channel / Group";
}

// One fixed English date style for the whole console, whatever the
// browser's language: "26 Dec 2026, 23:53" in the operator's own time zone.
// Built by hand rather than with toLocaleString so no locale ("19 черв.") and
// no locale-specific punctuation leaks in.
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const pad2 = (n: number) => String(n).padStart(2, "0");

export function formatDateValue(date: Date, withTime = true): string {
  if (Number.isNaN(date.getTime())) return "";
  const day = `${date.getDate()} ${MONTHS[date.getMonth()]} ${date.getFullYear()}`;
  return withTime ? `${day}, ${pad2(date.getHours())}:${pad2(date.getMinutes())}` : day;
}

// formatShortDay is "26 Dec", with the year only when it is not this year.
export function formatShortDay(date: Date): string {
  if (Number.isNaN(date.getTime())) return "";
  const base = `${date.getDate()} ${MONTHS[date.getMonth()]}`;
  return date.getFullYear() === new Date().getFullYear() ? base : `${base} ${date.getFullYear()}`;
}

export function formatTimeOfDay(date: Date): string {
  if (Number.isNaN(date.getTime())) return "";
  return `${pad2(date.getHours())}:${pad2(date.getMinutes())}`;
}

export function formatDate(value: string): string {
  if (!value || value.startsWith("0001-")) return "";
  return formatDateValue(new Date(value));
}

// formatRelative says how long ago something was ("5 min ago", "yesterday"),
// falling back to the date once it is more than a week old. The exact time
// belongs in a tooltip (formatDate) next to it; RelativeTime does both.
export function formatRelative(value: string): string {
  if (!value || value.startsWith("0001-")) return "";
  const date = new Date(value);
  const ms = date.getTime();
  if (Number.isNaN(ms)) return "";
  const seconds = Math.round((Date.now() - ms) / 1000);
  if (seconds < 0) return formatShortDay(date);
  if (seconds < 60) return "just now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} h ago`;
  const days = Math.floor(hours / 24);
  if (days === 1) return "yesterday";
  if (days < 7) return `${days} days ago`;
  return formatShortDay(date);
}

export function formatUnix(value: number): string {
  if (!value || value <= 0) return "";
  return formatDateValue(new Date(value * 1000));
}

// formatNumber is the one way a count is written: "1,234", never the
// browser's own grouping.
export function formatNumber(value: number): string {
  return Number.isFinite(value) ? value.toLocaleString("en-US") : String(value);
}

// safeHttpURL vets a link an applicant typed. Only http(s) is turned into an
// anchor: a submitted string may just as well be javascript:, data: or a bare
// word, and must stay inert text in that case. The parsed href is returned so a
// malformed authority cannot slip through the prefix test.
export function safeHttpURL(value: string): string {
  const raw = (value ?? "").trim();
  if (!/^https?:\/\//i.test(raw)) return "";
  try {
    const parsed = new URL(raw);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return "";
    return parsed.href;
  } catch {
    return "";
  }
}

export function toInt(value: string): number {
  if (!value.trim()) return 0;
  const parsed = Number.parseInt(value, 10);
  return Number.isFinite(parsed) ? parsed : 0;
}

// int64 values arrive as JSON strings; keep parsing tolerant so an unexpected
// empty string or "null" never renders as NaN.
export function toNumeric(value: string): number {
  const raw = (value ?? "").trim();
  if (!raw) return 0;
  const parsed = Number(raw);
  return Number.isFinite(parsed) ? parsed : 0;
}

export function formatQuantity(value: string): string {
  const raw = (value ?? "").trim();
  if (!raw) return "0";
  const parsed = Number(raw);
  return Number.isFinite(parsed) ? parsed.toLocaleString("en-US") : raw;
}

// Currency scaling for fragment.collectibleInfo.
//
// The wire format is integer smallest units: core.telegram.org says amount is
// "Total price in the smallest units of the currency (integer, not
// float/double)" -- $1.45 is 145 -- and crypto_amount likewise, so TON is
// nanotons (1 TON = 1e9). Clients divide by that exponent before drawing the
// price, which is why a panel that both stores and shows the raw integer makes an
// operator type 900 for "900 TON" and Telegram Desktop then renders 0.0000009.
//
// Everything the operator reads or types in the panel is therefore in whole
// currency units, and these helpers are the only conversion boundary.
const currencyExponents: Record<string, number> = {
  // Stars have no subunit: an XTR amount is a count of stars.
  XTR: 0,
  // Nanotons.
  TON: 9,
  // Fiat minor units.
  USD: 2,
  EUR: 2,
  RUB: 2
};

export function currencyExponent(currency: string): number {
  const key = (currency ?? "").trim().toUpperCase();
  // Two decimals is the ISO 4217 default, and it is what an unknown fiat code
  // most likely is; guessing 0 would silently multiply a price by 100.
  return key in currencyExponents ? currencyExponents[key] : 2;
}

// formatCurrencyAmount renders smallest units as whole currency units. It works
// on the decimal string rather than a JS number so a nanoton amount beyond
// Number.MAX_SAFE_INTEGER is not rounded on the way to the screen.
export function formatCurrencyAmount(value: string, currency: string): string {
  const raw = (value ?? "").trim();
  if (!raw) return "0";
  if (!/^-?\d+$/.test(raw)) return raw;
  const exponent = currencyExponent(currency);
  const negative = raw.startsWith("-");
  const digits = (negative ? raw.slice(1) : raw).replace(/^0+(?=\d)/, "");
  const padded = digits.padStart(exponent + 1, "0");
  const whole = padded.slice(0, padded.length - exponent) || "0";
  let fraction = exponent > 0 ? padded.slice(padded.length - exponent) : "";
  // Fiat keeps its two decimals the way a client draws them ($10.00); a
  // nine-decimal crypto amount would just be a wall of zeros, so trim those.
  if (exponent > 2) fraction = fraction.replace(/0+$/, "");
  const sign = negative ? "-" : "";
  return fraction ? `${sign}${groupDigits(whole)}.${fraction}` : `${sign}${groupDigits(whole)}`;
}

// groupDigits inserts thousands separators without going through a JS number, so
// a value past Number.MAX_SAFE_INTEGER keeps every digit.
function groupDigits(digits: string): string {
  return digits.replace(/\B(?=(\d{3})+(?!\d))/g, " ");
}

// formatCurrency is formatCurrencyAmount with the code appended, which is the
// shape every price cell in the panel wants.
export function formatCurrency(value: string, currency: string): string {
  const code = (currency ?? "").trim().toUpperCase();
  const amount = formatCurrencyAmount(value, code);
  return code ? `${amount} ${code}` : amount;
}

// toSmallestUnits turns what the operator typed -- whole currency units, with an
// optional fraction -- into the integer decimal string the API expects. It
// returns null for anything that is not a plain non-negative amount, or that
// carries more decimals than the currency has, so the form can refuse instead of
// silently truncating a price.
export function toSmallestUnits(value: string, currency: string): string | null {
  const raw = (value ?? "").trim().replace(/\s+/g, "").replace(",", ".");
  if (!raw) return "0";
  if (!/^\d*(\.\d*)?$/.test(raw) || raw === "." ) return null;
  const exponent = currencyExponent(currency);
  const [wholePart, fractionPart = ""] = raw.split(".");
  if (fractionPart.length > exponent) return null;
  const digits = `${wholePart || "0"}${fractionPart.padEnd(exponent, "0")}`.replace(/^0+(?=\d)/, "");
  return digits === "" ? "0" : digits;
}

// formatBytes renders a byte count (as the JSON-string int64 the API sends)
// in the largest unit that keeps it readable. Parses the decimal string
// directly rather than through toNumeric first so precision past
// Number.MAX_SAFE_INTEGER isn't silently lost before the division.
export function formatBytes(value: string): string {
  const raw = (value ?? "").trim();
  if (!raw || !/^\d+$/.test(raw)) return "0 B";
  const bytes = Number(raw);
  if (!Number.isFinite(bytes)) return `${raw} B`;
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let size = bytes;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit++;
  }
  const precision = unit === 0 ? 0 : 1;
  return `${size.toFixed(precision)} ${units[unit]}`;
}

export function formatSigned(value: string): string {
  const raw = (value ?? "").trim();
  if (!raw) return "0";
  const parsed = Number(raw);
  if (!Number.isFinite(parsed)) return raw;
  return parsed > 0 ? `+${parsed.toLocaleString("en-US")}` : parsed.toLocaleString("en-US");
}

export function parseIDs(value: string, invalidMessage = "msg ids invalid"): number[] {
  const ids = value
    .split(/[\s,]+/)
    .map((item) => item.trim())
    .filter(Boolean)
    .map((item) => Number.parseInt(item, 10));
  if (ids.length === 0 || ids.some((id) => !Number.isFinite(id) || id <= 0)) {
    throw new Error(invalidMessage);
  }
  return ids;
}

// toUnixSeconds reads a datetime-local input. Such an input carries no zone, so
// the value parses as the operator's local time — which is the time they picked.
// 0 means "empty or unparseable", which every caller treats as "not scheduled".
export function toUnixSeconds(value: string): number {
  if (!value.trim()) return 0;
  const ms = new Date(value).getTime();
  return Number.isFinite(ms) ? Math.floor(ms / 1000) : 0;
}

// localInputValue formats a datetime-local default some seconds out, so a
// scheduling form never opens on a value the server would reject as past.
export function localInputValue(offsetSeconds: number): string {
  const at = new Date(Date.now() + offsetSeconds * 1000);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${at.getFullYear()}-${pad(at.getMonth() + 1)}-${pad(at.getDate())}T${pad(at.getHours())}:${pad(at.getMinutes())}`;
}
