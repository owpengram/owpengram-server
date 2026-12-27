import {
  ArrowDownToLine,
  ArrowRight,
  ArrowUpFromLine,
  ChevronRight,
  Cpu,
  Database,
  FaceRobot,
  Gear,
  HardDrive,
  Link,
  Megaphone,
  Plus,
  SealCheck,
  ShieldExclamation,
  Sliders,
  Xmark
} from "@gravity-ui/icons";
import { type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { AddServerLinkModal } from "../components/AddServerLinkModal";
import { RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { useServerUpdate } from "../components/pageHeader";
import { RestartOverlay, useAdminRestartWatcher } from "./ServerSettingsPage";
import { BarLineChart, Meter, Sparkline, TimeAreaChart } from "../components/charts";
import { Alert, PageFrame } from "../components/ui";
import { cacheGet, cacheKeys, cacheSet } from "../lib/cache";
import { formatBytes, formatQuantity, formatRelative, formatDateValue } from "../lib/format";
import {
  appBreakdown,
  appUsers,
  bucketKey,
  bucketize,
  DAILY_COLUMNS,
  type DailyColumnKey,
  downloadDailyCsv,
  groupNotes,
  longDay,
  loadDailyColumns,
  loadRange,
  RANGES,
  saveDailyColumns,
  saveRange,
  toggleDailyColumn,
  utcTime
} from "./dashboardHistory";
import {
  permissionBotsRead,
  permissionBroadcastsRead,
  permissionDashboardManage,
  permissionModerationReview,
  permissionServerManage,
  permissionVerificationReview,
  useCan
} from "../permissions";
import type { Navigate } from "../routing";
import { NeedsAttention } from "../components/AttentionItems";
import type { ActivityRange, DashboardActivity, DashboardResponse, DayActivity, OnlineCurve, StatsNote } from "../types";

const num = (v: number | undefined) => (v === undefined ? "" : formatQuantity(String(v)));

export function Dashboard({ navigate }: { navigate: Navigate }) {
  // Both seeded from this session's last values, so the overview opens on
  // numbers; the server answers both from memory too (statscache.go).
  const [data, setData] = useState<DashboardResponse | null>(() => cacheGet<DashboardResponse>(cacheKeys.dashboard) ?? null);
  const [activity, setActivity] = useState<DashboardActivity | null>(
    () => cacheGet<DashboardActivity>(cacheKeys.dashboardActivity) ?? null
  );
  const [online, setOnline] = useState<OnlineCurve | null>(() => cacheGet<OnlineCurve>(cacheKeys.dashboardOnline) ?? null);
  // The history range (charts and the daily table). 30 days is the overview's
  // own activity above; other ranges load on demand.
  const [range, setRangeState] = useState<ActivityRange>(loadRange);
  const [rangeHistory, setRangeHistory] = useState<DashboardActivity | null>(null);
  const [error, setError] = useState("");
  const [shareOpen, setShareOpen] = useState(false);
  const setRange = (next: ActivityRange) => {
    saveRange(next);
    setRangeState(next);
  };
  const session = useServerUpdate();
  // New commits on the branch this server was built from -- the same check
  // as Settings > Services' Update button, surfaced here so nobody has to go
  // looking for it.
  const [commitsBehind, setCommitsBehind] = useState(0);
  // Update runs from here, so the restart is waited out here too and the
  // panel comes back on the overview, not on Server settings.
  const restartWatcher = useAdminRestartWatcher();
  const version = session.version;

  const canBroadcast = useCan(permissionBroadcastsRead);
  const canBots = useCan(permissionBotsRead);
  const canServer = useCan(permissionServerManage);
  const canModeration = useCan(permissionModerationReview);
  const canVerification = useCan(permissionVerificationReview);
  const canNotes = useCan(permissionDashboardManage);

  // Day notes for the selected range. Read uncached on the server, so a note
  // just added shows on the reload that follows it.
  const [notes, setNotes] = useState<StatsNote[]>([]);
  const [notesError, setNotesError] = useState("");
  // The day the "Add note" dialog is open for, or null when it is closed.
  const [noteDay, setNoteDay] = useState<string | null>(null);
  // Notes show as one truncated line; a click opens the full text in place.
  const [openNotes, setOpenNotes] = useState<Set<number>>(() => new Set());
  const toggleNote = (id: number) =>
    setOpenNotes((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  const loadNotes = useCallback(async () => {
    try {
      const res = await api.dashboardNotes(range);
      setNotes(res.notes ?? []);
    } catch {
      // An older server has no notes: the charts and table just carry none.
    }
  }, [range]);
  useEffect(() => {
    void loadNotes();
    const timer = window.setInterval(() => void loadNotes(), 60000);
    return () => window.clearInterval(timer);
  }, [loadNotes]);
  // The note whose delete confirmation is open, or null.
  const [noteToDelete, setNoteToDelete] = useState<StatsNote | null>(null);
  // The day-by-day table's visible columns, remembered per browser.
  const [dailyColumns, setDailyColumnsState] = useState<DailyColumnKey[]>(() => loadDailyColumns());
  const toggleColumn = (key: DailyColumnKey) =>
    setDailyColumnsState((current) => {
      const next = toggleDailyColumn(current, key);
      saveDailyColumns(next);
      return next;
    });

  useEffect(() => {
    if (!canServer) return;
    let cancelled = false;
    async function checkCommits() {
      try {
        const result = await api.checkServerUpdates();
        if (!cancelled) setCommitsBehind(result.commits_behind);
      } catch {
        // No git checkout (an archive install) or no network: nothing to show.
      }
    }
    void checkCommits();
    const timer = window.setInterval(() => void checkCommits(), 10 * 60 * 1000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [canServer]);

  // Bumped by the header's Refresh button: re-runs every load below at once.
  const [refreshTick, setRefreshTick] = useState(0);
  const [refreshing, setRefreshing] = useState(false);

  useEffect(() => {
    let cancelled = false;
    // The two load independently: counts and host load are cheap and come
    // back first; the history may take longer and must not hold them up.
    async function loadCounts() {
      try {
        const fetched = await api.dashboard();
        // The server leaves storage out until its first count is done; keep
        // the figures already on screen (or cached) rather than blanking them.
        const prev = cacheGet<DashboardResponse>(cacheKeys.dashboard);
        const res = fetched.storage || !prev?.storage
          ? fetched
          : { ...fetched, storage: prev.storage, storage_as_of: prev.storage_as_of };
        cacheSet(cacheKeys.dashboard, res);
        if (!cancelled) setData(res);
      } catch (err) {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load the overview");
      }
    }
    async function loadActivity() {
      try {
        const res = await api.dashboardActivity();
        cacheSet(cacheKeys.dashboardActivity, res);
        if (!cancelled) setActivity(res);
      } catch {
        // The chart just stays empty; the counts above are what matter most.
      }
    }
    async function loadOnline() {
      try {
        const res = await api.dashboardOnline();
        cacheSet(cacheKeys.dashboardOnline, res);
        if (!cancelled) setOnline(res);
      } catch {
        // Older server without the online curve: the card says so.
      }
    }
    const first = Promise.all([loadCounts(), loadActivity(), loadOnline()]);
    if (refreshTick > 0) {
      setRefreshing(true);
      void first.finally(() => {
        if (!cancelled) setRefreshing(false);
      });
    }
    // Host load and online count are worth watching live; the history and the
    // day's peak move once a minute at most.
    const fast = window.setInterval(() => void loadCounts(), 5000);
    const slow = window.setInterval(() => {
      void loadActivity();
      void loadOnline();
    }, 60000);
    return () => {
      cancelled = true;
      window.clearInterval(fast);
      window.clearInterval(slow);
    };
  }, [refreshTick]);

  useEffect(() => {
    if (range === "30") return;
    let cancelled = false;
    const key = `${cacheKeys.dashboardActivity}.${range}`;
    setRangeHistory(cacheGet<DashboardActivity>(key) ?? null);
    async function load() {
      try {
        const res = await api.dashboardActivity(range);
        cacheSet(key, res);
        if (!cancelled) setRangeHistory(res);
      } catch {
        // Keeps whatever it had; the 30-day view still works.
      }
    }
    void load();
    const timer = window.setInterval(() => void load(), 5 * 60000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [range, refreshTick]);

  function refreshAll() {
    setRefreshTick((n) => n + 1);
    void loadNotes();
  }

  // The polled overview has the freshest answer; the session's copy is from sign-in.
  const update = data?.update ?? session.update;
  const counts = data?.counts;
  const storage = data?.storage;
  const host = data?.host;
  const history = data?.host_history ?? [];
  const days = activity?.days ?? [];

  const newUsers30 = days.reduce((sum, d) => sum + d.new_users, 0);
  // "+N in 30 days" counts only accounts that still exist (the server's
  // NewUsers30); the history's signup total is the fallback for an older
  // server. Deleted accounts are out of the total, so their count sits beside
  // it to explain a drop.
  const accountsDelta = (() => {
    const fresh = counts?.NewUsers30 ?? (activity ? newUsers30 : undefined);
    const parts: string[] = [];
    if (fresh !== undefined) parts.push(`+${formatQuantity(String(fresh))} in 30 days`);
    if (counts?.DeletedUsers) parts.push(`${formatQuantity(String(counts.DeletedUsers))} deleted`);
    return parts.length ? parts.join(" · ") : undefined;
  })();
  const messages30 = days.reduce((sum, d) => sum + d.messages, 0);
  const messagesToday = days.length ? days[days.length - 1].messages : undefined;
  const today = days.length ? days[days.length - 1] : undefined;
  const yesterday = days.length > 1 ? days[days.length - 2] : undefined;

  // The selected range, grouped by week or month when there are too many
  // days for one bar each.
  const statsHistory = range === "30" ? activity : rangeHistory;
  const historyDays = statsHistory?.days ?? [];
  const { unit, buckets } = useMemo(() => bucketize(historyDays), [historyDays]);
  const notesByDay = useMemo(() => groupNotes(notes), [notes]);
  const notesByBucket = useMemo(() => groupNotes(notes, (n) => bucketKey(n.day, unit)), [notes, unit]);
  // The marker's native title: the notes, each with its day when the bar is a week or month.
  const bucketNote = useCallback(
    (key: string) => {
      const list = notesByBucket.get(key);
      if (!list) return undefined;
      return list.map((n) => (unit === "day" ? n.text : `${longDay(n.day)}: ${n.text}`)).join("\n");
    },
    [notesByBucket, unit]
  );
  const activityData = useMemo(
    () => buckets.map((b) => ({ key: b.key, label: b.label, bar: b.messages, line: b.newUsers, note: bucketNote(b.key) })),
    [buckets, bucketNote]
  );
  const onlineData = useMemo(
    () => buckets.map((b) => ({ key: b.key, label: b.label, bar: b.peak ?? 0, line: b.active, note: bucketNote(b.key) })),
    [buckets, bucketNote]
  );
  const tooltipNotes = (key: string) =>
    (notesByBucket.get(key) ?? []).map((n) => (
      <span key={n.id} className="tooltip-note">
        {unit === "day" ? n.text : `${longDay(n.day)}: ${n.text}`}
      </span>
    ));
  const per = unit === "day" ? "per day" : unit === "week" ? "per week" : "per month";
  const rangeLabel = RANGES.find((r) => r.key === range)?.label ?? "";
  const tracked = historyDays.find((d) => d.peak_online !== null)?.date;
  const onlinePoints = useMemo(() => (online?.points ?? []).map((p) => ({ t: p.t, v: p.online })), [online]);

  const memPct = host?.Ready && host.MemTotalBytes > 0 ? (host.MemUsedBytes / host.MemTotalBytes) * 100 : 0;
  const diskUsedPct =
    host?.Ready && host.DiskReady && host.DiskTotalBytes > 0 ? ((host.DiskTotalBytes - host.DiskFreeBytes) / host.DiskTotalBytes) * 100 : 0;
  const pending = (counts?.PendingReports ?? 0) + (counts?.PendingVerifications ?? 0);
  // "Active today" has one meaning on this page: accounts that used the server
  // since 00:00 UTC (the statistics collector's day, also the daily table's
  // "Active" and the Online chart's line). Only a server without that
  // history falls back to the rolling 24 hours, and then says so.
  const activeTodayTracked = today?.active_users != null;
  const activeTodayValue = activeTodayTracked ? today?.active_users ?? undefined : activity?.active_day;

  return (
    <PageFrame title={"Overview"} actions={<RefreshButton onClick={refreshAll} busy={refreshing} />}>
    <div className="overview">
      {error && <Alert>{error}</Alert>}

      {canServer && commitsBehind > 0 && (
        <section className="update-banner" role="status">
          <span className="update-banner-icon"><ArrowDownToLine /></span>
          <div className="update-banner-text">
            <strong>{`${commitsBehind} new commit${commitsBehind === 1 ? "" : "s"} for this server`}</strong>
            <span>{"Update pulls them, rebuilds and restarts the server."}</span>
          </div>
          <ActionButton
            tier="destructive"
            icon={<ArrowDownToLine />}
            label={`Update (${commitsBehind})`}
            confirmLabel={"Update and restart"}
            target={{ name: "This server", detail: `${commitsBehind} new commit${commitsBehind === 1 ? "" : "s"}` }}
            consequence={"Pulls the new commits, rebuilds and restarts the server. Every client is disconnected while it restarts, usually for a minute or two, and reconnects on its own."}
            path="/api/actions/update-server"
            payload={() => ({})}
            onDone={() => void restartWatcher.watch()}
          />
        </section>
      )}

      {update?.available && (
        <section className="update-banner" role="status">
          <span className="update-banner-icon"><ArrowUpFromLine /></span>
          <div className="update-banner-text">
            <strong>{`Server update available${update.latest ? `: ${update.latest}` : ""}`}</strong>
            <span>{version ? `This server runs ${version}.` : "A newer release is out."}</span>
          </div>
          {update.url && (
            <a className="btn" href={update.url} target="_blank" rel="noopener noreferrer">{"What's new"}</a>
          )}
          {canServer && (
            <button className="btn primary" type="button" onClick={() => navigate("/server-settings?tab=services")}>
              {"Update now"}
            </button>
          )}
        </section>
      )}

      <div className="overview-kpis">
        <Kpi
          label="Accounts"
          value={num(counts?.Users)}
          loading={!counts}
          delta={accountsDelta}
          onClick={() => navigate("/accounts")}
          chart={<Sparkline values={days.map((d) => d.new_users)} label="New accounts per day" />}
        />
        <Kpi
          label={activeTodayTracked || !activity ? "Active today" : "Active in the last 24 hours"}
          title={
            activeTodayTracked || !activity
              ? "Accounts that used the server since 00:00 UTC. Bots and system accounts are not counted."
              : "Accounts seen in the last 24 hours. Bots and system accounts are not counted."
          }
          value={num(activeTodayValue)}
          loading={!activity}
          delta={activity ? `${formatQuantity(String(activity.active_week))} in the last 7 days · ${formatQuantity(String(activity.active_month))} in 30 days` : undefined}
        />
        <Kpi
          label="Messages today"
          value={num(messagesToday)}
          loading={!activity}
          delta={activity ? `${formatQuantity(String(messages30))} in 30 days` : undefined}
          chart={<Sparkline values={days.map((d) => d.messages)} label="Messages per day" />}
        />
        <Kpi
          label="Online now"
          value={num(counts?.OnlineUsers)}
          loading={!counts}
          tone="good"
          delta={
            today?.peak_online != null
              ? `peak today ${num(today.peak_online)} at ${utcTime(today.peak_online_at)} UTC`
              : "seen in the last 5 minutes"
          }
          live
        />
      </div>

      <div className="overview-main">
        <section className="overview-card overview-activity">
          <header className="overview-card-head overview-card-head--wrap">
            <h2>{"Activity"}</h2>
            <div className="overview-range" role="tablist" aria-label={"History range"}>
              {RANGES.map((r) => (
                <button
                  key={r.key}
                  type="button"
                  role="tab"
                  aria-selected={range === r.key}
                  className={range === r.key ? "active" : ""}
                  onClick={() => setRange(r.key)}
                >
                  {r.label}
                </button>
              ))}
            </div>
            <span className="overview-card-hint">{`${rangeLabel}, ${per}, UTC`}</span>
          </header>
          {statsHistory ? (
            <BarLineChart
              data={activityData}
              barName="Messages"
              lineName="New accounts"
              tooltip={(_, i) => {
                const b = buckets[i];
                return (
                  <>
                    <strong>{b.title}</strong>
                    <span><i className="dot dot--bar" />{num(b.messages)} {"messages"}</span>
                    <span className="tooltip-sub">{`${num(b.private)} private · ${num(b.group)} in groups · ${num(b.posts)} posts`}</span>
                    <span><i className="dot dot--line" />{num(b.newUsers)} {"new accounts"}</span>
                    {b.newGroups + b.newChannels + b.newBots > 0 && (
                      <span className="tooltip-sub">{`${num(b.newGroups)} groups · ${num(b.newChannels)} channels · ${num(b.newBots)} bots created`}</span>
                    )}
                    {tooltipNotes(b.key)}
                  </>
                );
              }}
            />
          ) : (
            <div className="overview-chart-placeholder"><span className="skeleton" /></div>
          )}
        </section>

        <div className="overview-side">
          {(canModeration || canVerification || canServer) && (
          <section className="overview-card overview-attention">
            <header className="overview-card-head">
              <h2>{"Needs attention"}</h2>
              {counts && pending === 0 && <span className="overview-card-hint">{"No reports or requests waiting"}</span>}
            </header>
            {/* Server setup problems (test-code sign-in, no mail transport,
                payments off while Premium is on sale), above the queues. */}
            {canServer && <NeedsAttention navigate={navigate} />}
            <div className="attention-list">
              {canModeration && (
                <AttentionRow
                  icon={<ShieldExclamation />}
                  label="Reports"
                  count={counts?.PendingReports}
                  onOpen={() => navigate("/moderation")}
                />
              )}
              {canVerification && (
                <AttentionRow
                  icon={<SealCheck />}
                  label="Verification requests"
                  count={counts?.PendingVerifications}
                  onOpen={() => navigate("/verification")}
                />
              )}
            </div>
          </section>
          )}

          {(canBroadcast || canBots || canServer) && (
          <section className="overview-card">
            <header className="overview-card-head">
              <h2>{"Quick actions"}</h2>
            </header>
            <div className="quick-actions">
              {canBroadcast && <QuickAction icon={<Megaphone />} label="Send a broadcast" onClick={() => navigate("/broadcasts")} />}
              {canBots && <QuickAction icon={<FaceRobot />} label="Create a bot" onClick={() => navigate("/bots")} />}
              {canServer && <QuickAction icon={<Link />} label="Share this server" onClick={() => setShareOpen(true)} />}
              {canServer && <QuickAction icon={<Gear />} label="Server settings" onClick={() => navigate("/server-settings")} />}
            </div>
          </section>
          )}
        </div>
      </div>

      <div className="overview-main">
        <section className="overview-card overview-activity">
          <header className="overview-card-head overview-card-head--wrap">
            <h2>{"Online"}</h2>
            <span className="overview-card-hint">
              {statsHistory?.history === false
                ? "Starts with the next server update"
                : tracked
                  ? `${rangeLabel}, ${per}, UTC · tracked since ${longDay(tracked)}`
                  : `${rangeLabel}, ${per}, UTC`}
            </span>
          </header>
          {statsHistory ? (
            <BarLineChart
              data={onlineData}
              barName={unit === "day" ? "Peak online" : "Highest peak online"}
              lineName={unit === "day" ? "Active accounts" : "Active accounts, daily average"}
              tooltip={(_, i) => {
                const b = buckets[i];
                return (
                  <>
                    <strong>{b.title}</strong>
                    <span>
                      <i className="dot dot--bar" />
                      {b.peak === null
                        ? "peak online not tracked yet"
                        : `${num(b.peak)} peak online${b.peakAt ? ` at ${utcTime(b.peakAt)} UTC` : ""}${unit !== "day" && b.peakDate ? `, ${longDay(b.peakDate)}` : ""}`}
                    </span>
                    <span>
                      <i className="dot dot--line" />
                      {b.active === null ? "active accounts not tracked yet" : `${num(b.active)} active accounts${unit === "day" ? "" : " a day"}`}
                    </span>
                    {b.calls !== null && (
                      <span className="tooltip-sub">{`${num(b.calls)} calls, ${num(b.answered ?? 0)} answered`}</span>
                    )}
                    {tooltipNotes(b.key)}
                  </>
                );
              }}
            />
          ) : (
            <div className="overview-chart-placeholder"><span className="skeleton" /></div>
          )}
        </section>

        <section className="overview-card">
          <header className="overview-card-head">
            <h2>{"Last 24 hours"}</h2>
            <span className="overview-card-hint">{"Online, UTC"}</span>
          </header>
          <TimeAreaChart
            points={onlinePoints}
            label="Accounts online over the last 24 hours"
            empty={online ? "Collecting samples: the curve appears within minutes." : "Loading…"}
            tooltip={(p) => (
              <>
                <strong>{`${utcTime(new Date(p.t * 1000).toISOString())} UTC`}</strong>
                <span>{`${num(p.v)} online`}</span>
              </>
            )}
          />
          <div className="stat-list">
            <StatRow
              label="Peak today"
              value={today?.peak_online != null ? num(today.peak_online) : "—"}
              note={today?.peak_online_at ? `at ${utcTime(today.peak_online_at)}` : undefined}
            />
            <StatRow
              label="Peak yesterday"
              value={yesterday?.peak_online != null ? num(yesterday.peak_online) : "—"}
              note={yesterday?.peak_online_at ? `at ${utcTime(yesterday.peak_online_at)}` : undefined}
            />
            <StatRow
              label="Record"
              value={activity?.peak_online_all_time != null ? num(activity.peak_online_all_time) : "—"}
              note={activity?.peak_online_all_time_day ? longDay(activity.peak_online_all_time_day) : undefined}
            />
            <StatRow
              label="Active today"
              value={today?.active_users != null ? num(today.active_users) : "—"}
              note="since 00:00 UTC"
            />
            <StatRow
              label="Apps today"
              value={today?.apps ? `${num(appUsers(today, "android") ?? 0)} · ${num(appUsers(today, "ios") ?? 0)} · ${num(appUsers(today, "desktop") ?? 0)} · ${num(appUsers(today, "web") ?? 0)}` : "—"}
              note="Android · iOS · Desktop · Web"
            />
            <StatRow
              label="Calls today"
              value={today?.calls != null ? num(today.calls) : "—"}
              note={today?.calls != null ? `${num(today.calls_answered ?? 0)} answered` : undefined}
            />
          </div>
        </section>
      </div>

      <div className="overview-health">
        <section className="overview-card">
          <header className="overview-card-head">
            <h2><Cpu /> {"CPU"}</h2>
            <span className="overview-value">{host?.Ready ? `${host.CPUPercent.toFixed(0)}%` : "—"}</span>
          </header>
          <Sparkline values={history.map((s) => s.cpu)} max={100} height={56} label="CPU load, last 15 minutes" />
          <span className="overview-card-hint">{"Last 15 minutes"}</span>
        </section>
        <section className="overview-card">
          <header className="overview-card-head">
            <h2>{"Memory"}</h2>
            <span className="overview-value">
              {host?.Ready ? `${formatBytes(String(host.MemUsedBytes))} / ${formatBytes(String(host.MemTotalBytes))}` : "—"}
            </span>
          </header>
          <Sparkline
            values={history.map((s) => s.mem)}
            max={host?.MemTotalBytes || undefined}
            height={56}
            tone={memPct >= 90 ? "warn" : "brand"}
            label="Memory used, last 15 minutes"
          />
          <span className="overview-card-hint">{host?.Ready ? `${memPct.toFixed(0)}% used` : "Waiting for the first sample"}</span>
        </section>
        <section className="overview-card">
          <header className="overview-card-head">
            <h2><HardDrive /> {"Disk"}</h2>
            <span className="overview-value">
              {host?.Ready && host.DiskReady ? `${formatBytes(String(host.DiskFreeBytes))} free` : "—"}
            </span>
          </header>
          <Meter percent={diskUsedPct} />
          <span className="overview-card-hint">
            {host?.Ready && host.DiskReady ? `${diskUsedPct.toFixed(0)}% of ${formatBytes(String(host.DiskTotalBytes))} used` : "No reading yet"}
          </span>
        </section>
        <section
          className="overview-card clickable"
          onClick={() => navigate("/storage")}
          title={"Users' files on disk, each stored file counted once. Built-in stickers, emoji, GIFs and wallpapers are not included; Storage shows them separately."}
        >
          <header className="overview-card-head">
            <h2><Database /> {"Media on disk"}</h2>
            <span className="overview-value">{storage ? formatBytes(storage.PhysicalBytes) : "—"}</span>
          </header>
          <div className="inventory">
            <InventoryItem label="Photos" value={storage ? formatQuantity(storage.PhotoCount) : ""} />
            <InventoryItem label="Files" value={storage ? formatQuantity(storage.DocumentCount) : ""} />
            <InventoryItem label="Backend" value={storage?.BackendKind ?? ""} />
          </div>
          <span
            className="overview-card-hint"
            title={data?.storage_as_of ? formatDateValue(new Date(data.storage_as_of)) : undefined}
          >
            {data?.storage_as_of
              ? `Users' files, without built-in content · updated ${formatRelative(data.storage_as_of)}`
              : storage ? "Users' files, without built-in content" : "Counting stored media…"}
          </span>
        </section>
      </div>

      <section className="overview-card">
        <header className="overview-card-head">
          <h2>{"On this server"}</h2>
        </header>
        <div className="inventory inventory--wide">
          <InventoryItem label="Bots" value={num(counts?.Bots)} onClick={() => navigate("/bots")} />
          <InventoryItem label="Channels" value={num(counts?.BroadcastChannels)} onClick={() => navigate("/channels")} />
          <InventoryItem label="Groups" value={num(counts?.Supergroups)} onClick={() => navigate("/channels")} />
          <InventoryItem label="Sticker packs" value={num(counts?.StickerSets)} onClick={() => navigate("/stickers")} />
          <InventoryItem label="Emoji packs" value={num(counts?.EmojiSets)} onClick={() => navigate("/emoji")} />
          <InventoryItem label="GIFs" value={num(counts?.Gifs)} onClick={() => navigate("/gif-catalog")} />
        </div>
      </section>

      {historyDays.length > 0 && (
        <section className="overview-daily-section" aria-labelledby="overview-daily-title">
          <header className="overview-daily-head">
            <h2 id="overview-daily-title">{"Day by day"}</h2>
            <span className="overview-card-hint">{`${rangeLabel}, UTC`}</span>
            <div className="overview-daily-tools">
              {canNotes && (
                <button className="btn icon-text" type="button" onClick={() => setNoteDay(historyDays[historyDays.length - 1].date)}>
                  <Plus /> {"Add note"}
                </button>
              )}
              <ColumnPicker selected={dailyColumns} onToggle={toggleColumn} />
              <button className="btn icon-text" type="button" onClick={() => downloadDailyCsv(historyDays, range, notesByDay)}>
                <ArrowDownToLine /> {"CSV"}
              </button>
            </div>
          </header>
          {notesError && <Alert>{notesError}</Alert>}
          <div className="table-wrap overview-daily">
            <table className="data-table">
              <thead>
                <tr>
                  <th>{"Day"}</th>
                  <th>{"Notes"}</th>
                  {DAILY_COLUMNS.filter((c) => dailyColumns.includes(c.key)).map((c) => (
                    <th key={c.key} className="num" title={c.title}>{c.label}</th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {[...historyDays].reverse().map((d) => (
                  <tr key={d.date}>
                    <td>{longDay(d.date)}</td>
                    <td className="day-notes">
                      <div className="day-notes-list">
                        {(notesByDay.get(d.date) ?? []).map((n) => (
                          <span
                            key={n.id}
                            className={openNotes.has(n.id) ? "day-note open" : "day-note"}
                            title={`${n.text}\n\n${n.created_by ? `${n.created_by}, ` : ""}${n.created_at.slice(0, 16).replace("T", " ")} UTC`}
                          >
                            <button
                              className="day-note-text"
                              type="button"
                              aria-expanded={openNotes.has(n.id)}
                              onClick={() => toggleNote(n.id)}
                            >
                              {n.text}
                            </button>
                            {canNotes && (
                              <button className="day-note-delete" type="button" aria-label={"Delete note"} title={"Delete note"} onClick={() => setNoteToDelete(n)}>
                                <Xmark />
                              </button>
                            )}
                          </span>
                        ))}
                        {canNotes && (
                          <button className="day-note-add" type="button" aria-label={`Add a note to ${longDay(d.date)}`} title={"Add note"} onClick={() => setNoteDay(d.date)}>
                            <Plus />
                          </button>
                        )}
                      </div>
                    </td>
                    {DAILY_COLUMNS.filter((c) => dailyColumns.includes(c.key)).map((c) => (
                      <DailyCell key={c.key} column={c.key} day={d} />
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="overview-daily-note">
            {"— means the figure was not tracked that day (the statistics collector started later); 0 means it was counted and there were none."}
          </p>
        </section>
      )}

      {shareOpen && <AddServerLinkModal onClose={() => setShareOpen(false)} />}
      {noteDay !== null && (
        <DayNoteModal
          initialDay={noteDay}
          onClose={() => setNoteDay(null)}
          onSaved={() => {
            setNoteDay(null);
            void loadNotes();
          }}
        />
      )}
      {restartWatcher.waiting && <RestartOverlay timedOut={false} onDismiss={restartWatcher.dismiss} logLines={restartWatcher.logLines} />}
      {restartWatcher.timedOut && <RestartOverlay timedOut={true} onDismiss={restartWatcher.dismiss} logLines={restartWatcher.logLines} />}
      {noteToDelete && (
        <DeleteNoteModal
          note={noteToDelete}
          onClose={() => setNoteToDelete(null)}
          onDeleted={() => {
            setNoteToDelete(null);
            void loadNotes();
          }}
        />
      )}
    </div>
    </PageFrame>
  );
}

// DailyCell draws one figure of the day-by-day table. A figure the collector
// did not track that day is "—"; a tracked zero is 0.
function DailyCell({ column, day: d }: { column: DailyColumnKey; day: DayActivity }) {
  const tracked = (v: number | null | undefined) => (v != null ? num(v) : "—");
  switch (column) {
    case "peak":
      return (
        <td className="num" title={d.peak_online_at ? `at ${utcTime(d.peak_online_at)} UTC` : undefined}>
          {tracked(d.peak_online)}
        </td>
      );
    case "active":
      return <td className="num">{tracked(d.active_users)}</td>;
    case "android":
    case "ios":
    case "desktop":
    case "web":
      return (
        <td className="num" title={appBreakdown(d, column)}>
          {tracked(appUsers(d, column))}
        </td>
      );
    case "newAccounts":
      return <td className="num">{num(d.new_users)}</td>;
    case "messages":
      return <td className="num"><strong>{num(d.messages)}</strong></td>;
    case "private":
      return <td className="num">{num(d.private_messages)}</td>;
    case "groups":
      return <td className="num">{num(d.group_messages)}</td>;
    case "posts":
      return <td className="num">{num(d.channel_posts)}</td>;
    case "newGroups":
      return <td className="num">{num(d.new_groups)}</td>;
    case "newChannels":
      return <td className="num">{num(d.new_channels)}</td>;
    case "newBots":
      return <td className="num">{num(d.new_bots)}</td>;
    case "calls":
      return (
        <td className="num" title={d.calls != null ? `${d.calls_answered ?? 0} answered` : undefined}>
          {tracked(d.calls)}
        </td>
      );
    case "newPhotos":
      return <td className="num">{num(d.photos)}</td>;
    case "newFiles":
      return <td className="num">{num(d.documents)}</td>;
    case "newMedia":
      return <td className="num">{formatBytes(String(d.media_bytes))}</td>;
  }
}

// ColumnPicker chooses which figures the day-by-day table shows.
function ColumnPicker({ selected, onToggle }: { selected: DailyColumnKey[]; onToggle: (key: DailyColumnKey) => void }) {
  const ref = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    function onDown(event: MouseEvent) {
      const el = ref.current;
      if (el?.open && !el.contains(event.target as Node)) el.open = false;
    }
    function onKey(event: KeyboardEvent) {
      const el = ref.current;
      if (event.key === "Escape" && el?.open) {
        el.open = false;
        el.querySelector("summary")?.focus();
      }
    }
    document.addEventListener("mousedown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, []);
  return (
    <details className="column-picker" ref={ref}>
      <summary className="btn icon-text">
        <Sliders /> {"Columns"}
      </summary>
      <fieldset className="column-picker-list">
        <legend>{"Show columns"}</legend>
        {DAILY_COLUMNS.map((c) => (
          <label key={c.key} title={c.title}>
            <input type="checkbox" checked={selected.includes(c.key)} onChange={() => onToggle(c.key)} />
            <span>{c.label}</span>
          </label>
        ))}
      </fieldset>
    </details>
  );
}

// DeleteNoteModal confirms removing one day note. No reason is asked: the
// note is trivial and the server still records who deleted it.
function DeleteNoteModal({ note, onClose, onDeleted }: { note: StatsNote; onClose: () => void; onDeleted: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function remove() {
    setBusy(true);
    setError("");
    try {
      await api.deleteStatsNote(note.id);
      onDeleted();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  }
  return (
    <Modal label={"Delete day note"} onClose={onClose} dismissible={!busy} className="command-modal confirm-modal">
      <ModalHead title={"Delete day note"} onClose={onClose} disabled={busy} sub={longDay(note.day)} />
      <div className="command-body">
        <blockquote className="day-note-quote">{note.text}</blockquote>
        <p className="confirm-consequence">{"The note disappears from the charts, the table and the CSV. It cannot be restored."}</p>
        {error && <Alert>{error}</Alert>}
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} disabled={busy} data-autofocus>
          {"Cancel"}
        </button>
        <button className="btn danger" type="button" onClick={() => void remove()} disabled={busy}>
          {busy ? "Deleting…" : "Delete note"}
        </button>
      </div>
    </Modal>
  );
}

const NOTE_LIMIT = 500;

// DayNoteModal adds one note to one UTC day. A single confirmed step rather
// than the reason/dry-run flow: the note is its own reason, and the server
// still records the command in the audit log.
function DayNoteModal({ initialDay, onClose, onSaved }: { initialDay: string; onClose: () => void; onSaved: () => void }) {
  const today = new Date().toISOString().slice(0, 10);
  const [day, setDay] = useState(initialDay);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const length = [...text.trim()].length;

  async function save() {
    if (!day || length === 0) return;
    setBusy(true);
    setError("");
    try {
      await api.addStatsNote(day, text);
      onSaved();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal label={"Add a day note"} onClose={onClose} dismissible={!busy} className="narrow command-modal">
        <ModalHead title={"Add a day note"} onClose={onClose} disabled={busy} />
        <form
          className="command-body"
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <label className="form-field">
            <span>{"Day (UTC)"}</span>
            <input type="date" value={day} max={today} required onChange={(event) => setDay(event.target.value)} />
          </label>
          <label className="form-field">
            <span>{"Note"}</span>
            <textarea
              value={text}
              rows={3}
              maxLength={NOTE_LIMIT}
              data-autofocus
              placeholder={"e.g. User count corrected after abuse cleanup"}
              onChange={(event) => setText(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
                  event.preventDefault();
                  void save();
                }
              }}
            />
            <small className="day-note-count">{`${length} / ${NOTE_LIMIT}`}</small>
          </label>
          <p className="overview-card-hint">{"Shown on the Activity and Online charts, in the day-by-day table and in the CSV. Recorded in the audit log."}</p>
          {error && <Alert>{error}</Alert>}
        </form>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose} disabled={busy}>{"Cancel"}</button>
          <button className="btn primary" type="button" onClick={() => void save()} disabled={busy || !day || length === 0 || day > today}>
            {busy ? "Saving…" : "Add note"}
          </button>
        </div>
    </Modal>
  );
}

function Kpi({
  label,
  title,
  value,
  delta,
  chart,
  loading,
  tone,
  live,
  onClick
}: {
  label: string;
  title?: string;
  value: string;
  delta?: string;
  chart?: ReactNode;
  loading: boolean;
  tone?: "good";
  live?: boolean;
  onClick?: () => void;
}) {
  return (
    <section className={`overview-card kpi${onClick ? " clickable" : ""}`} onClick={onClick} title={title}>
      <span className="kpi-label">
        {live && <i className="live-dot" aria-hidden="true" />}
        {label}
      </span>
      <strong className={`kpi-value${tone ? ` ${tone}` : ""}`}>
        {loading ? <span className="skeleton skeleton-value" aria-label="Loading" /> : value}
      </strong>
      <span className="kpi-delta">{delta ?? " "}</span>
      {chart && <div className="kpi-chart">{chart}</div>}
    </section>
  );
}

function AttentionRow({ icon, label, count, onOpen }: { icon: ReactNode; label: string; count?: number; onOpen: () => void }) {
  const waiting = (count ?? 0) > 0;
  return (
    <button type="button" className={`attention-row${waiting ? " waiting" : ""}`} onClick={onOpen}>
      <span className="attention-icon">{icon}</span>
      <span className="attention-label">{label}</span>
      <span className="attention-count">{count === undefined ? "" : formatQuantity(String(count))}</span>
      <ChevronRight />
    </button>
  );
}

function QuickAction({ icon, label, onClick }: { icon: ReactNode; label: string; onClick: () => void }) {
  return (
    <button type="button" className="quick-action" onClick={onClick}>
      <span className="quick-action-icon">{icon}</span>
      <span>{label}</span>
      <ArrowRight className="quick-action-arrow" />
    </button>
  );
}

function StatRow({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="stat-row">
      <span className="stat-row-label">{label}</span>
      <span className="stat-row-value">
        <strong>{value}</strong>
        {note && <small>{note}</small>}
      </span>
    </div>
  );
}

function InventoryItem({ label, value, onClick }: { label: string; value: string; onClick?: () => void }) {
  const body = (
    <>
      <span>{label}</span>
      <strong>{value || "—"}</strong>
    </>
  );
  return onClick ? (
    <button type="button" className="inventory-item clickable" onClick={onClick}>{body}</button>
  ) : (
    <div className="inventory-item">{body}</div>
  );
}
