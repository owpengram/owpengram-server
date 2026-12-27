import { ArrowsRotateRight } from "@gravity-ui/icons";
import { ImageOff, Loader2, Lock, Plus, Search, Trash2, Upload } from "../components/icons";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { MenuButton, RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame, QueryPanel, SectionHead } from "../components/ui";
import { pageOf } from "../lib/sortRows";
import { useUrlParam } from "../lib/useUrlParam";
import { GIF_CATALOG_CATEGORIES, type GifCatalogRow, type GifPackRow } from "../types";
import { UploadGifPackModal } from "./UploadGifPackModal";
import { formatDateValue } from "../lib/format";


// One list-row preview cell. The backend always stores a plain H.264 MP4 (see
// files.Service.AdminUploadGifMaterial), so this is just a small looping
// <video> -- no Lottie/canvas work needed the way StickerDocumentPreview
// needs for TGS. onError falls back to a placeholder rather than a broken
// player if the document is somehow missing.
function GifPreviewThumb({ documentID }: { documentID: string }) {
  const [broken, setBroken] = useState(false);
  if (broken) {
    return (
      <div className="sticker-list-thumb-empty">
        <ImageOff size={14} />
      </div>
    );
  }
  return (
    <video
      className="gif-catalog-thumb"
      src={api.gifCatalogDocumentPreviewURL(documentID)}
      muted
      loop
      autoPlay
      playsInline
      onError={() => setBroken(true)}
    />
  );
}

// PackLocked stands in for an editor on a GIF that belongs to a pack: the
// pack sets its category and order (the server refuses edits there, the next
// import would undo them anyway), so the value is shown read-only.
function PackLocked({ value, pack }: { value: string; pack: string }) {
  return (
    <span className="gif-pack-locked" title={`Set by GIF pack ${pack}. Change it in the pack and upload a new version.`}>
      <Lock size={12} aria-hidden="true" /> {value}
    </span>
  );
}

// Manage view for the admin-curated GIF catalog the built-in @gif inline bot
// serves for the client's GIF picker trending/search panel.
type GifPageTab = "gifs" | "packs";
const GIF_TABS: readonly GifPageTab[] = ["gifs", "packs"];

export function GifCatalogPage() {
  const [rows, setRows] = useState<GifCatalogRow[]>([]);
  const [packs, setPacks] = useState<GifPackRow[]>([]);
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [pageSize, setPageSize] = useState<PageSize>(20);
  const [page, setPage] = useState(1);
  const [orderDrafts, setOrderDrafts] = useState<Record<string, string>>({});
  const [categoryDrafts, setCategoryDrafts] = useState<Record<string, string>>({});
  const [createOpen, setCreateOpen] = useState(false);
  const [uploadOpen, setUploadOpen] = useState(false);
  // Kept in the URL (?tab=packs) so a reload or a shared link opens the same tab.
  const [tab, setTab] = useUrlParam<GifPageTab>("tab", "gifs", GIF_TABS);
  // "Rescan packs folder" runs from the header's overflow menu.
  const rescan = useRef<() => void>(() => undefined);

  async function load() {
    setBusy(true);
    setError("");
    try {
      const [catalog, packList] = await Promise.all([api.gifCatalog(), api.gifPacks()]);
      setRows(catalog.rows ?? []);
      setPacks(packList.packs ?? []);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => { void load(); }, []);

  const visible = useMemo(() => {
    const normalized = query.trim().toLowerCase();
    if (!normalized) return rows;
    return rows.filter((row) =>
      row.ID.includes(normalized) || row.Title.toLowerCase().includes(normalized) ||
      row.Category.toLowerCase().includes(normalized) || row.PackID.toLowerCase().includes(normalized)
    );
  }, [rows, query]);

  useEffect(() => { setPage(1); }, [query, pageSize]);

  const shown = pageOf(visible, page, pageSize);
  const paged = shown.rows;

  const counts = useMemo(() => ({
    total: rows.length,
    enabled: rows.filter((row) => row.Enabled).length,
    uncategorized: rows.filter((row) => !row.Category).length
  }), [rows]);

  return (
    <PageFrame
      title={"GIFs"}
      actions={
        <>
          {tab === "packs" ? (
            <>
              <button className="btn primary icon-text" type="button" onClick={() => setUploadOpen(true)}>
                <Upload size={15} /> {"Upload pack"}
              </button>
              <MenuButton
                label={"More pack actions"}
                items={[{ label: "Rescan packs folder", icon: <ArrowsRotateRight width={15} height={15} />, onSelect: () => rescan.current() }]}
              />
              <ActionButton
                tier="routine"
                label={"Rescan packs folder"}
                successMessage={"Packs folder rescanned"}
                path="/api/actions/import-gif-packs"
                payload={() => ({})}
                onDone={() => void load()}
                renderTrigger={(run) => {
                  rescan.current = run;
                  return null;
                }}
              />
            </>
          ) : (
            <button className="btn primary icon-text" type="button" onClick={() => setCreateOpen(true)}>
              <Plus size={15} /> {"Add GIF"}
            </button>
          )}
          <RefreshButton onClick={() => void load()} busy={busy} />
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"Total GIFs"} value={String(counts.total)} />
        <Metric label={"Enabled"} value={String(counts.enabled)} tone="good" />
        <Metric label={"Uncategorized"} value={String(counts.uncategorized)} tone={counts.uncategorized > 0 ? "warn" : undefined} />
      </div>
      <div className="tab-bar" role="tablist" aria-label="GIF sections">
        {([["gifs", "GIFs"], ["packs", "Packs"]] as const).map(([key, label]) => (
          <button key={key} className={`tab-btn ${tab === key ? "active" : ""}`} type="button" role="tab" aria-selected={tab === key} onClick={() => setTab(key)}>
            {`${label} (${key === "gifs" ? rows.length : packs.length})`}
          </button>
        ))}
      </div>
      {tab === "packs" && <>
        <SectionHead
          title={"GIF packs"}
          text={"Upload pack previews a pack .zip and imports it into the catalog. The archive is kept in the server's packs folder (TELESRV_GIF_PACKS_DIR), which is also imported at every start and by Rescan folder. A pack sets its GIFs' title, category and order; on the GIFs tab you can only enable or disable them."}
        />
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{"Pack"}</th>
                <th>{"Version"}</th>
                <th>{"GIFs"}</th>
                <th>{"In catalog"}</th>
                <th>{"Imported"}</th>
                <th>{"Actions"}</th>
              </tr>
            </thead>
            <tbody>
              {packs.map((pack) => (
                <tr key={pack.PackID}>
                  <td>
                    <div>{pack.Name}{pack.Author && <span className="muted-cell">{` by ${pack.Author}`}</span>}</div>
                    <div className="muted-cell mono">{pack.PackID}</div>
                  </td>
                  <td>{pack.Version}</td>
                  <td>{pack.GifCount}</td>
                  <td>{pack.InCatalog < pack.GifCount ? <Badge tone="warn">{String(pack.InCatalog)}</Badge> : pack.InCatalog}</td>
                  <td>
                    <div>{formatDateValue(new Date(pack.ImportedAt))}</div>
                    <div className="muted-cell mono">{pack.Source}</div>
                  </td>
                  <td>
                    <ActionButton
                      compact
                      tier="destructive"
                      tone="danger"
                      label={"Remove"}
                      confirmLabel={"Remove pack"}
                      icon={<Trash2 size={14} />}
                      path="/api/actions/remove-gif-pack"
                      payload={() => ({ pack_id: pack.PackID })}
                      target={{ name: pack.Name || pack.PackID, detail: `${pack.PackID} · version ${pack.Version} · ${pack.GifCount} GIF${pack.GifCount === 1 ? "" : "s"}` }}
                      consequence={`Its ${pack.InCatalog} GIF${pack.InCatalog === 1 ? "" : "s"} leave the catalog and the GIF picker for everyone. Uploading the pack again brings them back.`}
                      confirmText={pack.PackID}
                      confirmHint={"the pack ID"}
                      onDone={() => void load()}
                    />
                  </td>
                </tr>
              ))}
              {packs.length === 0 && (
                <tr>
                  <td className="empty-cell" colSpan={6}>
                    <div className="empty-teach">
                      <strong>{"No GIF packs installed"}</strong>
                      <span>{"A GIF pack is a .zip of MP4 files with their titles, categories and order. Upload one here, or put it in the server's packs folder and rescan."}</span>
                      <button className="btn primary icon-text" type="button" onClick={() => setUploadOpen(true)}>
                        <Upload size={15} /> {"Upload pack"}
                      </button>
                    </div>
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
      </>}
      {tab === "gifs" && <>
        <QueryPanel>
          <div className="toolbar">
            <label className="searchbox">
              <Search size={15} />
              <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={"Search ID, title, category or pack"} aria-label={"Search GIFs"} />
            </label>
          </div>
        </QueryPanel>
        <div className="table-wrap gift-table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{"Preview"}</th>
                <th>{"ID"}</th>
                <th>{"Title"}</th>
                <th>{"Document ID"}</th>
                <th>{"Pack"}</th>
                <th>{"Status"}</th>
                <th>{"Category"}</th>
                <th>{"Sort order"}</th>
                <th>{"Actions"}</th>
              </tr>
            </thead>
            <tbody>
              {paged.map((row) => (
                <tr className={row.Enabled ? "" : "gift-row-disabled"} key={row.ID}>
                  <td><GifPreviewThumb documentID={row.DocumentID} /></td>
                  <td className="mono">{row.ID}</td>
                  <td>{row.Title || <span className="muted-cell">{"Untitled"}</span>}</td>
                  <td className="mono">{row.DocumentID}</td>
                  <td className="mono">{row.PackID || <span className="muted-cell">{row.CreatedBy || "upload"}</span>}</td>
                  <td>{!row.Enabled && <Badge tone="danger">{"Disabled"}</Badge>}</td>
                  <td>
                    {row.PackID ? <PackLocked value={row.Category || "Uncategorized"} pack={row.PackID} /> : (
                      <div className="sort-order-editor">
                        <select
                          className="small-input"
                          value={categoryDrafts[row.ID] ?? row.Category}
                          onChange={(event) => setCategoryDrafts((prev) => ({ ...prev, [row.ID]: event.target.value }))}
                        >
                          <option value="">{"Uncategorized"}</option>
                          {GIF_CATALOG_CATEGORIES.map((category) => (
                            <option key={category} value={category}>{category}</option>
                          ))}
                        </select>
                        <ActionButton
                          compact
                          tier="routine"
                          label={"Save"}
                          successMessage={"Category saved"}
                          path="/api/actions/set-gif-catalog-category"
                          payload={() => ({ id: row.ID, category: categoryDrafts[row.ID] ?? row.Category })}
                          onDone={() => void load()}
                        />
                      </div>
                    )}
                  </td>
                  <td>
                    {row.PackID ? <PackLocked value={String(row.SortOrder)} pack={row.PackID} /> : (
                      <div className="sort-order-editor">
                        <input
                          type="number"
                          className="small-input"
                          value={orderDrafts[row.ID] ?? String(row.SortOrder)}
                          onChange={(event) => setOrderDrafts((prev) => ({ ...prev, [row.ID]: event.target.value }))}
                        />
                        <ActionButton
                          compact
                          tier="routine"
                          label={"Save"}
                          successMessage={"Order saved"}
                          path="/api/actions/set-gif-catalog-sort-order"
                          payload={() => ({ id: row.ID, sort_order: Number(orderDrafts[row.ID] ?? row.SortOrder) })}
                          onDone={() => void load()}
                        />
                      </div>
                    )}
                  </td>
                  <td>
                    <div className="gift-table-actions">
                      <ActionButton
                        compact
                        tier="routine"
                        successMessage={row.Enabled ? "GIF disabled" : "GIF enabled"}
                        label={row.Enabled ? "Disable" : "Enable"}
                        path="/api/actions/set-gif-catalog-enabled"
                        payload={() => ({ id: row.ID, enabled: !row.Enabled })}
                        onDone={() => void load()}
                      />
                      {!row.PackID && (
                        <ActionButton
                          compact
                          tier="destructive"
                          tone="danger"
                          label={"Delete"}
                          confirmLabel={"Delete GIF"}
                          path="/api/actions/delete-gif-catalog-entry"
                          payload={() => ({ id: row.ID })}
                          target={{ name: row.Title || "Untitled GIF", detail: `ID ${row.ID}${row.Category ? ` · ${row.Category}` : ""}` }}
                          consequence={"The GIF leaves the catalog and the GIF picker for everyone. Messages that already contain it keep showing it."}
                          confirmText={row.Title || row.ID}
                          confirmHint={row.Title ? "the GIF's title" : "the GIF's ID"}
                          onDone={() => void load()}
                        />
                      )}
                    </div>
                  </td>
                </tr>
              ))}
              {paged.length === 0 && (
                <tr>
                  <td className="empty-cell" colSpan={9}>
                    {busy && rows.length === 0 ? "Loading…" : query ? "No GIFs match the search." : (
                      <div className="empty-teach">
                        <strong>{"The GIF catalog is empty"}</strong>
                        <span>{"The GIF picker shows what is in this catalog. Most GIFs come from packs; single GIFs can be added here."}</span>
                        <button className="btn primary icon-text" type="button" onClick={() => setTab("packs")}>
                          <Upload size={15} /> {"Go to Packs"}
                        </button>
                      </div>
                    )}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        {visible.length > 0 && (
          <Pager
            start={shown.start}
            count={paged.length}
            total={visible.length}
            note={visible.length !== rows.length ? `${rows.length} GIFs in all` : undefined}
            limit={pageSize}
            onLimit={setPageSize}
            hasPrev={shown.page > 1}
            hasNext={shown.page < shown.pages}
            onPrev={() => setPage(shown.page - 1)}
            onNext={() => setPage(shown.page + 1)}
          />
        )}
      </>}
      {createOpen && <AddGifModal onClose={() => setCreateOpen(false)} onCreated={() => void load()} />}
      {uploadOpen && <UploadGifPackModal onClose={() => setUploadOpen(false)} onImported={() => void load()} />}
    </PageFrame>
  );
}

function AddGifModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [title, setTitle] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [previewURL, setPreviewURL] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  function pickFile(picked: File | null) {
    setFile(picked);
    setPreviewURL((prev) => {
      if (prev) URL.revokeObjectURL(prev);
      return picked ? URL.createObjectURL(picked) : null;
    });
  }

  async function submit() {
    if (!title.trim() || !file) {
      setError("Title and a GIF/MP4 file are required.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const form = new FormData();
      form.set("metadata", JSON.stringify({ command_id: "", reason: "", confirm: true, title: title.trim() }));
      form.set("file", file, file.name);
      await api.createGifCatalogEntry(form);
      onCreated();
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal label={"Add GIF"} onClose={onClose} dismissible={!busy} className="command-modal">
        <ModalHead title={"Add GIF"} onClose={onClose} disabled={busy} />
        <div className="command-body">
          <div className="gift-fields-grid">
            <label><span>{"Title"}</span><input value={title} maxLength={128} onChange={(event) => setTitle(event.target.value)} /></label>
          </div>
          <label className={`gift-file-picker ${file ? "has-file" : ""}`}>
            <input type="file" accept=".gif,.mp4,image/gif,video/mp4" onChange={(event) => pickFile(event.target.files?.[0] ?? null)} />
            <span className="gift-file-copy"><span className="gift-field-label">{"File"}</span><strong>{file ? file.name : "Choose a GIF or MP4 file"}</strong></span>
            <span className="gift-file-action">{file ? "Change file" : "Choose file"}</span>
          </label>
          {previewURL && (
            <div className="gif-catalog-preview">
              {file?.type === "video/mp4" ? (
                <video src={previewURL} autoPlay loop muted playsInline />
              ) : (
                <img src={previewURL} alt="" />
              )}
            </div>
          )}
          {error && <Alert>{error}</Alert>}
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose} disabled={busy}>{"Cancel"}</button>
          <button className="btn primary icon-text" type="button" onClick={submit} disabled={busy}>
            {busy ? <Loader2 className="spin" size={15} /> : <Upload size={15} />}
            {"Add GIF"}
          </button>
        </div>
    </Modal>
  );
}
