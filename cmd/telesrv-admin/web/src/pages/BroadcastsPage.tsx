import { PaperPlane } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { CreateBroadcastModal } from "../components/CreateBroadcastModal";
import { DataTable, type Column } from "../components/DataTable";
import { CopyValue, RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Pager } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { formatDate, formatRelative } from "../lib/format";
import type { BroadcastListResponse, BroadcastRow } from "../types";

type Cursor = { beforeID: number };
const zeroCursor: Cursor = { beforeID: 0 };

export function BroadcastsPage() {
  const [data, setData] = useState<BroadcastListResponse | null>(null);
  const [history, setHistory] = useState<Cursor[]>([]);
  const [cursor, setCursor] = useState<Cursor>(zeroCursor);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [openRow, setOpenRow] = useState<BroadcastRow | null>(null);

  async function fetchPage(at: Cursor) {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: "50" });
    if (at.beforeID) {
      params.set("before_id", String(at.beforeID));
    }
    try {
      const result = await api.broadcasts(params);
      setData(result);
      return result;
    } catch (err) {
      setError(errorMessage(err));
      return null;
    } finally {
      setBusy(false);
    }
  }

  async function loadFresh() {
    setHistory([]);
    setCursor(zeroCursor);
    await fetchPage(zeroCursor);
  }

  async function loadNext() {
    if (!data?.has_more) return;
    const at = { beforeID: data.next_before_id };
    const result = await fetchPage(at);
    if (result) {
      setHistory((prev) => [...prev, cursor]);
      setCursor(at);
    }
  }

  async function loadPrev() {
    if (history.length === 0) return;
    const at = history[history.length - 1];
    const result = await fetchPage(at);
    if (result) {
      setHistory((prev) => prev.slice(0, -1));
      setCursor(at);
    }
  }

  useEffect(() => {
    void loadFresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const rows = data?.rows ?? [];
  const inFlight = rows.filter((row) => !isDone(row)).length;
  const summary = data?.summary;

  // Paged by the server, newest first; the headers do not sort.
  const columns: Column<BroadcastRow>[] = [
    {
      key: "message",
      label: "Message",
      className: "truncate",
      // A button, so the details open from the keyboard too.
      render: (row) => (
        <button type="button" className="link-btn broadcast-open" onClick={() => setOpenRow(row)}>
          {row.Message}
        </button>
      )
    },
    {
      key: "target",
      label: "Audience",
      render: (row) => (row.TargetMode === "all" ? "All users" : "Selected")
    },
    {
      key: "progress",
      label: "Delivered",
      render: (row) => {
        const done = isDone(row);
        const pct = row.TargetCount > 0 ? Math.round((row.SentCount / row.TargetCount) * 100) : 0;
        return (
          <span className="cell-identity">
            <span className="mono">{`${row.SentCount.toLocaleString("en-US")} / ${row.TargetCount.toLocaleString("en-US")}`}</span>
            <span className="cell-bar" aria-hidden="true"><i style={{ width: `${pct}%` }} /></span>
            {!done && <Badge tone="warn">{"Sending"}</Badge>}
          </span>
        );
      }
    },
    {
      key: "failed",
      label: "Failed",
      align: "right",
      render: (row) => (row.FailedCount > 0 ? <Badge tone="danger">{row.FailedCount.toLocaleString("en-US")}</Badge> : "")
    },
    { key: "by", label: "Sent by", render: (row) => row.CreatedBy || <span className="muted-cell">—</span> },
    { key: "created", label: "Created", render: (row) => <RelativeTime value={row.CreatedAt} /> }
  ];

  return (
    <PageFrame
      title={"Broadcasts"}
      actions={
        <>
          <button className="btn primary icon-text" type="button" onClick={() => setCreateModalOpen(true)}>
            <PaperPlane /> {"Send broadcast"}
          </button>
          <RefreshButton onClick={() => void loadFresh()} busy={busy} />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"Campaigns"} value={summary ? summary.total.toLocaleString("en-US") : "…"} loading={!data} />
        <Metric
          label={"Last sent"}
          value={summary?.last_created_at ? formatRelative(summary.last_created_at) : summary ? "Never" : "…"}
          loading={!data}
        />
        <Metric label={"Still delivering"} value={String(inFlight)} tone={inFlight > 0 ? "warn" : "neutral"} loading={!data} />
      </div>

      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => row.ID}
        onRowClick={(row) => setOpenRow(row)}
        sortable={false}
        loading={busy && !data}
        empty={"No broadcasts sent yet. Send one to tell every user about an update."}
      />
      <Pager
        start={history.length * 50}
        count={rows.length}
        note={"Sent from the official system account, newest first"}
        hasPrev={history.length > 0}
        hasNext={Boolean(data?.has_more)}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />

      {openRow && <BroadcastDrawer row={openRow} onClose={() => setOpenRow(null)} />}

      {createModalOpen && (
        <CreateBroadcastModal
          allUsersAudience={summary?.all_users_audience}
          onClose={() => setCreateModalOpen(false)}
          onCreated={() => void loadFresh()}
        />
      )}
    </PageFrame>
  );
}

function isDone(row: BroadcastRow): boolean {
  return row.EnumerationDone && row.TargetCount > 0 && row.SentCount + row.FailedCount >= row.TargetCount;
}

// BroadcastDrawer is one campaign in full: the whole message and its delivery
// numbers, in a panel at the side of the list.
function BroadcastDrawer({ row, onClose }: { row: BroadcastRow; onClose: () => void }) {
  const pending = Math.max(0, row.TargetCount - row.SentCount - row.FailedCount);
  const done = isDone(row);
  return (
    <Modal label={"Broadcast details"} onClose={onClose} closeOnBackdrop className="drawer-panel broadcast-drawer">
      <ModalHead title={"Broadcast details"} onClose={onClose} sub={done ? "Delivered" : "Still delivering"} />
      <div className="command-body">
        <section className="broadcast-message">
          <span className="broadcast-label">{"Message"}</span>
          <p>{row.Message}</p>
        </section>
        <dl className="result-facts broadcast-facts">
          <div>
            <dt>{"Audience"}</dt>
            <dd>{row.TargetMode === "all" ? "All users" : "Selected users"}</dd>
          </div>
          <div>
            <dt>{"Recipients"}</dt>
            <dd>{row.TargetCount.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{"Delivered"}</dt>
            <dd>{row.SentCount.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{"Failed"}</dt>
            <dd>{row.FailedCount.toLocaleString("en-US")}</dd>
          </div>
          <div>
            <dt>{"Waiting"}</dt>
            <dd>{pending.toLocaleString("en-US")}</dd>
          </div>
          {row.TargetMode === "all" && (
            <div>
              <dt>{"Recipient list complete"}</dt>
              <dd>{row.EnumerationDone ? "Yes" : `No, ${row.MaterializedCount.toLocaleString("en-US")} listed so far`}</dd>
            </div>
          )}
          <div>
            <dt>{"Sent by"}</dt>
            <dd>{row.CreatedBy || "—"}</dd>
          </div>
          <div>
            <dt>{"Created"}</dt>
            <dd>{formatDate(row.CreatedAt) || "—"}</dd>
          </div>
          <div>
            <dt>{"Broadcast ID"}</dt>
            <dd><CopyValue value={row.ID} label={"broadcast ID"} /></dd>
          </div>
        </dl>
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} data-autofocus>{"Close"}</button>
      </div>
    </Modal>
  );
}
