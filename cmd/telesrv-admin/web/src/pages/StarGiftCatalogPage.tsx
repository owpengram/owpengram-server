import { CheckCircle2, FileJson2, FileArchive, Gem, Loader2, PackagePlus, Pause, Play, Plus, Search, ShieldCheck, Upload } from "../components/icons";
import lottie from "lottie-web/build/player/lottie_light_canvas";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame, QueryPanel } from "../components/ui";
import { pageOf } from "../lib/sortRows";
import { useUrlParam } from "../lib/useUrlParam";
import { formatDate } from "../lib/format";
import type { CommandResult, StarGiftCatalogRow } from "../types";
import { GiftPacks } from "./GiftPacks";
import { GiftCollectiblesModal } from "./GiftCollectiblesModal";


function formatBytes(value: number | string) {
  const bytes = Number(value);
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

// Looping animated preview with a play/pause toggle -- used both in the
// catalog table (compact) and standalone. Renders whatever
// api.giftAnimation resolves to, straight from the active revision.
export function LottiePreview({ giftID, revision, compact = false }: { giftID: string; revision: number; compact?: boolean }) {
  const host = useRef<HTMLDivElement>(null);
  const animation = useRef<ReturnType<typeof lottie.loadAnimation> | null>(null);
  const [playing, setPlaying] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancelled = false;
    api.giftAnimation(giftID).then((data) => {
      if (cancelled || !host.current) return;
      animation.current?.destroy();
      animation.current = lottie.loadAnimation({
        container: host.current,
        renderer: "canvas",
        loop: true,
        autoplay: true,
        animationData: structuredClone(data)
      });
    }).catch((err) => setError(errorMessage(err)));
    return () => {
      cancelled = true;
      animation.current?.destroy();
      animation.current = null;
    };
  }, [giftID, revision]);

  function toggle() {
    if (!animation.current) return;
    if (playing) animation.current.pause();
    else animation.current.play();
    setPlaying(!playing);
  }

  return (
    <div className={`gift-animation-shell ${compact ? "compact" : ""}`}>
      <div className="gift-animation" ref={host}>{error && <span>{error}</span>}</div>
      <button className="gift-play" type="button" onClick={toggle} aria-label={playing ? "Pause" : "Play"}>
        {playing ? <Pause size={14} /> : <Play size={14} />}
      </button>
    </div>
  );
}

// Manage view for the StarGift storefront's catalog -- authoring a plain gift
// from an uploaded animation, publishing its collectible (unique-upgrade)
// pool, and its storefront visibility/order. Auction and craft authoring are
// a separate, much larger use case this deliberately does not cover -- see
// internal/admin.StarGiftCatalogService's doc comment.
type CatalogTab = "catalog" | "packs";
const CATALOG_TABS: readonly CatalogTab[] = ["catalog", "packs"];

export function StarGiftCatalogPage() {
  // Kept in the URL (?tab=packs) so a reload or a shared link opens the same tab.
  const [tab, setTab] = useUrlParam<CatalogTab>("tab", "catalog", CATALOG_TABS);
  const [gifts, setGifts] = useState<StarGiftCatalogRow[]>([]);
  const [query, setQuery] = useState("");
  const [importOpen, setImportOpen] = useState(false);
  const [collectibleGift, setCollectibleGift] = useState<StarGiftCatalogRow | null>(null);
  const [file, setFile] = useState<File | null>(null);
  const [giftID, setGiftID] = useState("0");
  const [title, setTitle] = useState("");
  const [stars, setStars] = useState("50");
  const [convertStars, setConvertStars] = useState("50");
  const [sortOrder, setSortOrder] = useState("0");
  const [enabled, setEnabled] = useState(true);
  const [preview, setPreview] = useState<CommandResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [importError, setImportError] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [bulkBusy, setBulkBusy] = useState(false);
  const [bulkError, setBulkError] = useState("");
  const [pageSize, setPageSize] = useState<PageSize>(20);
  const [page, setPage] = useState(1);

  const [packFile, setPackFile] = useState<File | null>(null);
  const [packPreview, setPackPreview] = useState<CommandResult | null>(null);
  const [packBusy, setPackBusy] = useState(false);
  const [packError, setPackError] = useState("");
  // Bumped after an upload so the shelf above re-reads itself.
  const [packsVersion, setPacksVersion] = useState(0);

  function packUploadForm(confirm: boolean, commandID = "") {
    if (!packFile) throw new Error("Choose a pack .zip file first");
    // Uploading a pack is a routine catalog edit: no reason is asked.
    const form = new FormData();
    form.set("metadata", JSON.stringify({ command_id: commandID, reason: "", confirm }));
    form.set("file", packFile, packFile.name);
    return form;
  }

  async function validatePackUpload() {
    setPackBusy(true); setPackError(""); setPackPreview(null);
    try {
      setPackPreview(await api.uploadGiftPack(packUploadForm(false)));
    } catch (err) {
      setPackError(errorMessage(err));
    } finally { setPackBusy(false); }
  }

  async function confirmPackUpload() {
    if (!packPreview) return;
    setPackBusy(true); setPackError("");
    try {
      await api.uploadGiftPack(packUploadForm(true, packPreview.command_id));
      setPackPreview(null); setPackFile(null);
      setPacksVersion((v) => v + 1);
    } catch (err) {
      setPackError(errorMessage(err));
    } finally { setPackBusy(false); }
  }

  async function load() {
    setError("");
    try {
      setGifts((await api.starGiftCatalog()).rows ?? []);
    } catch (err) {
      setError(errorMessage(err));
    }
  }

  useEffect(() => { void load(); }, []);

  const visibleGifts = useMemo(() => {
    const normalized = query.trim().toLowerCase();
    if (!normalized) return gifts;
    return gifts.filter((gift) =>
      String(gift.GiftID).includes(normalized) ||
      gift.Title.toLowerCase().includes(normalized) ||
      gift.SourceFormat.toLowerCase().includes(normalized)
    );
  }, [gifts, query]);

  useEffect(() => { setPage(1); }, [query, pageSize]);

  const shownGifts = pageOf(visibleGifts, page, pageSize);
  const pagedGifts = shownGifts.rows;

  const allVisibleSelected = pagedGifts.length > 0 && pagedGifts.every((gift) => selected.has(gift.GiftID));

  function toggleSelected(id: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function toggleSelectAllVisible() {
    setSelected((prev) => {
      if (allVisibleSelected) {
        const next = new Set(prev);
        for (const gift of pagedGifts) next.delete(gift.GiftID);
        return next;
      }
      const next = new Set(prev);
      for (const gift of pagedGifts) next.add(gift.GiftID);
      return next;
    });
  }

  // Enabling and disabling gifts are routine catalog edits: no reason asked.
  async function bulkSetEnabled(nextEnabled: boolean) {
    setBulkBusy(true);
    setBulkError("");
    const ids = Array.from(selected);
    let failed = 0;
    for (const id of ids) {
      try {
        await api.action("/api/actions/set-star-gift-catalog-enabled", {
          gift_id: id,
          enabled: nextEnabled,
          reason: "",
          confirm: true
        });
      } catch {
        failed++;
      }
    }
    setBulkBusy(false);
    if (failed > 0) {
      setBulkError(`${failed} of ${ids.length} failed`);
    } else {
      setSelected(new Set());
    }
    await load();
  }

  function uploadForm(confirm: boolean, commandID = "") {
    if (!file) throw new Error("Choose a TGS or Lottie file first");
    const form = new FormData();
    form.set("metadata", JSON.stringify({
      command_id: commandID,
      reason: "",
      confirm,
      gift_id: giftID,
      title: title.trim(),
      stars,
      convert_stars: convertStars,
      enabled,
      sort_order: Number(sortOrder)
    }));
    form.set("file", file, file.name);
    return form;
  }

  async function validateImport() {
    setBusy(true); setImportError(""); setPreview(null);
    try {
      setPreview(await api.createStarGiftCatalogEntry(uploadForm(false)));
    } catch (err) {
      setImportError(errorMessage(err));
    } finally { setBusy(false); }
  }

  async function confirmImport() {
    if (!preview) return;
    setBusy(true); setImportError("");
    try {
      await api.createStarGiftCatalogEntry(uploadForm(true, preview.command_id));
      setPreview(null); setFile(null); setGiftID("0"); setTitle("");
      await load();
      setImportOpen(false);
    } catch (err) {
      setImportError(errorMessage(err));
    } finally { setBusy(false); }
  }

  function startImport() {
    setGiftID("0"); setTitle(""); setStars("50"); setConvertStars("50"); setSortOrder("0");
    setEnabled(true); setFile(null); setPreview(null); setImportError("");
    setImportOpen(true);
  }

  function startRevision(gift: StarGiftCatalogRow) {
    setGiftID(gift.GiftID); setTitle(gift.Title); setStars(String(gift.Stars));
    setConvertStars(String(gift.ConvertStars)); setSortOrder(String(gift.SortOrder)); setEnabled(gift.Enabled);
    setFile(null); setPreview(null); setImportError("");
    setImportOpen(true);
  }

  return (
    <PageFrame title={"Gift catalog"} actions={<>
      <button className="btn primary icon-text" type="button" onClick={startImport}><Plus size={15} /> {"Add gift"}</button>
      <RefreshButton onClick={() => void load()} busy={busy} />
    </>}>
      {error && <Alert>{error}</Alert>}
      <nav className="profile-tabs catalog-tabs" aria-label={"Star gift catalog sections"}>
        <button className={tab === "catalog" ? "active" : ""} type="button" aria-pressed={tab === "catalog"} onClick={() => setTab("catalog")}>
          <Gem size={15} /> {"Catalog"}
        </button>
        <button className={tab === "packs" ? "active" : ""} type="button" aria-pressed={tab === "packs"} onClick={() => setTab("packs")}>
          <PackagePlus size={15} /> {"Gift packs"}
        </button>
      </nav>
      {tab === "catalog" && <>
      <div className="metric-row gift-metrics">
        <Metric label={"Catalog entries"} value={String(gifts.length)} />
        <Metric label={"Enabled"} value={String(gifts.filter((gift) => gift.Enabled).length)} tone="good" />
        <Metric label={"Received gifts"} value={String(gifts.reduce((sum, gift) => sum + Number(gift.ReceivedCount), 0))} />
      </div>
      <QueryPanel>
        <div className="toolbar">
          <label className="searchbox"><Search size={15} /><input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={"Search gift ID, title or format"} aria-label={"Search gifts"} /></label>
        </div>
      </QueryPanel>
      {selected.size > 0 && <div className="gift-bulk-toolbar">
        <span className="gift-bulk-count">{`${selected.size} selected`}</span>
        <button className="btn" type="button" onClick={() => bulkSetEnabled(true)} disabled={bulkBusy}>
          {bulkBusy ? <Loader2 className="spin" size={14} /> : <CheckCircle2 size={14} />} {"Enable selected"}
        </button>
        <button className="btn" type="button" onClick={() => bulkSetEnabled(false)} disabled={bulkBusy}>
          {bulkBusy ? <Loader2 className="spin" size={14} /> : <Pause size={14} />} {"Disable selected"}
        </button>
        <button className="btn" type="button" onClick={() => { setSelected(new Set()); setBulkError(""); }} disabled={bulkBusy}>{"Close"}</button>
        {bulkError && <span className="gift-bulk-error">{bulkError}</span>}
      </div>}
      <div className="table-wrap gift-table-wrap">
        <table className="data-table gift-table">
          <thead><tr><th className="gift-select-col"><input type="checkbox" checked={allVisibleSelected} onChange={toggleSelectAllVisible} aria-label={"Select all visible gifts"} /></th><th>{"Animation file"}</th><th>{"ID / Revision"}</th><th>{"Display title"}</th><th>{"Price / Conversion"}</th><th>{"Source"}</th><th>{"Received gifts"}</th><th>{"Status"}</th><th>{"Updated"}</th><th>{"Actions"}</th></tr></thead>
          <tbody>
            {pagedGifts.map((gift) => (
              <tr className={gift.Enabled ? "" : "gift-row-disabled"} key={gift.GiftID}>
                <td className="gift-select-col"><input type="checkbox" checked={selected.has(gift.GiftID)} onChange={() => toggleSelected(gift.GiftID)} aria-label={`Select gift ${gift.GiftID}`} /></td>
                <td><LottiePreview giftID={gift.GiftID} revision={gift.Revision} compact /></td>
                <td className="mono">{gift.GiftID} / {gift.Revision}</td>
                <td><strong className="gift-table-title">{gift.Title || `Gift #${gift.GiftID}`}</strong><span className="gift-sort-order">{"Sort order"}: {gift.SortOrder}</span></td>
                <td><strong className="gift-table-price">⭐ {gift.Stars}</strong><span className="gift-convert-price">→ {gift.ConvertStars}</span></td>
                <td><Badge>{gift.SourceFormat}</Badge><span className="gift-source-size">{gift.Width}×{gift.Height}</span></td>
                <td>{gift.ReceivedCount}</td>
                <td><Badge tone={gift.Enabled ? "good" : "neutral"}>{gift.Enabled ? "Enabled" : "Disabled"}</Badge></td>
                <td>{formatDate(gift.UpdatedAt)}</td>
                <td><div className="gift-table-actions"><button className="btn compact-btn collectible-button" type="button" onClick={() => setCollectibleGift(gift)}><Gem size={13} />{"Collectible pool"}</button><button className="btn compact-btn" type="button" onClick={() => startRevision(gift)}>{"New revision"}</button><ActionButton compact tier="routine" successMessage={gift.Enabled ? "Gift disabled" : "Gift enabled"} label={gift.Enabled ? "Disable" : "Enable"} path="/api/actions/set-star-gift-catalog-enabled" payload={() => ({ gift_id: gift.GiftID, enabled: !gift.Enabled })} onDone={() => void load()} /></div></td>
              </tr>
            ))}
            {pagedGifts.length === 0 && (
              <tr>
                <td className="empty-cell" colSpan={10}>
                  {query.trim() ? "No gifts match the search." : (
                    <div className="empty-teach">
                      <strong>{"No gifts in the catalog yet"}</strong>
                      <span>{"Add a single gift from a TGS or Lottie animation, or import several at once from a gift pack."}</span>
                      <span className="empty-teach-actions">
                        <button className="btn primary icon-text" type="button" onClick={startImport}><Plus size={15} /> {"Add gift"}</button>
                        <button className="btn icon-text" type="button" onClick={() => setTab("packs")}><PackagePlus size={15} /> {"Go to Gift packs"}</button>
                      </span>
                    </div>
                  )}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {visibleGifts.length > 0 && (
        <Pager
          start={shownGifts.start}
          count={pagedGifts.length}
          total={visibleGifts.length}
          note={visibleGifts.length !== gifts.length ? `${gifts.length} gifts in all` : undefined}
          limit={pageSize}
          onLimit={setPageSize}
          hasPrev={shownGifts.page > 1}
          hasNext={shownGifts.page < shownGifts.pages}
          onPrev={() => setPage(shownGifts.page - 1)}
          onNext={() => setPage(shownGifts.page + 1)}
        />
      )}
      </>}

      {tab === "packs" && <>
      <GiftPacks onImported={() => void load()} reloadKey={packsVersion} />

      <section className="pack-upload">
        <header className="pack-shelf-head">
          <h2>{"Upload a pack"}</h2>
          <span>{"A .zip with pack.json at the root plus the .tgs / Lottie files it lists. Uploading only puts it on the shelf — nothing reaches the catalog until you import it. Guide: "}<code>{"docs/gift-packs.md"}</code></span>
        </header>
        <div className="pack-upload-body">
          <label className={`pack-drop ${packFile ? "has-file" : ""}`}>
            <input type="file" accept=".zip,application/zip" onChange={(e) => { setPackFile(e.target.files?.[0] ?? null); setPackPreview(null); }} />
            <span className="pack-drop-icon"><FileArchive size={26} /></span>
            <strong>{packFile ? packFile.name : "Drop a pack .zip here"}</strong>
            <small>{packFile ? formatBytes(packFile.size) : "or click to choose a file"}</small>
            <span className="btn compact-btn">{packFile ? "Change file" : "Choose file"}</span>
          </label>
          <div className="pack-upload-side">
          <ol className="pack-steps">
            <li className={packFile ? "done" : "active"}>{"Choose the archive"}</li>
            <li className={packPreview ? "done" : packFile ? "active" : ""}>{"Dry run — checks the manifest and every animation"}</li>
            <li className={packPreview ? "active" : ""}>{"Confirm to put it on the shelf"}</li>
          </ol>
          {packError && <Alert>{packError}</Alert>}
          {packPreview && <div className="gift-validation">
            <div className="gift-validation-head"><CheckCircle2 size={17} /><div><strong>{"Validation passed"}</strong><span>{"Review what this pack contains, then confirm to store it."}</span></div></div>
            <pre>{JSON.stringify(packPreview.details, null, 2)}</pre>
          </div>}
          <div className="pack-upload-actions">
            <button className="btn icon-text" type="button" onClick={validatePackUpload} disabled={packBusy || !packFile}>
              {packBusy ? <Loader2 className="spin" size={15} /> : <ShieldCheck size={15} />} {"Dry run"}
            </button>
            <button className="btn primary icon-text" type="button" onClick={confirmPackUpload} disabled={packBusy || !packPreview}>
              <Upload size={15} /> {"Confirm upload"}
            </button>
          </div>
          </div>
        </div>
      </section>
      </>}

      {importOpen && (
        <Modal label={giftID !== "0" ? `New revision of gift #${giftID}` : "Add gift"} onClose={() => setImportOpen(false)} dismissible={!busy} className="command-modal gift-import-modal">
            <ModalHead title={giftID !== "0" ? `New revision of gift #${giftID}` : "Add gift"} onClose={() => setImportOpen(false)} disabled={busy} />
            <div className="command-body gift-import-modal-body">
              <div className="command-steps">
                <div className={`command-step ${file ? "done" : "active"}`}><span>1</span><strong>{"File and details"}</strong></div>
                <div className={`command-step ${preview ? "done" : file ? "active" : ""}`}><span>2</span><strong>{"Check file"}</strong></div>
                <div className={`command-step ${preview ? "active" : ""}`}><span>3</span><strong>{"Confirm import"}</strong></div>
              </div>
              <div className="gift-import-note"><span>{"Upload TGS or plain Lottie JSON. Lottie is normalized and compressed to TGS."}</span><div className="gift-format-chips" aria-label={"Accepted formats"}><span>TGS</span><span>Lottie JSON</span></div></div>
              <label className={`gift-file-picker ${file ? "has-file" : ""}`}>
                <input type="file" accept=".tgs,.json,.lottie,application/json,application/x-tgsticker" onChange={(e) => { setFile(e.target.files?.[0] ?? null); setPreview(null); }} />
                <span className="gift-file-icon"><FileJson2 size={22} /></span>
                <span className="gift-file-copy"><span className="gift-field-label">{"Animation file"}</span><strong>{file ? file.name : "Drop or choose a TGS / Lottie file"}</strong><small>{file ? formatBytes(file.size) : "TGS, JSON or Lottie · validated before import"}</small></span>
                <span className="gift-file-action">{file ? "Change file" : "Choose file"}</span>
              </label>
              <div className="gift-fields-grid">
                <label><span>{"Display title"}</span><input value={title} maxLength={128} placeholder={"e.g. Celebration Star"} onChange={(e) => { setTitle(e.target.value); setPreview(null); }} /></label>
                <label><span>{"Price in Stars"}</span><input type="number" min="1" value={stars} onChange={(e) => { setStars(e.target.value); setPreview(null); }} /></label>
                <label><span>{"Conversion Stars"}</span><input type="number" min="0" value={convertStars} onChange={(e) => { setConvertStars(e.target.value); setPreview(null); }} /></label>
                <label><span>{"Sort order"}</span><input type="number" value={sortOrder} onChange={(e) => { setSortOrder(e.target.value); setPreview(null); }} /></label>
              </div>
              <label className="gift-switch"><input type="checkbox" checked={enabled} onChange={(e) => { setEnabled(e.target.checked); setPreview(null); }} /><span className="gift-switch-track" aria-hidden="true"><span /></span><span>{"Enable after import"}</span></label>
              {importError && <Alert>{importError}</Alert>}
              {preview && <div className="gift-validation"><div className="gift-validation-head"><CheckCircle2 size={17} /><div><strong>{"Validation passed"}</strong><span>{"Review the normalized metadata, then confirm the import."}</span></div></div><pre>{JSON.stringify(preview.details, null, 2)}</pre></div>}
            </div>
            <div className="modal-actions">
              <button className="btn" type="button" onClick={() => setImportOpen(false)} disabled={busy}>{"Cancel"}</button>
              <button className="btn icon-text" type="button" onClick={validateImport} disabled={busy}>{busy ? <Loader2 className="spin" size={15} /> : <ShieldCheck size={15} />}{"Check file"}</button>
              <button className="btn primary icon-text" type="button" onClick={confirmImport} disabled={busy || !preview}><Upload size={15} />{"Confirm import"}</button>
            </div>
        </Modal>
      )}
      {collectibleGift && <GiftCollectiblesModal gift={collectibleGift} onClose={() => setCollectibleGift(null)} onPublished={() => void load()} />}
    </PageFrame>
  );
}
