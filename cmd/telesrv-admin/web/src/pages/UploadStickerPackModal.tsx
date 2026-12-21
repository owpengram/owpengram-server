import { CheckCircle2, ChevronLeft, ChevronRight, CircleAlert, FileArchive, ImageOff, Loader2, ShieldCheck, Upload, X } from "../components/icons";
import { useEffect, useMemo, useState } from "react";
import { createPortal } from "react-dom";
import { APIError, api, errorMessage } from "../api";
import { Alert, Badge } from "../components/ui";
import type { CommandResult, StickerPackImportResult, StickerPackUpload, StickerPackUploadItem } from "../types";

const PREVIEW_PAGE = 24;

function formatBytes(value: number) {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`;
  return `${(value / 1024 / 1024).toFixed(1)} MB`;
}

// statusView explains an import status before the operator confirms: what
// will happen, and whether it can happen at all.
function statusView(r: StickerPackImportResult): { tone: "good" | "warn" | "danger" | "neutral"; label: string; text: string; importable: boolean } {
  switch (r.status) {
    case "imported":
      return { tone: "good", label: "New pack", text: "This pack is not on the server yet. Importing adds its sets; sets the server already has under the same ids (from the old sticker seed) are taken over in place, keeping their ids, installs and stickers in old messages.", importable: true };
    case "upgraded":
      return { tone: "good", label: `Upgrade v${r.from_version} → v${r.version}`, text: `Replaces v${r.from_version} in place: set and sticker ids stay, changed titles and stickers are updated (clients refetch the sets), stickers no longer in the pack leave their set, sets no longer in the pack are deleted. No sticker file is ever deleted, so messages keep showing them.`, importable: true };
    case "repaired":
      return { tone: "warn", label: "Repair", text: "This version is already imported, but some of its sets or files are missing on the server. Importing restores them.", importable: true };
    case "up_to_date":
      return { tone: "neutral", label: "Already imported", text: "The server already has exactly this version of the pack. Nothing to import.", importable: false };
    default:
      return { tone: "danger", label: `Older than v${r.from_version}`, text: `The server already has v${r.from_version} of this pack; an older version can't be imported.`, importable: false };
  }
}

function ImportCounts({ r }: { r: StickerPackImportResult }) {
  const items: [string, number, string][] = [
    ["Sets", r.sets, "Sets in the pack"],
    ["Items", r.items, "Stickers / emoji in the pack (system pack: plus loose documents)"],
    ["New sets", r.sets_created, "Sets created (or deleted ones brought back)"],
    ["Adopted", r.sets_adopted, "Sets the server already had (old sticker seed) that the pack takes over, same ids"],
    ["Updated", r.sets_updated, "Sets of this pack that change"],
    ["Sets removed", r.sets_removed, "Sets of the previous version that are no longer in the pack (deleted, files kept)"],
    ["Items removed", r.items_removed, "Stickers that leave a set that stays (files kept)"],
    ["New files", r.uploaded, "Files stored as new bytes"],
    ["Reused", r.reused, "Files the server already holds under the same document id and checksum"]
  ];
  if (r.reactions) items.push(["Reactions", r.reactions, "Message reactions the system pack defines"]);
  if (r.effects) items.push(["Effects", r.effects, "Message effects the system pack defines"]);
  return (
    <div className="gif-pack-counts">
      {items.map(([label, value, hint]) => (
        <div className={`gif-pack-count ${value > 0 ? "" : "zero"}`} key={label} title={hint}>
          <strong>{value}</strong><span>{label}</span>
        </div>
      ))}
    </div>
  );
}

// PreviewTile plays a WEBM, shows a WEBP/PNG as is and a TGS (Lottie) by its
// thumb: the panel doesn't need a Lottie player to recognise a sticker.
function PreviewTile({ uploadID, item }: { uploadID: string; item: StickerPackUploadItem }) {
  const [broken, setBroken] = useState(false);
  let media = null;
  if (!broken) {
    if (item.mime === "video/webm") {
      media = <video src={api.stickerPackUploadFileURL(uploadID, item.document_id)} muted loop autoPlay playsInline onError={() => setBroken(true)} />;
    } else if (item.mime === "image/webp" || item.mime === "image/png") {
      media = <img alt="" src={api.stickerPackUploadFileURL(uploadID, item.document_id)} onError={() => setBroken(true)} />;
    } else if (item.has_thumb) {
      media = <img alt="" src={api.stickerPackUploadFileURL(uploadID, item.document_id, true)} onError={() => setBroken(true)} />;
    }
  }
  return (
    <figure className="gif-pack-tile sticker-pack-tile">
      {media ?? <div className="gif-pack-tile-empty"><ImageOff size={18} /></div>}
      <figcaption>
        <strong title={item.emoji.join(" ")}>{item.emoji.slice(0, 3).join(" ") || "—"}</strong>
        <span title={item.name || item.document_id}>{`${item.name || item.document_id} · ${formatBytes(item.bytes)}`}</span>
      </figcaption>
    </figure>
  );
}

function PackPreview({ upload }: { upload: StickerPackUpload }) {
  const sets = upload.sets ?? [];
  const [setID, setSetID] = useState(sets[0]?.id ?? "");
  const [page, setPage] = useState(0);
  const current = sets.find((s) => s.id === setID) ?? sets[0];
  const items = useMemo(() => current?.items ?? [], [current]);
  const pages = Math.max(1, Math.ceil(items.length / PREVIEW_PAGE));
  const pageIndex = Math.min(page, pages - 1);
  const slice = items.slice(pageIndex * PREVIEW_PAGE, (pageIndex + 1) * PREVIEW_PAGE);
  useEffect(() => { setPage(0); }, [setID]);
  if (!current) return null;
  return (
    <div className="gif-pack-preview">
      <div className="gif-pack-chips">
        {sets.map((s) => (
          <button type="button" key={s.id} className={`gif-pack-chip ${s.id === current.id ? "active" : ""}`} onClick={() => setSetID(s.id)}>{`${s.title} ${s.count}`}</button>
        ))}
      </div>
      <div className="sticker-pack-tags">
        <Badge tone="neutral">{current.short_name}</Badge>
        <Badge tone="neutral">{`${current.type} · ${current.format}`}</Badge>
        {current.system_key && <Badge tone="warn">{`System: ${current.system_key}`}</Badge>}
        {current.featured ? <Badge tone="good">{"In Trending"}</Badge> : <Badge tone="neutral">{"Not in Trending"}</Badge>}
        <span className="mono muted-cell">{`id ${current.id}`}</span>
      </div>
      <div className="gif-pack-grid">
        {slice.map((item) => <PreviewTile key={item.document_id} uploadID={upload.upload_id} item={item} />)}
      </div>
      {pages > 1 && (
        <div className="gift-pager">
          <span className="gift-pager-range">{`Showing ${pageIndex * PREVIEW_PAGE + 1}-${pageIndex * PREVIEW_PAGE + slice.length} of ${items.length}`}</span>
          <div className="gift-pager-controls">
            <button className="btn compact-btn" type="button" onClick={() => setPage(pageIndex - 1)} disabled={pageIndex <= 0}><ChevronLeft size={14} /> {"Previous"}</button>
            <span className="gift-pager-page">{`Page ${pageIndex + 1} of ${pages}`}</span>
            <button className="btn compact-btn" type="button" onClick={() => setPage(pageIndex + 1)} disabled={pageIndex >= pages - 1}>{"Next"} <ChevronRight size={14} /></button>
          </div>
        </div>
      )}
    </div>
  );
}

// UploadStickerPackModal is the sticker / emoji pack import window, the same
// flow as GIF packs: choose or drop a pack .zip, the server stores it aside,
// checks every file and dry-runs the import (nothing changes yet), the
// operator previews the sets and what the import would do, then confirms.
export function UploadStickerPackModal({ kind, onClose, onImported }: { kind: "stickers" | "emoji"; onClose: () => void; onImported: () => void }) {
  const noun = kind === "emoji" ? "emoji" : "sticker";
  const [file, setFile] = useState<File | null>(null);
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState<"" | "upload" | "import">("");
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState("");
  const [upload, setUpload] = useState<StickerPackUpload | null>(null);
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
      const result = await api.uploadStickerPack(form, (loaded, total) => setProgress(total > 0 ? loaded / total : 0));
      const staged = result.details?.upload as StickerPackUpload | undefined;
      if (!staged?.upload_id) throw new Error(result.error || result.message || "The server did not return the checked pack");
      // The sets and items are fetched separately: the command result (kept
      // in the audit log) carries only the summary.
      const full = await api.stickerPackUpload(staged.upload_id).catch(() => staged);
      setUpload({ ...staged, sets: full.sets ?? [] });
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
      const result = await api.action("/api/actions/install-sticker-pack", { upload_id: upload.upload_id, reason: reason.trim(), confirm: true });
      setDone(result);
      onImported();
    } catch (err) {
      if (err instanceof APIError && (err.status === 502 || err.status === 504) && err.message.includes("non-JSON")) {
        setError("The connection timed out, but the import keeps running on the server. Close this window and refresh the page in a minute to see the result.");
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
  const installed = done?.details?.pack as (StickerPackImportResult & { file: string; replaced?: string[] }) | undefined;
  const kindMismatch = upload && upload.result.kind !== kind && upload.result.kind !== "system";

  return createPortal(
    <div className="modal-backdrop" role="presentation">
      <section className="modal command-modal gif-pack-upload-modal" role="dialog" aria-modal="true" aria-label={`Upload a ${noun} pack`}>
        <div className="modal-head">
          <div>
            <div className="eyebrow">{kind === "emoji" ? "Emoji pack" : "Sticker pack"}</div>
            <h2>{`Upload a ${noun} pack`}</h2>
          </div>
          <button className="icon-btn" type="button" onClick={onClose} disabled={busy !== ""} aria-label={"Close"}><X size={15} /></button>
        </div>
        <div className="gift-pack-modal-body gif-pack-upload-body">
          {!done && <>
            <p className="gift-pack-desc">{`A .zip with pack.json at the root plus the files it lists (built by owpengram-${kind === "emoji" ? "emojipacks" : "stickerpacks"}). Every file is checked: its checksum, its type (WEBM, TGS, WEBP or PNG) and the per-type size limit. Nothing changes on the server until you confirm. Guide: `}<code>{"docs/sticker-packs.md"}</code></p>
            <div className="pack-upload-body">
              <label
                className={`pack-drop ${file ? "has-file" : ""} ${dragging ? "dragging" : ""}`}
                onDragOver={(e) => { e.preventDefault(); setDragging(true); }}
                onDragLeave={() => setDragging(false)}
                onDrop={(e) => { e.preventDefault(); setDragging(false); pick(e.dataTransfer.files?.[0] ?? null); }}
              >
                <input type="file" accept=".zip,application/zip" disabled={busy !== ""} onChange={(e) => pick(e.target.files?.[0] ?? null)} />
                <span className="pack-drop-icon"><FileArchive size={26} /></span>
                <strong>{file ? file.name : `Drop a ${noun} pack .zip here`}</strong>
                <small>{file ? formatBytes(file.size) : "or click to choose a file · up to 512 MB"}</small>
                <span className="btn compact-btn">{file ? "Change file" : "Choose file"}</span>
              </label>
              <div className="pack-upload-side">
                <ol className="pack-steps">
                  <li className={file ? "done" : "active"}>{"Choose the archive"}</li>
                  <li className={upload ? "done" : file ? "active" : ""}>{"Upload and check: every file, then a dry run of the import"}</li>
                  <li className={upload ? "active" : ""}>{"Review the preview and confirm the import"}</li>
                </ol>
                <label className="gift-reason-field"><span>{"Audit reason"}</span><input value={reason} disabled={busy !== ""} placeholder={"Why this pack is being imported"} onChange={(e) => setReason(e.target.value)} /></label>
                {busy === "upload" && (
                  <div className="gif-pack-progress" aria-live="polite">
                    <div className="gif-pack-progress-bar"><span style={{ width: `${Math.round(progress * 100)}%` }} /></div>
                    <small>{progress < 1 ? `Uploading… ${Math.round(progress * 100)}%` : "Checking every file…"}</small>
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
                  <span className="mono">{`${upload.result.pack_id} · ${upload.result.kind} · ${upload.file_name} · ${formatBytes(upload.bytes)}${upload.author ? ` · by ${upload.author}` : ""}`}</span>
                </div>
                <Badge tone={view.tone}>{view.label}</Badge>
              </div>
              <p className="gift-pack-desc">{view.text}</p>
              {kindMismatch && <p className="gift-pack-desc">{`Note: this is a ${upload.result.kind} pack; after the import its sets are listed on the ${upload.result.kind === "emoji" ? "Emoji" : "Stickers"} page.`}</p>}
              {upload.description && <p className="gift-pack-desc">{upload.description}</p>}
              {upload.license && <p className="gift-pack-desc">{`License: ${upload.license}${upload.license_note ? ` · ${upload.license_note}` : ""}`}</p>}
              {(upload.result.skipped?.length ?? 0) > 0 && (
                <Alert>{`Skipped: ${upload.result.skipped!.map((s) => `${s.short_name} (${s.reason})`).join("; ")}`}</Alert>
              )}
              <ImportCounts r={upload.result} />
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
