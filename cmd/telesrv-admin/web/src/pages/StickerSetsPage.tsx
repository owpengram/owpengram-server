import { ArrowsRotateRight, ChevronLeft, ChevronRight, Eye, Magnifier, Picture, Plus } from "@gravity-ui/icons";
import { useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { StickerDocumentPreview } from "../components/StickerDocumentPreview";
import { DataTable, FilterChip, type Column } from "../components/DataTable";
import { Lock, Trash2, Upload } from "../components/icons";
import { Alert, Badge, EmptyRow, PageFrame, SectionHead } from "../components/ui";
import type { StickerPackRow, StickerSetRow } from "../types";
import { CreateStickerSetModal } from "./CreateStickerSetModal";
import { StickerSetPreviewModal } from "./StickerSetPreviewModal";
import { UploadStickerPackModal } from "./UploadStickerPackModal";

type StickerPageSize = 20 | 50 | 100 | "all";
type SetFilter = "official" | "archived" | "packs" | "system";
type StickerPageTab = "sets" | "packs";

// setLock says why a set's title / order / stickers can't be edited here:
// a sticker pack owns it (change the pack, upload a new version), or it is
// a built-in system set. The server refuses those edits too.
function setLock(set: StickerSetRow): string {
  if (set.PackID) return `Set by sticker pack ${set.PackID}. Change it in the pack and upload a new version.`;
  if (set.Kind === "system") return "Built-in system set (part of the system pack). Read-only.";
  return "";
}

function Locked({ value, why }: { value: string; why: string }) {
  return (
    <span className="gif-pack-locked" title={why}>
      <Lock size={12} aria-hidden="true" /> {value}
    </span>
  );
}

// Shared list/manage view for one sticker-set kind ("stickers" or "emoji"):
// the sticker packs installed on the server, then every set. Pack sets and
// (on the Stickers page) the built-in system sets are listed read-only.
export function StickerSetsPage({ kind }: { kind: "stickers" | "emoji" }) {
  const [sets, setSets] = useState<StickerSetRow[]>([]);
  const [packs, setPacks] = useState<StickerPackRow[]>([]);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [pageSize, setPageSize] = useState<StickerPageSize>(50);
  const [filter, setFilter] = useState<SetFilter | null>(null);
  const [page, setPage] = useState(1);
  const [orderDrafts, setOrderDrafts] = useState<Record<string, string>>({});
  const [titleDrafts, setTitleDrafts] = useState<Record<string, string>>({});
  const [previewSet, setPreviewSet] = useState<StickerSetRow | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [tab, setTab] = useState<StickerPageTab>("sets");

  const pageTitle = kind === "emoji" ? "Emoji" : "Stickers";
  const noun = kind === "emoji" ? "emoji" : "sticker";

  async function load() {
    setBusy(true);
    setError("");
    try {
      const [list, packList] = await Promise.all([api.stickerSets(kind), api.stickerPacks(kind)]);
      setSets(list.rows ?? []);
      setPacks(packList.packs ?? []);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => { void load(); }, [kind]);

  const visible = useMemo(() => {
    const normalized = query.trim().toLowerCase();
    const byFilter = sets.filter((set) => {
      switch (filter) {
        case "official": return set.Official;
        case "archived": return set.Archived;
        case "packs": return set.PackID !== "";
        case "system": return set.Kind === "system";
        default: return true;
      }
    });
    if (!normalized) return byFilter;
    return byFilter.filter((set) =>
      String(set.ID).includes(normalized) ||
      set.ShortName.toLowerCase().includes(normalized) ||
      set.Title.toLowerCase().includes(normalized) ||
      set.PackID.toLowerCase().includes(normalized) ||
      set.SystemKey.toLowerCase().includes(normalized)
    );
  }, [sets, query, filter]);

  useEffect(() => { setPage(1); }, [query, pageSize, kind, filter]);

  const totalPages = pageSize === "all" ? 1 : Math.max(1, Math.ceil(visible.length / pageSize));
  const currentPage = Math.min(page, totalPages);
  const paged = useMemo(() => {
    if (pageSize === "all") return visible;
    const start = (currentPage - 1) * pageSize;
    return visible.slice(start, start + pageSize);
  }, [visible, currentPage, pageSize]);
  const rangeStart = paged.length === 0 ? 0 : pageSize === "all" ? 1 : (currentPage - 1) * pageSize + 1;
  const rangeEnd = rangeStart === 0 ? 0 : rangeStart + paged.length - 1;

  const counts = useMemo(() => ({
    total: sets.length,
    official: sets.filter((set) => set.Official).length,
    archived: sets.filter((set) => set.Archived).length,
    packs: sets.filter((set) => set.PackID !== "").length,
    system: sets.filter((set) => set.Kind === "system").length
  }), [sets]);

  const columns: Column<StickerSetRow>[] = [
    {
      key: "title",
      label: "Pack",
      sortValue: (set) => set.Title,
      render: (set) => (
        <span className="cell-identity">
          {set.CoverDocumentID ? (
            <StickerDocumentPreview documentID={set.CoverDocumentID} className="list-thumb" showError={false} />
          ) : (
            <span className="sticker-list-thumb-empty"><Picture width={14} height={14} /></span>
          )}
          {setLock(set) ? <Locked value={set.Title || `#${set.ID}`} why={setLock(set)} /> : <span className="sort-order-editor">
            <input
              className="small-input title-input"
              value={titleDrafts[set.ID] ?? set.Title}
              onChange={(event) => setTitleDrafts((prev) => ({ ...prev, [set.ID]: event.target.value }))}
              aria-label={"Title"}
            />
            {(titleDrafts[set.ID] ?? set.Title) !== set.Title && (
              <ActionButton
                compact
                tone="neutral"
                label={"Save"}
                path="/api/actions/rename-sticker-set"
                payload={() => ({ set_id: set.ID, title: (titleDrafts[set.ID] ?? set.Title).trim() })}
                onDone={() => void load()}
              />
            )}
          </span>}
        </span>
      )
    },
    { key: "short", label: "Short name", className: "mono", sortValue: (set) => set.ShortName, render: (set) => set.ShortName || <span className="muted-cell">—</span> },
    { key: "count", label: noun === "emoji" ? "Emoji" : "Stickers", align: "right", firstDir: "desc", sortValue: (set) => set.Count, render: (set) => set.Count },
    {
      key: "order",
      label: "Order",
      sortValue: (set) => set.SortOrder,
      render: (set) => setLock(set) ? <Locked value={String(set.SortOrder)} why={setLock(set)} /> : (
        <span className="sort-order-editor">
          <input
            type="number"
            className="small-input"
            value={orderDrafts[set.ID] ?? String(set.SortOrder)}
            onChange={(event) => setOrderDrafts((prev) => ({ ...prev, [set.ID]: event.target.value }))}
            aria-label={"Sort order"}
          />
          {(orderDrafts[set.ID] ?? String(set.SortOrder)) !== String(set.SortOrder) && (
            <ActionButton
              compact
              tone="neutral"
              label={"Save"}
              path="/api/actions/set-sticker-set-sort-order"
              payload={() => ({ set_id: set.ID, sort_order: Number(orderDrafts[set.ID] ?? set.SortOrder) })}
              onDone={() => void load()}
            />
          )}
        </span>
      )
    },
    {
      key: "status",
      label: "",
      render: (set) => (
        <span className="cell-badges">
          {set.Kind === "system" && <Badge tone="warn">{set.SystemKey ? `System · ${set.SystemKey}` : "System"}</Badge>}
          {set.PackID && <Badge tone="neutral">{`Pack · ${set.PackID}`}</Badge>}
          {set.Official && <Badge tone="good">{"Official"}</Badge>}
          {set.Archived && <Badge tone="danger">{"Archived"}</Badge>}
          {set.FeaturedHidden && !set.Archived && <Badge tone="neutral">{"Not in Trending"}</Badge>}
        </span>
      )
    },
    {
      key: "actions",
      label: "",
      render: (set) => (
        <span className="gift-table-actions">
          <button className="icon-btn" type="button" onClick={() => setPreviewSet(set)} aria-label={"View pack"} title={"View pack"}>
            <Eye />
          </button>
          {(set.Kind !== "system" || set.Archived) && <ActionButton
            compact
            tone="neutral"
            label={set.Archived ? "Unarchive" : "Archive"}
            path="/api/actions/set-sticker-set-archived"
            payload={() => ({ set_id: set.ID, archived: !set.Archived })}
            onDone={() => void load()}
          />}
          {!setLock(set) && <ActionButton
            compact
            tone="danger"
            label={"Delete"}
            path="/api/actions/delete-sticker-set"
            payload={() => ({ set_id: set.ID })}
            onDone={() => void load()}
          />}
        </span>
      )
    }
  ];

  return (
    <PageFrame
      title={pageTitle}
      actions={
        <>
          {tab === "packs" ? (
            <>
              <ActionButton
                tone="neutral"
                label={"Rescan folder"}
                path="/api/actions/import-sticker-packs"
                payload={() => ({})}
                onDone={() => void load()}
              />
              <button className="btn primary icon-text" type="button" onClick={() => setUploadOpen(true)}>
                <Upload size={15} /> {"Upload pack"}
              </button>
            </>
          ) : (
            <button className="btn icon-text" type="button" onClick={() => setCreateOpen(true)}>
              <Plus /> {`Create ${noun} set`}
            </button>
          )}
          <button className="icon-btn" type="button" aria-label={"Refresh"} title={"Refresh"} onClick={() => void load()} disabled={busy}>
            <ArrowsRotateRight className={busy ? "spin" : undefined} />
          </button>
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="tab-bar" role="tablist" aria-label={`${pageTitle} sections`}>
        {([["sets", "Sets"], ["packs", "Packs"]] as const).map(([key, label]) => (
          <button key={key} className={`tab-btn ${tab === key ? "active" : ""}`} type="button" role="tab" aria-selected={tab === key} onClick={() => setTab(key)}>
            {`${label} (${key === "sets" ? sets.length : packs.length})`}
          </button>
        ))}
      </div>
      {tab === "packs" && <>
        <SectionHead
          title={"Packs"}
          text={`Upload pack checks a pack .zip, previews it and imports its ${noun} sets. The archive is kept in the server's packs folder (TELESRV_STICKER_PACKS_DIR), which is also imported at every start and by Rescan folder. A pack sets its sets' titles, ${noun}s and Trending order, so those are read-only on the Sets tab; Archive (hide from Trending) stays yours.${kind === "stickers" ? " System sets (animated emoji, dice, gifts, status and topic emoji) come from the system pack built into the server (data/system-pack): read-only here, imported at every start and updated with the server." : ""} Ready-made packs: the owpengram-${kind === "emoji" ? "emojipacks" : "stickerpacks"} repository.`}
        />
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{"Pack"}</th>
                <th>{"Version"}</th>
                <th>{"Sets"}</th>
                <th>{"Items"}</th>
                <th>{"Imported"}</th>
                <th>{"Actions"}</th>
              </tr>
            </thead>
            <tbody>
              {packs.map((pack) => (
                <tr key={pack.PackID}>
                  <td>
                    <div>
                      {pack.Name}{pack.Author && <span className="muted-cell">{` by ${pack.Author}`}</span>}
                      {pack.Kind === "system" && <> <Badge tone="warn">{"System"}</Badge></>}
                    </div>
                    <div className="muted-cell mono">{pack.PackID}</div>
                  </td>
                  <td>{pack.Version}</td>
                  <td>{pack.LiveSets < pack.SetCount ? <Badge tone="warn">{`${pack.LiveSets} / ${pack.SetCount}`}</Badge> : pack.SetCount}</td>
                  <td>{pack.ItemCount}</td>
                  <td>
                    <div>{new Date(pack.ImportedAt).toLocaleString()}</div>
                    <div className="muted-cell mono">{pack.Source}</div>
                  </td>
                  <td>
                    {pack.Kind === "system" ? <span className="muted-cell">{"Built in"}</span> : (
                      <ActionButton
                        compact
                        tone="danger"
                        label={"Remove"}
                        icon={<Trash2 size={14} />}
                        path="/api/actions/remove-sticker-pack"
                        payload={() => ({ pack_id: pack.PackID })}
                        onDone={() => void load()}
                      />
                    )}
                  </td>
                </tr>
              ))}
              {packs.length === 0 && <EmptyRow colSpan={6} />}
            </tbody>
          </table>
        </div>
      </>}
      {tab === "sets" && <>
        <SectionHead title={kind === "emoji" ? "Emoji sets" : "Sticker sets"} />
        <div className="list-controls">
          <label className="searchbox">
            <Magnifier />
            <input value={query} onChange={(event) => setQuery(event.target.value)} placeholder={"Search by title, short name or ID"} aria-label={"Search sets"} />
          </label>
          <FilterChip label={"Official"} count={counts.official} active={filter === "official"} onToggle={() => setFilter(filter === "official" ? null : "official")} />
          <FilterChip label={"Archived"} count={counts.archived} active={filter === "archived"} onToggle={() => setFilter(filter === "archived" ? null : "archived")} />
          <FilterChip label={"From packs"} count={counts.packs} active={filter === "packs"} onToggle={() => setFilter(filter === "packs" ? null : "packs")} />
          {kind === "stickers" && <FilterChip label={"System"} count={counts.system} active={filter === "system"} onToggle={() => setFilter(filter === "system" ? null : "system")} />}
        </div>
        <DataTable
          columns={columns}
          rows={paged}
          rowKey={(set) => set.ID}
          onRowClick={(set) => setPreviewSet(set)}
          loading={busy && sets.length === 0}
          empty={query || filter ? "No sets match." : `No ${noun} sets yet. Upload a pack or create a set.`}
        />
        {visible.length > 0 && (
          <div className="table-footer">
            <span>{`${rangeStart}–${rangeEnd} of ${visible.length}${visible.length !== sets.length ? ` (${sets.length} total)` : ""}`}</span>
            <div className="pager">
              <span>{"Rows"}</span>
              <select
                value={String(pageSize)}
                onChange={(event) => setPageSize(event.target.value === "all" ? "all" : (Number(event.target.value) as StickerPageSize))}
                aria-label={"Rows per page"}
              >
                <option value="20">20</option>
                <option value="50">50</option>
                <option value="100">100</option>
                <option value="all">{"All"}</option>
              </select>
              <button className="icon-btn" type="button" aria-label={"Previous page"} onClick={() => setPage((p) => Math.max(1, p - 1))} disabled={currentPage <= 1}>
                <ChevronLeft />
              </button>
              <button className="icon-btn" type="button" aria-label={"Next page"} onClick={() => setPage((p) => Math.min(totalPages, p + 1))} disabled={currentPage >= totalPages}>
                <ChevronRight />
              </button>
            </div>
          </div>
        )}
      </>}
      {previewSet && <StickerSetPreviewModal set={previewSet} onClose={() => setPreviewSet(null)} />}
      {createOpen && <CreateStickerSetModal kind={kind} onClose={() => setCreateOpen(false)} onCreated={() => void load()} />}
      {uploadOpen && <UploadStickerPackModal kind={kind} onClose={() => setUploadOpen(false)} onImported={() => void load()} />}
    </PageFrame>
  );
}
