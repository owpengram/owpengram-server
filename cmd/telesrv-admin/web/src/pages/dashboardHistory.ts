import type { ActivityRange, DayActivity, StatsNote } from "../types";

// Helpers for the overview's statistics history: the range picker, grouping
// long ranges into weeks or months, UTC date labels and the CSV export.

export const RANGES: { key: ActivityRange; label: string }[] = [
  { key: "30", label: "30 days" },
  { key: "90", label: "90 days" },
  { key: "365", label: "Year" },
  { key: "all", label: "All time" }
];

const RANGE_KEY = "overview.range";

// The picked range is a per-viewer convenience; without storage it is 30 days.
export function loadRange(): ActivityRange {
  try {
    const v = window.localStorage.getItem(RANGE_KEY);
    if (v && RANGES.some((r) => r.key === v)) return v as ActivityRange;
  } catch {
    // Storage blocked: default range.
  }
  return "30";
}

export function saveRange(range: ActivityRange): void {
  try {
    window.localStorage.setItem(RANGE_KEY, range);
  } catch {
    // Not remembered; nothing else depends on it.
  }
}

const utcDate = (date: string) => new Date(`${date}T00:00:00Z`);

// English like the rest of the panel, whatever the browser's locale.
export function shortDay(date: string): string {
  return utcDate(date).toLocaleDateString("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
}

export function longDay(date: string): string {
  return utcDate(date).toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}

function monthLabel(date: string, long: boolean): string {
  return utcDate(date).toLocaleDateString("en-GB", { month: long ? "long" : "short", year: "numeric", timeZone: "UTC" });
}

// "HH:MM" of an RFC 3339 instant, in UTC.
export function utcTime(iso?: string): string {
  if (!iso) return "";
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toISOString().slice(11, 16);
}

export type HistoryBucket = {
  key: string;
  label: string;
  title: string;
  messages: number;
  private: number;
  group: number;
  posts: number;
  newUsers: number;
  newBots: number;
  newGroups: number;
  newChannels: number;
  // Highest daily peak in the bucket, with its day and time.
  peak: number | null;
  peakDate?: string;
  peakAt?: string;
  // The day's count, or the bucket's daily average for weeks and months.
  active: number | null;
  calls: number | null;
  answered: number | null;
};

export type HistoryUnit = "day" | "week" | "month";

// bucketKey is the bucket a day falls in: the day itself, its week's Monday,
// or the first of its month.
export function bucketKey(date: string, unit: HistoryUnit): string {
  if (unit === "week") {
    const d = utcDate(date);
    d.setUTCDate(d.getUTCDate() - ((d.getUTCDay() + 6) % 7)); // back to Monday
    return d.toISOString().slice(0, 10);
  }
  if (unit === "month") return `${date.slice(0, 7)}-01`;
  return date;
}

// A bar per day up to 120 days, then per week, then per month past two years.
export function bucketize(days: DayActivity[]): { unit: HistoryUnit; buckets: HistoryBucket[] } {
  const unit: HistoryUnit = days.length <= 120 ? "day" : days.length <= 731 ? "week" : "month";
  const groups = new Map<string, DayActivity[]>();
  for (const d of days) {
    const key = bucketKey(d.date, unit);
    const list = groups.get(key);
    if (list) list.push(d);
    else groups.set(key, [d]);
  }
  const buckets: HistoryBucket[] = [];
  for (const [key, list] of groups) {
    const b: HistoryBucket = {
      key,
      label: unit === "month" ? monthLabel(key, false) : shortDay(key),
      title: unit === "day" ? longDay(key) : unit === "week" ? `Week of ${longDay(key)}` : monthLabel(key, true),
      messages: 0,
      private: 0,
      group: 0,
      posts: 0,
      newUsers: 0,
      newBots: 0,
      newGroups: 0,
      newChannels: 0,
      peak: null,
      active: null,
      calls: null,
      answered: null
    };
    let activeSum = 0;
    let activeDays = 0;
    for (const d of list) {
      b.messages += d.messages;
      b.private += d.private_messages;
      b.group += d.group_messages;
      b.posts += d.channel_posts;
      b.newUsers += d.new_users;
      b.newBots += d.new_bots;
      b.newGroups += d.new_groups;
      b.newChannels += d.new_channels;
      if (d.peak_online !== null && (b.peak === null || d.peak_online > b.peak)) {
        b.peak = d.peak_online;
        b.peakDate = d.date;
        b.peakAt = d.peak_online_at;
      }
      if (d.active_users !== null) {
        activeSum += d.active_users;
        activeDays++;
      }
      if (d.calls !== null) {
        b.calls = (b.calls ?? 0) + d.calls;
        b.answered = (b.answered ?? 0) + (d.calls_answered ?? 0);
      }
    }
    if (activeDays > 0) b.active = Math.round(activeSum / activeDays);
    buckets.push(b);
  }
  return { unit, buckets };
}

// The apps shown as their own columns; anything else counts as "other".
export const APP_CLIENTS = ["android", "desktop", "web", "ios"] as const;

// appUsers sums a day's active accounts on one app over all its systems.
export function appUsers(d: DayActivity, client: string): number | null {
  if (!d.apps) return null;
  let n = 0;
  for (const [key, v] of Object.entries(d.apps)) {
    const c = key.split("/")[0];
    if (c === client || (client === "other" && !(APP_CLIENTS as readonly string[]).includes(c))) n += v;
  }
  return n;
}

// appBreakdown lists one app's systems, e.g. "android 15, ios 8".
export function appBreakdown(d: DayActivity, client: string): string | undefined {
  if (!d.apps) return undefined;
  const parts = Object.entries(d.apps)
    .filter(([key]) => key.split("/")[0] === client)
    .sort((a, b) => b[1] - a[1])
    .map(([key, v]) => `${key.split("/")[1]} ${v}`);
  return parts.length ? parts.join(", ") : undefined;
}

// groupNotes files notes under a key (their day, or the chart bucket the day
// falls in), keeping the order the server sent them in.
export function groupNotes(notes: StatsNote[], key: (n: StatsNote) => string = (n) => n.day): Map<string, StatsNote[]> {
  const out = new Map<string, StatsNote[]>();
  for (const n of notes) {
    const k = key(n);
    const list = out.get(k);
    if (list) list.push(n);
    else out.set(k, [n]);
  }
  return out;
}

// A CSV field: quoted when it holds a comma, quote or line break.
function csvField(v: string): string {
  return /[",\r\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v;
}

// downloadDailyCsv saves the shown days as a spreadsheet-friendly CSV. The
// day's notes are the last column, joined with " | ".
export function downloadDailyCsv(days: DayActivity[], range: ActivityRange, notesByDay?: Map<string, StatsNote[]>): void {
  const header = [
    "day",
    "peak_online",
    "peak_online_at_utc",
    "active_accounts",
    "new_accounts",
    "messages",
    "private_messages",
    "group_messages",
    "channel_posts",
    "new_groups",
    "new_channels",
    "new_bots",
    "calls",
    "calls_answered",
    "group_calls",
    "photos",
    "documents",
    "media_bytes",
    ...APP_CLIENTS.map((c) => `active_${c}`),
    "active_other",
    "notes"
  ];
  const cell = (v: number | string | null | undefined) => (v === null || v === undefined ? "" : String(v));
  const rows = days.map((d) =>
    [
      d.date,
      d.peak_online,
      utcTime(d.peak_online_at),
      d.active_users,
      d.new_users,
      d.messages,
      d.private_messages,
      d.group_messages,
      d.channel_posts,
      d.new_groups,
      d.new_channels,
      d.new_bots,
      d.calls,
      d.calls_answered,
      d.group_calls,
      d.photos,
      d.documents,
      d.media_bytes,
      ...APP_CLIENTS.map((c) => appUsers(d, c)),
      appUsers(d, "other")
    ]
      .map(cell)
      .concat(csvField((notesByDay?.get(d.date) ?? []).map((n) => n.text).join(" | ")))
      .join(",")
  );
  const blob = new Blob([[header.join(","), ...rows].join("\n") + "\n"], { type: "text/csv" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `server-stats-${range === "all" ? "all" : `${range}d`}-${days[days.length - 1]?.date ?? "empty"}.csv`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
}
