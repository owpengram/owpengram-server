import { ArrowsRotateRight, Person } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { formatDate, formatRelative } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { EvasionCaseGroup, ModerationCaseRow } from "../types";

// Linked-account networks are labelled A, B, C... in the order the server
// returns them; the colour class cycles through six tints.
type CaseNetwork = { label: string; tone: number; cases: number; accounts: number };

function networkLabel(index: number): string {
  let label = "";
  let n = index;
  do {
    label = String.fromCharCode(65 + (n % 26)) + label;
    n = Math.floor(n / 26) - 1;
  } while (n >= 0);
  return label;
}

function caseNetworks(groups: EvasionCaseGroup[]): Map<string, CaseNetwork> {
  const out = new Map<string, CaseNetwork>();
  let index = 0;
  for (const group of groups) {
    // A network matters here only when it ties two or more cases together.
    if ((group.case_ids?.length ?? 0) < 2) continue;
    const network = { label: networkLabel(index), tone: index % 6, cases: group.case_ids.length, accounts: group.user_ids?.length ?? 0 };
    for (const id of group.case_ids) out.set(id, network);
    index++;
  }
  return out;
}

const defaultStatuses = "open,in_review,action_pending,action_failed,appeal_review";
const allStatuses = "open,in_review,action_pending,action_failed,resolved,dismissed,appeal_review";
// One status view at a time; the server filters by it.
const statusViews = [
  { value: defaultStatuses, label: "Active queue" },
  { value: "action_pending,action_failed", label: "Needs action" },
  { value: "appeal_review", label: "Appeals" },
  { value: "resolved,dismissed", label: "Closed" },
  { value: allStatuses, label: "All" }
];

export function ModerationCasesPage({ navigate }: { navigate: Navigate }) {
  const [statuses, setStatuses] = useState(defaultStatuses);
  const [assignedTo, setAssignedTo] = useState("");
  const reviewer = useDebounced(assignedTo.trim());
  const [rows, setRows] = useState<ModerationCaseRow[]>([]);
  const [networks, setNetworks] = useState<Map<string, CaseNetwork>>(new Map());
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function load() {
    setBusy(true);
    setError("");
    try {
      const params = new URLSearchParams({ statuses, limit: "100" });
      if (reviewer) params.set("assigned_to", reviewer);
      // Linked-account grouping is a hint on top of the queue: a server
      // without ban-evasion support (or a failed read) just shows no groups.
      const [cases, groups] = await Promise.all([
        api.moderationCases(params),
        api.evasionCaseGroups().catch(() => ({ groups: [] as EvasionCaseGroup[] }))
      ]);
      setRows(cases.cases);
      setNetworks(caseNetworks(groups.groups ?? []));
      setLoaded(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [statuses, reviewer]);

  const pendingActions = rows.filter((row) => row.Status === "action_pending" || row.Status === "action_failed").length;
  const critical = rows.filter((row) => row.Severity === 4).length;
  const linkedCases = rows.filter((row) => networks.has(String(row.ID))).length;

  const columns: Column<ModerationCaseRow>[] = [
    { key: "id", label: "Case", className: "mono", sortValue: (row) => row.ID, firstDir: "desc", render: (row) => `#${row.ID}` },
    {
      key: "target",
      label: "Target",
      sortValue: (row) => moderationTargetLabel(row.Target.Type, row.Target.ID),
      render: (row) => moderationTargetLabel(row.Target.Type, row.Target.ID)
    },
    {
      key: "network",
      label: "Linked",
      sortValue: (row) => networks.get(String(row.ID))?.label ?? "",
      render: (row) => {
        const network = networks.get(String(row.ID));
        if (!network) return null;
        return (
          <span
            className={`evasion-network tone-${network.tone}`}
            title={`Network ${network.label}: ${network.cases} open cases against ${network.accounts} linked accounts`}
          >
            {`Network ${network.label}`}
          </span>
        );
      }
    },
    { key: "status", label: "Status", sortValue: (row) => row.Status, render: (row) => <CaseStatus status={row.Status} /> },
    { key: "severity", label: "Severity", firstDir: "desc", sortValue: (row) => row.Severity, render: (row) => <CaseSeverity value={row.Severity} /> },
    {
      key: "reports",
      label: "Reports",
      align: "right",
      firstDir: "desc",
      sortValue: (row) => row.ReportCount,
      render: (row) => (
        <span title={`${row.DistinctReporterCount} distinct reporters`}>
          {row.ReportCount}
          <span className="muted-cell"> / {row.DistinctReporterCount}</span>
        </span>
      )
    },
    { key: "reviewer", label: "Reviewer", sortValue: (row) => row.AssignedTo, render: (row) => row.AssignedTo || <span className="muted-cell">—</span> },
    {
      key: "latest",
      label: "Latest report",
      firstDir: "desc",
      sortValue: (row) => new Date(row.LastReportAt).getTime() || 0,
      render: (row) => <span title={formatDate(row.LastReportAt)}>{formatRelative(row.LastReportAt)}</span>
    }
  ];

  return (
    <PageFrame
      title={"Reports"}
      actions={
        <button className="icon-btn" type="button" aria-label={"Refresh"} title={"Refresh"} onClick={() => void load()} disabled={busy}>
          <ArrowsRotateRight className={busy ? "spin" : undefined} />
        </button>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"In this view"} value={String(rows.length)} loading={!loaded} />
        <Metric label={"Critical"} value={String(critical)} tone={critical ? "danger" : "neutral"} loading={!loaded} />
        <Metric label={"Needs action"} value={String(pendingActions)} tone={pendingActions ? "warn" : "good"} loading={!loaded} />
        {linkedCases > 0 && <Metric label={"From linked accounts"} value={String(linkedCases)} tone="warn" />}
      </div>
      {linkedCases > 0 && (
        <p className="about-text">
          {"Cases marked with the same network are against accounts the ban-evasion engine links together, likely one person. Sort by Linked to see them side by side."}
        </p>
      )}
      <div className="list-controls">
        {statusViews.map((view) => (
          <FilterChip key={view.value} label={view.label} active={statuses === view.value} onToggle={() => setStatuses(view.value)} />
        ))}
        <span className="list-controls-spacer" />
        <label className="searchbox" style={{ maxWidth: 240 }}>
          <Person />
          <input value={assignedTo} onChange={(event) => setAssignedTo(event.target.value)} placeholder={"Reviewer"} aria-label={"Filter by reviewer"} />
        </label>
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => navigate(`/moderation/${row.ID}`)}
        defaultSort={{ key: "severity", dir: "desc" }}
        loading={busy && !loaded}
        empty={"No cases in this view."}
      />
    </PageFrame>
  );
}

export function CaseStatus({ status }: { status: string }) {
  const tone = status === "resolved" || status === "dismissed"
    ? "good"
    : status === "action_failed"
      ? "danger"
      : status === "action_pending"
        ? "warn"
        : "neutral";
  return <Badge tone={tone}>{moderationEnumLabel("status", status)}</Badge>;
}

const severityLabels: Record<string, string> = {
  low: "Low",
  medium: "Medium",
  high: "High",
  critical: "Critical"
};

export function CaseSeverity({ value }: { value: number }) {
  const keys = ["", "low", "medium", "high", "critical"];
  const key = keys[value];
  return (
    <Badge tone={value >= 4 ? "danger" : value >= 3 ? "warn" : "neutral"}>
      {key ? severityLabels[key] : value}
    </Badge>
  );
}

const moderationLabels: Record<string, Record<string, string>> = {
  status: {
    open: "Open",
    in_review: "In review",
    action_pending: "Action pending",
    action_failed: "Action failed",
    appeal_review: "Appeal review",
    resolved: "Resolved",
    dismissed: "Dismissed"
  },
  targetType: {
    channel: "Channel",
    chat: "Group",
    user: "Account"
  },
  source: {
    account_peer: "Account / peer",
    antispam_false_positive: "Anti-spam false positive",
    channel_spam: "Channel spam",
    encrypted_spam: "Encrypted-chat spam",
    ephemeral: "Ephemeral media",
    messages: "Messages",
    messages_spam: "Message spam",
    profile_photo: "Profile photo",
    reaction: "Reaction",
    sponsored: "Sponsored message",
    story: "Story"
  },
  reason: {
    child_abuse: "Child abuse",
    copyright: "Copyright",
    fake: "Fake",
    geo_irrelevant: "Location-irrelevant",
    illegal_drugs: "Illegal drugs",
    other: "Other",
    personal_details: "Personal details",
    pornography: "Pornography",
    spam: "Spam",
    violence: "Violence"
  }
};

export function moderationEnumLabel(group: string, value: string): string {
  return moderationLabels[group]?.[value] ?? value;
}

export function moderationTargetLabel(type: string, id: number): string {
  return `${moderationEnumLabel("targetType", type)} #${id}`;
}
