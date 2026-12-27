import { Magnifier } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column, type SortState } from "../components/DataTable";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Search, Trash2 } from "../components/icons";
import { Alert, Metric, SectionHead } from "../components/ui";
import { formatBytes, formatDate, formatQuantity, formatRelative } from "../lib/format";
import { useDebounced } from "../lib/useDebounced";
import { permissionStorageManage, useCan } from "../permissions";
import type { StorageObjectRow, StorageOrphanReport } from "../types";

// Objects tab: the read-only inventory of stored blob objects, and the
// reclaim of objects no file_blobs row references. Nothing here opens an
// object's bytes -- that is users' private media, reachable only through the
// audited private viewer.

const MIME_FILTERS: { value: string; label: string }[] = [
  { value: "", label: "Any type" },
  { value: "image/", label: "Images" },
  { value: "video/", label: "Video" },
  { value: "audio/", label: "Audio" },
  { value: "application/", label: "Files" }
];

function ObjectInventory() {
  const [rows, setRows] = useState<StorageObjectRow[]>([]);
  // Offset of the page on screen, and rows per page.
  const [start, setStart] = useState(0);
  const [limit, setLimit] = useState<PageSize>(50);
  const [hasMore, setHasMore] = useState(false);
  const [busy, setBusy] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [backend, setBackend] = useState("");
  const [mime, setMime] = useState("");
  const [q, setQ] = useState("");
  const query = useDebounced(q.trim().toLowerCase());
  // Paged on the server, so the table only reports sort clicks.
  const [sort, setSort] = useState<SortState>({ key: "size", dir: "desc" });

  async function load(at = 0, size: number = limit) {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(size), offset: String(at), sort: sort.key, order: sort.dir });
    if (backend) params.set("backend", backend);
    if (mime) params.set("mime", mime);
    if (query) params.set("q", query);
    try {
      const result = await api.storageObjects(params);
      setRows(result.rows ?? []);
      setStart(at);
      setHasMore(Boolean(result.has_more));
      setLoaded(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    void load(0);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sort, backend, mime, query]);

  const columns: Column<StorageObjectRow>[] = [
    {
      key: "key",
      label: "Object",
      className: "mono",
      sortValue: () => 0,
      render: (row) => <span title={row.ObjectKey}>{row.ObjectKey.length > 20 ? `${row.ObjectKey.slice(0, 20)}…` : row.ObjectKey}</span>
    },
    { key: "size", label: "Size", align: "right", firstDir: "desc", sortValue: () => 0, render: (row) => <span className="mono">{formatBytes(row.SizeBytes)}</span> },
    { key: "references", label: "References", align: "right", firstDir: "desc", sortValue: () => 0, render: (row) => formatQuantity(row.ReferenceCount) },
    { key: "type", label: "Stored type", className: "muted-cell", sortValue: () => 0, render: (row) => row.MimeType || "—" },
    { key: "backend", label: "Backend", className: "muted-cell", render: (row) => row.Backend },
    {
      key: "created",
      label: "First stored",
      firstDir: "desc",
      sortValue: () => 0,
      render: (row) => <span title={formatDate(row.CreatedAt)}>{formatRelative(row.CreatedAt)}</span>
    }
  ];

  return (
    <section className="section-block">
      <SectionHead
        title={"Stored objects"}
        text={"Every distinct file on the storage backend, deduplicated: one object can back many photos and documents. Read-only."}
      />
      {error && <Alert>{error}</Alert>}
      <div className="list-controls">
        <label className="searchbox">
          <Magnifier />
          <input value={q} onChange={(event) => setQ(event.target.value)} placeholder={"Search by object key (sha256)"} aria-label={"Search objects"} />
        </label>
        <label className="gift-page-size">
          <span>{"Type"}</span>
          <select value={mime} onChange={(event) => setMime(event.target.value)} aria-label={"Stored type"}>
            {MIME_FILTERS.map((f) => (
              <option key={f.value} value={f.value}>
                {f.label}
              </option>
            ))}
          </select>
        </label>
        <label className="gift-page-size">
          <span>{"Backend"}</span>
          <select value={backend} onChange={(event) => setBackend(event.target.value)} aria-label={"Backend"}>
            <option value="">{"Any"}</option>
            <option value="localfs">{"Local disk"}</option>
            <option value="s3">{"S3"}</option>
          </select>
        </label>
        <span className="list-controls-spacer" />
        <RefreshButton onClick={() => void load(start)} busy={busy} />
      </div>
      <DataTable
        columns={columns}
        rows={rows}
        rowKey={(row) => `${row.Backend}:${row.ObjectKey}`}
        sort={sort}
        onSort={setSort}
        loading={busy && !loaded}
        empty={query || mime || backend ? "No objects match." : "Nothing is stored yet."}
      />
      <Pager
        start={start}
        count={rows.length}
        limit={limit}
        onLimit={(size) => {
          setLimit(size);
          void load(0, size);
        }}
        hasPrev={start > 0}
        hasNext={hasMore}
        onPrev={() => void load(Math.max(0, start - limit))}
        onNext={() => void load(start + limit)}
        busy={busy}
      />
    </section>
  );
}

function OrphanReclaim() {
  const canManage = useCan(permissionStorageManage);
  const [report, setReport] = useState<StorageOrphanReport | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function scan() {
    setBusy(true);
    setError("");
    try {
      setReport(await api.storageOrphans(200));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  const orphans = report?.Orphans ?? [];
  const columns: Column<{ ObjectKey: string; SizeBytes: number }>[] = [
    { key: "key", label: "Object", className: "mono", render: (row) => row.ObjectKey },
    { key: "size", label: "Size", align: "right", firstDir: "desc", sortValue: (row) => row.SizeBytes, render: (row) => <span className="mono">{formatBytes(String(row.SizeBytes))}</span> }
  ];

  return (
    <section className="section-block">
      <SectionHead
        title={"Unreferenced objects"}
        text={
          "Files on the active backend that no photo or document points at any more (an interrupted upload, a restored backup). The scan reads the whole backend, so it runs only when asked."
        }
        action={
          <button className="btn icon-text" type="button" onClick={() => void scan()} disabled={busy}>
            <Search size={15} className={busy ? "spin" : undefined} /> {report ? "Scan again" : "Scan"}
          </button>
        }
      />
      {error && <Alert>{error}</Alert>}
      {report && !report.Supported && <Alert>{`The ${report.Backend} backend cannot be scanned for unreferenced objects.`}</Alert>}
      {report?.Supported && (
        <>
          <div className="metric-row">
            <Metric label={`Objects on ${report.Backend}`} value={formatQuantity(String(report.OnDiskCount))} />
            <Metric label={"Referenced"} value={formatQuantity(String(report.ReferencedCount))} />
            <Metric label={"Unreferenced"} value={formatQuantity(String(report.OrphanCount))} tone={report.OrphanCount > 0 ? "warn" : "good"} />
            <Metric label={"Reclaimable"} value={formatBytes(String(report.OrphanBytes))} tone={report.OrphanBytes > 0 ? "warn" : "neutral"} />
            <Metric label={"Too new to delete"} value={formatQuantity(String(report.YoungCount))} />
          </div>
          {report.OrphanCount > 0 && (
            <>
              <DataTable columns={columns} rows={orphans} rowKey={(row) => row.ObjectKey} empty={""} />
              <div className="table-footer">
                <span>{report.Truncated ? `First ${orphans.length} of ${formatQuantity(String(report.OrphanCount))}` : `${orphans.length} objects`}</span>
              </div>
            </>
          )}
          {canManage && report.OrphanCount > 0 && (
            <div className="danger-zone-box">
              <div className="danger-zone-box-title">{"Delete unreferenced objects"}</div>
              <div className="danger-zone-box-body">
                <p className="env-field-desc">
                  {
                    "Deletes up to 1,000 unreferenced objects per run. Each one is re-checked right before it is deleted: an object that gained a reference, or is less than an hour old (an upload may still be finishing), is kept. Only file bytes are removed; the database is not touched."
                  }
                </p>
                <ActionButton
                  label={"Delete unreferenced objects"}
                  icon={<Trash2 size={15} />}
                  tone="danger"
                  tier="mass"
                  target={{
                    name: `${formatQuantity(String(Math.min(report.OrphanCount, 1000)))} unreferenced objects`,
                    detail: `${formatBytes(String(report.OrphanBytes))} reclaimable on ${report.Backend}`
                  }}
                  consequence={"Deletes the objects' bytes from the storage backend. They cannot be restored. The dry run below shows what this run would delete."}
                  confirmText={"delete"}
                  confirmHint={"the word delete"}
                  confirmLabel={"Delete objects"}
                  path="/api/actions/purge-storage-orphans"
                  payload={() => ({ limit: 1000 })}
                  onDone={() => void scan()}
                />
              </div>
            </div>
          )}
        </>
      )}
    </section>
  );
}

export function StorageObjectsTab() {
  return (
    <>
      <ObjectInventory />
      <OrphanReclaim />
    </>
  );
}
