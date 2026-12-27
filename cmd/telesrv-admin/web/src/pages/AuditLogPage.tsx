import { Magnifier } from "@gravity-ui/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, AuditTable, PageFrame } from "../components/ui";
import { useDebounced } from "../lib/useDebounced";
import type { Navigate } from "../routing";
import type { AuditLogListResponse } from "../types";

// AuditLogPage is the global counterpart of the "Recent admin actions" block
// on each account/channel/bot page: the whole action trail, newest first,
// paged by the server (keyset on the row id) and filterable by operator,
// action, status and a date range.
export function AuditLogPage({ navigate }: { navigate?: Navigate }) {
  const [data, setData] = useState<AuditLogListResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [actor, setActor] = useState("");
  const [action, setAction] = useState("");
  const [status, setStatus] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [limit, setLimit] = useState<PageSize>(50);
  // Cursors of the pages before the current one, for "Previous".
  const [history, setHistory] = useState<number[]>([]);
  const [cursor, setCursor] = useState(0);
  const actorQuery = useDebounced(actor.trim());
  const actionQuery = useDebounced(action.trim());
  const requestSeq = useRef(0);

  async function fetchPage(before: number) {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit) });
    if (actorQuery) params.set("actor", actorQuery);
    if (actionQuery) params.set("action", actionQuery);
    if (status) params.set("status", status);
    if (from) params.set("from", from);
    if (to) params.set("to", to);
    if (before) params.set("before_id", String(before));
    try {
      const result = await api.auditLogs(params);
      if (seq !== requestSeq.current) return null;
      setData(result);
      return result;
    } catch (err) {
      if (seq === requestSeq.current) setError(errorMessage(err));
      return null;
    } finally {
      if (seq === requestSeq.current) setBusy(false);
    }
  }

  function loadFresh() {
    setHistory([]);
    setCursor(0);
    void fetchPage(0);
  }

  async function loadNext() {
    if (!data?.has_more || !data.next_before_id) return;
    const next = data.next_before_id;
    if (await fetchPage(next)) {
      setHistory((prev) => [...prev, cursor]);
      setCursor(next);
    }
  }

  async function loadPrev() {
    if (history.length === 0) return;
    const prev = history[history.length - 1];
    if (await fetchPage(prev)) {
      setHistory((h) => h.slice(0, -1));
      setCursor(prev);
    }
  }

  useEffect(() => {
    loadFresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [actorQuery, actionQuery, status, from, to, limit]);

  const rows = data?.rows ?? [];
  const rangeInvalid = Boolean(from && to && to < from);
  const filtered = Boolean(actorQuery || actionQuery || status || from || to);

  return (
    <PageFrame title={"Audit log"} actions={<RefreshButton onClick={loadFresh} busy={busy} />}>
      {error && <Alert>{error}</Alert>}
      <div className="list-controls audit-filters">
        <label className="searchbox">
          <Magnifier />
          <input value={actor} onChange={(event) => setActor(event.target.value)} placeholder={"Operator"} aria-label={"Filter by operator"} />
        </label>
        <label className="searchbox">
          <Magnifier />
          <input value={action} onChange={(event) => setAction(event.target.value)} placeholder={"Action"} aria-label={"Filter by action"} />
        </label>
        <label className="inline-field">
          <span>{"Status"}</span>
          <select value={status} onChange={(event) => setStatus(event.target.value)}>
            <option value="">{"Any"}</option>
            <option value="completed">{"Completed"}</option>
            <option value="failed">{"Failed"}</option>
            <option value="running">{"Running"}</option>
          </select>
        </label>
        <label className="inline-field">
          <span>{"From"}</span>
          <input type="date" value={from} max={to || undefined} onChange={(event) => setFrom(event.target.value)} />
        </label>
        <label className="inline-field">
          <span>{"To"}</span>
          <input type="date" value={to} min={from || undefined} onChange={(event) => setTo(event.target.value)} />
        </label>
        {(from || to) && (
          <button className="btn ghost" type="button" onClick={() => { setFrom(""); setTo(""); }}>
            {"Any date"}
          </button>
        )}
      </div>
      {rangeInvalid && <Alert>{"The end date is before the start date."}</Alert>}
      <AuditTable
        rows={rows}
        showTarget
        navigate={navigate}
        loading={busy && !data}
        empty={filtered ? "No actions match these filters." : "No admin actions yet. Every change made in this console is recorded here."}
      />
      <Pager
        start={history.length * limit}
        count={rows.length}
        note={"Newest first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={Boolean(data?.has_more)}
        onPrev={() => void loadPrev()}
        onNext={() => void loadNext()}
        busy={busy}
      />
    </PageFrame>
  );
}
