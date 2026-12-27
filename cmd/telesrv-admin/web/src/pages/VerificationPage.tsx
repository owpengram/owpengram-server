import { Magnifier } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, PageFrame } from "../components/ui";
import { displayUsername } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type {
  VerificationApplicationRow,
  VerificationStatus,
  VerificationTargetType
} from "../types";

type StatusFilter = "all" | VerificationStatus;
type TargetFilter = "all" | VerificationTargetType;

const statuses: VerificationStatus[] = ["draft", "submitted", "in_review", "approved", "rejected", "cancelled"];
const targetTypes: VerificationTargetType[] = ["bot", "channel", "supergroup", "user"];

export const verificationStatusLabels: Record<VerificationStatus, string> = {
  draft: "Draft",
  submitted: "Submitted",
  in_review: "In review",
  approved: "Approved",
  rejected: "Rejected",
  cancelled: "Cancelled"
};

export const verificationTargetTypeLabels: Record<VerificationTargetType, string> = {
  bot: "Bot",
  channel: "Channel",
  supergroup: "Group",
  user: "User"
};

export function VerificationPage({ navigate }: { navigate: Navigate }) {
  const [status, setStatus] = useState<StatusFilter>("all");
  const [targetType, setTargetType] = useState<TargetFilter>("all");
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim().replace(/^@/, ""));
  const [rows, setRows] = useState<VerificationApplicationRow[]>([]);
  const [counts, setCounts] = useState<Record<string, string>>({});
  const [hasMore, setHasMore] = useState(false);
  const [limit, setLimit] = useState<PageSize>(50);
  // Keyset paging: the cursor of the current page and of every page before it.
  const [cursor, setCursor] = useState("");
  const [nextCursor, setNextCursor] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function fetchPage(at: string): Promise<boolean> {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (status !== "all") params.set("status", status);
    if (targetType !== "all") params.set("target_type", targetType);
    if (query) params.set("q", query);
    if (at) params.set("before_id", at);
    try {
      const result = await api.verificationApplications(params);
      setRows(result.rows ?? []);
      setNextCursor(result.next_before_id ?? "");
      setHasMore(Boolean(result.has_more));
      setLoaded(true);
      return true;
    } catch (err) {
      setError(errorMessage(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function load() {
    setHistory([]);
    setCursor("");
    await fetchPage("");
  }

  async function loadNext() {
    if (!hasMore || !nextCursor) return;
    const at = nextCursor;
    if (await fetchPage(at)) {
      setHistory((prev) => [...prev, cursor]);
      setCursor(at);
    }
  }

  async function loadPrev() {
    if (history.length === 0) return;
    const at = history[history.length - 1];
    if (await fetchPage(at)) {
      setHistory((prev) => prev.slice(0, -1));
      setCursor(at);
    }
  }

  async function loadCounts() {
    try {
      const result = await api.verificationCounts();
      setCounts(result.counts ?? {});
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [status, targetType, query, limit]);

  useEffect(() => {
    void loadCounts();
  }, []);

  function refresh() {
    void load();
    void loadCounts();
  }

  const filtered = status !== "all" || targetType !== "all" || Boolean(query);
  function clearFilters() {
    setStatus("all");
    setTargetType("all");
    setQ("");
  }

  const columns: Column<VerificationApplicationRow>[] = [
    { key: "id", label: "ID", className: "mono", firstDir: "desc", sortValue: (row) => Number(row.ID), render: (row) => `#${row.ID}` },
    {
      key: "target",
      label: "Target",
      sortValue: (row) => targetLabel(row),
      render: (row) => (
        <span>
          <span>{targetLabel(row)}</span>
          <span className="cell-sub"> {verificationTargetTypeLabels[row.TargetType]}</span>
          {row.TargetVerified && <> <Badge tone="good">{"Already verified"}</Badge></>}
        </span>
      )
    },
    {
      key: "applicant",
      label: "Applicant",
      sortValue: (row) => displayUsername(row.ApplicantUsername) || row.ApplicantName,
      render: (row) => displayUsername(row.ApplicantUsername) || row.ApplicantName || <span className="muted-cell">—</span>
    },
    { key: "category", label: "Category", sortValue: (row) => row.Category, render: (row) => row.Category || <span className="muted-cell">—</span> },
    { key: "status", label: "Status", sortValue: (row) => row.Status, render: (row) => <VerificationStatusBadge status={row.Status} /> },
    {
      key: "submitted",
      label: "Submitted",
      firstDir: "desc",
      sortValue: (row) => new Date(row.SubmittedAt).getTime() || 0,
      render: (row) => <RelativeTime value={row.SubmittedAt} />
    },
    { key: "reviewer", label: "Reviewer", sortValue: (row) => row.ReviewerAdminID, render: (row) => row.ReviewerAdminID || <span className="muted-cell">—</span> }
  ];

  return (
    <PageFrame
      title={"Verification"}
      actions={<RefreshButton onClick={refresh} busy={busy} />}
    >
      {error && <Alert>{error}</Alert>}
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={q} onChange={(event) => setQ(event.target.value)} placeholder={"Search by ID, username or title"} aria-label={"Search applications"} />
        </label>
        <FilterChip label={"All"} active={status === "all"} onToggle={() => setStatus("all")} />
        {statuses.map((item) => (
          <FilterChip
            key={item}
            label={verificationStatusLabels[item]}
            count={Number(counts[item] ?? 0)}
            active={status === item}
            onToggle={() => setStatus(status === item ? "all" : item)}
          />
        ))}
        <select value={targetType} onChange={(event) => setTargetType(event.target.value as TargetFilter)} aria-label={"Target type"} className="verification-type-select">
          <option value="all">{"Any target"}</option>
          {targetTypes.map((item) => (
            <option key={item} value={item}>{verificationTargetTypeLabels[item]}</option>
          ))}
        </select>
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => navigate(`/verification/${row.ID}`)}
        rowHref={(row) => `/verification/${row.ID}`}
        navigate={navigate}
        sortable={false}
        loading={busy && !loaded}
        empty={
          filtered ? (
            <span className="empty-teach">
              {"No applications match these filters. "}
              <button type="button" className="link-btn" onClick={clearFilters}>{"Show all applications"}</button>
            </span>
          ) : (
            <span className="empty-teach">
              {"No applications yet. People apply in the app by messaging @verifybot: it asks which account, bot, channel or group to verify and collects the details, and the application appears here for review."}
            </span>
          )
        }
      />
      <Pager
        start={history.length * limit}
        count={rows.length}
        note={"Newest first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={hasMore}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
    </PageFrame>
  );
}

export function VerificationStatusBadge({ status }: { status: VerificationStatus }) {
  return <Badge tone={statusTone(status)}>{verificationStatusLabels[status]}</Badge>;
}

export function statusTone(status: VerificationStatus): "neutral" | "good" | "warn" | "danger" {
  if (status === "approved") return "good";
  if (status === "submitted" || status === "in_review") return "warn";
  if (status === "rejected") return "danger";
  return "neutral";
}

// submitted and in_review are the two statuses that need a reviewer; they are
// highlighted only while something actually sits in them.
export function targetLabel(row: VerificationApplicationRow): string {
  return displayUsername(row.TargetUsername) || row.TargetTitle || `#${row.TargetID}`;
}

// The panel page that owns the target peer type, so a reviewer can inspect the
// live record rather than only the submission snapshot.
export function targetHref(row: VerificationApplicationRow): string {
  if (row.TargetType === "bot") return `/bots/${row.TargetID}`;
  if (row.TargetType === "user") return `/accounts/${row.TargetID}`;
  return `/channels/${row.TargetID}`;
}
