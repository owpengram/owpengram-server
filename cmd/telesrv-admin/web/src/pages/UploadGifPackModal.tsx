import { CheckCircle2, ChevronLeft, ChevronRight, CircleAlert, FileArchive, ImageOff, Loader2, ShieldCheck, Upload, X } from "../components/icons";
import { useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { APIError, api, errorMessage } from "../api";
import { Alert, Badge } from "../components/ui";
import type { CommandResult, GifPackImportResult, GifPackUpload } from "../types";

const PREVIEW_PAGE = 24;

function formatBytes(value: number) {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`;
  return `${(value / 1024 / 1024).toFixed(1)} MB`;
}

// statusView explains an import status the way the operator needs it before
// confirming: what will happen, and whether it can happen at all.
function statusView(r: GifPackImportResult): { tone: "good" | "warn" | "danger" | "neutral"; label: string; text: string; importable: boolean } {
  switch (r.status) {
    case "imported":
      return { tone: "good", label: "New pack", text: "This pack is not on the server yet. Importing adds its GIFs to the catalog.", importable: true };
    case "upgraded":
      return { tone: "good", label: `Upgrade v${r.from_version} → v${r.version}`, text: `Replaces v${r.from_version}: new GIFs are added, changed ones updated, GIFs no longer in the pack leave the catalog.`, importable: true };
    case "repaired":
      return { tone: "warn", label: "Repair", text: "This version is already imported, but some of its GIFs are missing from the catalog. Importing restores them.", importable: true };
    case "up_to_date":
      return { tone: "neutral", label: "Already imported", text: "The server already has exactly this version of the pack. Nothing to import.", importable: false };
    default:
      return { tone: "danger", label: `Older than v${r.from_version}`, text: `The server already has v${r.from_version} of this pack; an older version can't be imported.`, importable: false };
  }
}

function ImportCounts({ r, total }: { r: GifPackImportResult; total?: number }) {
  const items: [string, number, string][] = [
    ["New files", r.uploaded, "GIFs stored as new documents"],
    ["Reused", r.reused, "GIFs that keep a document the server already has"],
    ["Adopted", r.adopted, "Existing catalog GIFs (uploads or pre-pack GIFs) that join the pack"],
    ["Removed", r.removed, "GIFs of the previous version that are no longer in the pack"],
    ["Legacy removed", r.legacy_removed, "Catalog GIFs without a pack that duplicate a pack GIF or lost their file"]
  ];
  return (
    <div className="gif-pack-counts">
      {total !== undefined && <div className="gif-pack-count"><strong>{total}</strong><span>{"GIFs in pack"}</span></div>}
      {items.map(([label, value, hint]) => (
        <div className={`gif-pack-count ${value > 0 ? "" : "zero"}`} key={label} title={hint}>
          <strong>{value}</strong><span>{label}</span>
        </div>
      ))}
    </div>
  );
}

function PreviewTile({ uploadID, gif }: { uploadID: string; gif: { id: string; title: string; category: string } }) {
  const [broken, setBroken] = useState(false);
  return (
    <figure className="gif-pack-tile">
      {broken ? <div className="gif-pack-tile-empty"><ImageOff size={18} /></div> : (
        <video src={api.gifPackUploadGifURL(uploadID, gif.id)} muted loop autoPlay playsInline onError={() => setBroken(true)} />
      )}
      <figcaption><strong title={gif.title}>{gif.title}</strong><span>{gif.category}</span></figcaption>
    </figure>
  );
}

function PackPreview({ upload }: { upload: GifPackUpload }) {
  const [category, setCategory] = useState("");
  const [page, setPage] = useState(0);
  const gifs = upload.gifs ?? [];
  const shown = useMemo(() => (category ? gifs.filter((g) => g.category === category) : gifs), [gifs, category]);
  const pages = Math.max(1, Math.ceil(shown.length / PREVIEW_PAGE));
  const current = Math.min(page, pages - 1);
  const slice = shown.slice(current * PREVIEW_PAGE, (current + 1) * PREVIEW_PAGE);
  useEffect(() => { setPage(0); }, [category]);
  const categories = Object.entries(upload.categories).sort((a, b) => b[1] - a[1]);
  return (
    <div className="gif-pack-preview">
      <div className="gif-pack-chips">
        <button type="button" className={`gif-pack-chip ${category === "" ? "active" : ""}`} onClick={() => setCategory("")}>{`All ${gifs.length}`}</button>
        {categories.map(([name, count]) => (
          <button type="button" key={name} className={`gif-pack-chip ${category === name ? "active" : ""}`} onClick={() => setCategory(name)}>{`${name} ${count}`}</button>
        ))}
      </div>
      <div className="gif-pack-grid">
        {slice.map((gif) => <PreviewTile key={gif.id} uploadID={upload.upload_id} gif={gif} />)}
      </div>
      {pages > 1 && (
        <div className="gift-pager">
          <span className="gift-pager-range">{`Showing ${current * PREVIEW_PAGE + 1}-${current * PREVIEW_PAGE + slice.length} of ${shown.length}`}</span>
          <div className="gift-pager-controls">
            <button className="btn compact-btn" type="button" onClick={() => setPage(current - 1)} disabled={current <= 0}><ChevronLeft size={14} /> {"Previous"}</button>
            <span className="gift-pager-page">{`Page ${current + 1} of ${pages}`}</span>
            <button className="btn compact-btn" type="button" onClick={() => setPage(current + 1)} disabled={current >= pages - 1}>{"Next"} <ChevronRight size={14} /></button>
          </div>
        </div>
      )}
    </div>
  );
}

// UploadGifPackModal is the GIF pack import window: choose or drop a pack
// .zip, the server stores it aside, checks every GIF and dry-runs the import
// (nothing changes yet), the operator previews the pack and what the import
// would do, then confirms. The same two-step flow as a gift pack upload.
export function UploadGifPackModal({ onClose, onImported }: { onClose: () => void; onImported: () => void }) {
  const [file, setFile] = useState<File | null>(null);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState<"" | "upload" | "import">("");
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState("");
  const [upload, setUpload] = useState<GifPackUpload | null>(null);
  const [done, setDone] = useState<CommandResult | null>(null);
  const [dragging, setDragging] = useState(false);

  function pick(picked: File | null) {
    setFile(picked);
    setUpload(null);
    setDone(null);
    setError("");
  }

  async function check() {
    if (!file) return;
    if (!reason.trim()) {
      setError("Please enter an operation reason");
      return;
    }
    setBusy("upload"); setError(""); setUpload(null); setDone(null); setProgress(0);
    try {
      const form = new FormData();
      form.set("metadata", JSON.stringify({ command_id: "", reason: reason.trim(), confirm: false }));
      form.set("file", file, file.name);
      const result = await api.uploadGifPack(form, (loaded, total) => setProgress(total > 0 ? loaded / total : 0));
      const staged = result.details?.upload as GifPackUpload | undefined;
      if (!staged?.upload_id) throw new Error(result.error || result.message || "The server did not return the checked pack");
      // The GIF list is fetched separately: the command result (kept in the
      // audit log) carries only the summary.
      const full = await api.gifPackUpload(staged.upload_id).catch(() => staged);
      setUpload({ ...staged, gifs: full.gifs ?? [] });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy("");
    }
  }

  async function confirm() {
    if (!upload) return;
    setBusy("import"); setError("");
    try {
      const result = await api.action("/api/actions/install-gif-pack", { upload_id: upload.upload_id, reason: reason.trim(), confirm: true });
      setDone(result);
      onImported();
    } catch (err) {
      // A proxy that gives up waiting answers with its own HTML page; the
      // server finishes the import regardless (it is detached from the request).
      if (err instanceof APIError && (err.status === 502 || err.status === 504) && err.message.includes("non-JSON")) {
        setError("The connection timed out, but the import keeps running on the server. Close this window and refresh the GIFs page in a minute to see the result.");
      } else {
        setError(errorMessage(err));
      }
    } finally {
      setBusy("");
    }
  }

  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if (event.key === "Escape" && !busy) onClose();
    }
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [busy, onClose]);

  const view = upload ? statusView(upload.result) : null;
  const installed = done?.details?.pack as (GifPackImportResult & { file: string; replaced?: string[] }) | undefined;

  return createPortal(
    <div className="modal-backdrop" role="presentation">
      <section className="modal command-modal gif-pack-upload-modal" role="dialog" aria-modal="true" aria-label={"Upload a GIF pack"}>
        <div className="modal-head">
          <div>
            <div className="eyebrow">{"GIF pack"}</div>
            <h2>{"Upload a GIF pack"}</h2>
          </div>
          <button className="icon-btn" type="button" onClick={onClose} disabled={busy !== ""} aria-label={"Close"}><X size={15} /></button>
        </div>
        <div className="gift-pack-modal-body gif-pack-upload-body">
          {!done && <>
            <p className="gift-pack-desc">{"A .zip with pack.json at the root plus the MP4 files it lists (built by owpengram-gifpacks). Every GIF is checked: its checksum, that it is an MP4 and the 50 MB per-file limit. Nothing reaches the catalog until you confirm. Guide: "}<code>{"docs/gif-packs.md"}</code></p>
            <div className="pack-upload-body">
              <label
                className={`pack-drop ${file ? "has-file" : ""} ${dragging ? "dragging" : ""}`}
                onDragOver={(e) => { e.preventDefault(); setDragging(true); }}
                onDragLeave={() => setDragging(false)}
                onDrop={(e) => { e.preventDefault(); setDragging(false); pick(e.dataTransfer.files?.[0] ?? null); }}
              >
                <input type="file" accept=".zip,application/zip" disabled={busy !== ""} onChange={(e) => pick(e.target.files?.[0] ?? null)} />
                <span className="pack-drop-icon"><FileArchive size={26} /></span>
                <strong>{file ? file.name : "Drop a GIF pack .zip here"}</strong>
                <small>{file ? formatBytes(file.size) : "or click to choose a file · up to 512 MB"}</small>
                <span className="btn compact-btn">{file ? "Change file" : "Choose file"}</span>
              </label>
              <div className="pack-upload-side">
                <ol className="pack-steps">
                  <li className={file ? "done" : "active"}>{"Choose the archive"}</li>
                  <li className={upload ? "done" : file ? "active" : ""}>{"Upload and check: every GIF, then a dry run of the import"}</li>
                  <li className={upload ? "active" : ""}>{"Review the preview and confirm the import"}</li>
                </ol>
                <label className="gift-reason-field"><span>{"Audit reason"}</span><input value={reason} disabled={busy !== ""} placeholder={"Why this pack is being imported"} onChange={(e) => setReason(e.target.value)} /></label>
                {busy === "upload" && (
                  <div className="gif-pack-progress" aria-live="polite">
                    <div className="gif-pack-progress-bar"><span style={{ width: `${Math.round(progress * 100)}%` }} /></div>
                    <small>{progress < 1 ? `Uploading… ${Math.round(progress * 100)}%` : "Checking every GIF…"}</small>
                  </div>
                )}
                <div className="pack-upload-actions">
                  <button className="btn icon-text" type="button" onClick={check} disabled={busy !== "" || !file}>
                    {busy === "upload" ? <Loader2 className="spin" size={15} /> : <ShieldCheck size={15} />} {upload ? "Check again" : "Upload and check"}
                  </button>
                </div>
              </div>
            </div>
          </>}
          {error && <Alert>{error}</Alert>}
          {upload && view && !done && (
            <div className="gif-pack-summary">
              <div className="gif-pack-summary-head">
                {view.importable ? <CheckCircle2 size={18} /> : <CircleAlert size={18} />}
                <div>
                  <strong>{`${upload.result.name} · v${upload.result.version}`}</strong>
                  <span className="mono">{`${upload.result.pack_id} · ${upload.file_name} · ${formatBytes(upload.bytes)}${upload.author ? ` · by ${upload.author}` : ""}`}</span>
                </div>
                <Badge tone={view.tone}>{view.label}</Badge>
              </div>
              <p className="gift-pack-desc">{view.text}</p>
              {upload.description && <p className="gift-pack-desc">{upload.description}</p>}
              <ImportCounts r={upload.result} total={upload.gifs?.length} />
              <PackPreview upload={upload} />
            </div>
          )}
          {done && (
            <div className="gif-pack-summary">
              <div className="gif-pack-summary-head">
                <CheckCircle2 size={18} />
                <div>
                  <strong>{done.message}</strong>
                  {installed && <span className="mono">{`Stored as ${installed.file}${installed.replaced?.length ? ` · replaced ${installed.replaced.join(", ")}` : ""}`}</span>}
                </div>
                <Badge tone="good">{"Imported"}</Badge>
              </div>
              {installed && <ImportCounts r={installed} />}
            </div>
          )}
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose} disabled={busy !== ""}>{done ? "Done" : "Close"}</button>
          {!done && (
            <button className="btn primary icon-text" type="button" onClick={confirm} disabled={busy !== "" || !view?.importable}>
              {busy === "import" ? <Loader2 className="spin" size={15} /> : <Upload size={15} />} {busy === "import" ? "Importing… big packs take a minute" : "Import pack"}
            </button>
          )}
        </div>
      </section>
    </div>,
    document.body
  );
}
