import { RefreshCw, Search } from "../components/icons";
import { useEffect, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { AuditTable } from "../components/ui";
import { Alert, PageFrame, QueryPanel } from "../components/ui";
import { useDebounced } from "../lib/useDebounced";
import type { AuditLogListResponse } from "../types";

// AuditLogPage is the global counterpart of the AuditLogs table embedded on
// each account/channel/bot detail page: it walks the whole admin_audit_logs
// table instead of one target's slice of it, for permissionAuditRead holders
// who need to review the console's whole action trail in one place.
export function AuditLogPage() {
  const [data, setData] = useState<AuditLogListResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [actor, setActor] = useState("");
  const [action, setAction] = useState("");
  const [status, setStatus] = useState("");
  // The filters apply as they are typed: the text boxes once typing pauses,
  // the status select at once. Only the newest request may fill the table, so
  // a slow answer for an older filter cannot overwrite a newer one.
  const actorQuery = useDebounced(actor.trim());
  const actionQuery = useDebounced(action.trim());
  const requestSeq = useRef(0);

  async function load() {
    const seq = ++requestSeq.current;
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: "200" });
    if (actorQuery) params.set("actor", actorQuery);
    if (actionQuery) params.set("action", actionQuery);
    if (status) params.set("status", status);
    try {
      const result = await api.auditLogs(params);
      if (seq === requestSeq.current) setData(result);
    } catch (err) {
      if (seq === requestSeq.current) setError(errorMessage(err));
    } finally {
      if (seq === requestSeq.current) setBusy(false);
    }
  }

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [actorQuery, actionQuery, status]);

  return (
    <PageFrame title={"Audit log"} eyebrow={"Every admin console action, across every account, channel and bot"}>
      {error && <Alert>{error}</Alert>}
      <QueryPanel>
        <form className="toolbar" onSubmit={(event) => { event.preventDefault(); void load(); }}>
          <label className="searchbox">
            <Search size={15} />
            <input value={actor} onChange={(event) => setActor(event.target.value)} placeholder={"Actor"} />
          </label>
          <label className="searchbox">
            <Search size={15} />
            <input value={action} onChange={(event) => setAction(event.target.value)} placeholder={"Action"} />
          </label>
          <label className="gift-page-size">
            <span>{"Status"}</span>
            <select value={status} onChange={(event) => setStatus(event.target.value)}>
              <option value="">{"Any"}</option>
              <option value="completed">{"Completed"}</option>
              <option value="failed">{"Failed"}</option>
              <option value="running">{"Running"}</option>
            </select>
          </label>
          <button className="btn icon-text" type="button" onClick={() => void load()} disabled={busy}>
            <RefreshCw size={15} className={busy ? "spin" : ""} /> {"Refresh"}
          </button>
        </form>
      </QueryPanel>
      <AuditTable rows={data?.rows ?? []} showTarget />
    </PageFrame>
  );
}
