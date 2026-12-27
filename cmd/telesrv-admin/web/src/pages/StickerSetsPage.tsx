import { ArrowsRotateRight, Eye, Magnifier, Picture, Plus } from "@gravity-ui/icons";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { StickerDocumentPreview } from "../components/StickerDocumentPreview";
import { DataTable, FilterChip, type Column, type SortState } from "../components/DataTable";
import { Lock, Trash2, Upload } from "../components/icons";
import { MenuButton, RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, PageFrame, SectionHead } from "../components/ui";
import { pageOf, sortRows } from "../lib/sortRows";
import { useUrlParam } from "../lib/useUrlParam";
import type { StickerPackRow, StickerSetRow } from "../types";
import { CreateStickerSetModal } from "./CreateStickerSetModal";
import { StickerSetPreviewModal } from "./StickerSetPreviewModal";
import { UploadStickerPackModal } from "./UploadStickerPackModal";
import { formatDateValue } from "../lib/format";

type SetFilter = "official" | "archived" | "packs";
type StickerPageTab = "sets" | "packs";
const STICKER_TABS: readonly StickerPageTab[] = ["sets", "packs"];

// setLock says why a set's title / order / stickers can't be edited here:
// a sticker pack owns it (change the pack, upload a new version). The server
// refuses those edits too. Built-in sets (system pack, frozen-account mark)
// are never listed: the server keeps them out of the admin API.
function setLock(set: StickerSetRow): string {
  if (set.PackID) return `Set by sticker pack ${set.PackID}. Change it in the pack and upload a new version.`;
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
// the sticker packs installed on the server, then every set. Pack sets are
// listed read-only.
export function StickerSetsPage({ kind }: { kind: "stickers" | "emoji" }) {
  const [sets, setSets] = useState<StickerSetRow[]>([]);
  const [packs, setPacks] = useState<StickerPackRow[]>([]);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [pageSize, setPageSize] = useState<PageSize>(50);
  const [sort, setSort] = useState<SortState | undefined>(undefined);
  const [filter, setFilter] = useState<SetFilter | null>(null);
  const [page, setPage] = useState(1);
  const [orderDrafts, setOrderDrafts] = useState<Record<string, string>>({});
  const [titleDrafts, setTitleDrafts] = useState<Record<string, string>>({});
  const [previewSet, setPreviewSet] = useState<StickerSetRow | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  // Kept in the URL (?tab=packs) so a reload or a shared link opens the same tab.
  const [tab, setTab] = useUrlParam<StickerPageTab>("tab", "sets", STICKER_TABS);
  // "Rescan folder" is a routine action started from the header's overflow menu.
  const rescan = useRef<() => void>(() => undefined);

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
        default: return true;
      }
    });
    if (!normalized) return byFilter;
    return byFilter.filter((set) =>
      String(set.ID).includes(normalized) ||
      set.ShortName.toLowerCase().includes(normalized) ||
      set.Title.toLowerCase().includes(normalized) ||
      set.PackID.toLowerCase().includes(normalized)
    );
  }, [sets, query, filter]);

  useEffect(() => { setPage(1); }, [query, pageSize, kind, filter, sort]);

  const counts = useMemo(() => ({
    total: sets.length,
    official: sets.filter((set) => set.Official).length,
    archived: sets.filter((set) => set.Archived).length,
    packs: sets.filter((set) => set.PackID !== "").length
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
                tier="routine"
                label={"Save"}
                successMessage={"Title saved"}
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
              tier="routine"
              label={"Save"}
              successMessage={"Order saved"}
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
          <ActionButton
            compact
            tier="routine"
            successMessage={set.Archived ? "Set unarchived" : "Set archived"}
            label={set.Archived ? "Unarchive" : "Archive"}
            path="/api/actions/set-sticker-set-archived"
            payload={() => ({ set_id: set.ID, archived: !set.Archived })}
            onDone={() => void load()}
          />
          {!setLock(set) && <ActionButton
            compact
            tier="destructive"
            tone="danger"
            label={"Delete"}
            confirmLabel={`Delete ${noun} set`}
            path="/api/actions/delete-sticker-set"
            payload={() => ({ set_id: set.ID })}
            target={{ name: set.Title || `Set #${set.ID}`, detail: `${set.ShortName ? `${set.ShortName} · ` : ""}${set.Count} ${noun}${set.Count === 1 ? "" : "s"}` }}
            consequence={`The set is deleted for everyone: it disappears from people's ${noun} panels and cannot be added again. This cannot be undone.`}
            confirmText={set.ShortName || set.Title || String(set.ID)}
            confirmHint={set.ShortName ? "the set's short name" : "the set's title"}
            onDone={() => void load()}
          />}
        </span>
      )
    }
  ];

  // The whole list is here, so it is sorted before it is cut into pages:
  // a header click orders every set, not just the ones on this page.
  const sorted = useMemo(() => sortRows(visible, columns, sort), [visible, sort]);
  const shown = pageOf(sorted, page, pageSize);

  return (
    <PageFrame
      title={pageTitle}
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
                path="/api/actions/import-sticker-packs"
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
              <Plus /> {`Create ${noun} set`}
            </button>
          )}
          <RefreshButton onClick={() => void load()} busy={busy} />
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
          text={`Upload pack checks a pack .zip, previews it and imports its ${noun} sets. The archive is kept in the server's packs folder (TELESRV_STICKER_PACKS_DIR), which is also imported at every start and by Rescan folder. A pack sets its sets' titles, ${noun}s and Trending order, so those are read-only on the Sets tab; Archive (hide from Trending) stays yours. Ready-made packs: the owpengram-${kind === "emoji" ? "emojipacks" : "stickerpacks"} repository.`}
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
                    </div>
                    <div className="muted-cell mono">{pack.PackID}</div>
                  </td>
                  <td>{pack.Version}</td>
                  <td>{pack.LiveSets < pack.SetCount ? <Badge tone="warn">{`${pack.LiveSets} / ${pack.SetCount}`}</Badge> : pack.SetCount}</td>
                  <td>{pack.ItemCount}</td>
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
                      path="/api/actions/remove-sticker-pack"
                      payload={() => ({ pack_id: pack.PackID })}
                      target={{ name: pack.Name || pack.PackID, detail: `${pack.PackID} · version ${pack.Version} · ${pack.SetCount} set${pack.SetCount === 1 ? "" : "s"}` }}
                      consequence={`Removing the pack deletes its ${pack.SetCount} ${noun} set${pack.SetCount === 1 ? "" : "s"} for everyone. Uploading the pack again brings them back as new sets.`}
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
                      <strong>{`No ${noun} packs installed`}</strong>
                      <span>{`A pack is a .zip with one or more ${noun} sets and their order. Upload one here, or put it in the server's packs folder and rescan.`}</span>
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
        </div>
        <DataTable
          columns={columns}
          rows={shown.rows}
          rowKey={(set) => set.ID}
          onRowClick={(set) => setPreviewSet(set)}
          sort={sort}
          onSort={setSort}
          loading={busy && sets.length === 0}
          empty={query || filter ? "No sets match the search or filter." : (
            <div className="empty-teach">
              <strong>{`No ${noun} sets yet`}</strong>
              <span>{`Sets come from packs: upload a pack on the Packs tab, or create an empty set and add ${noun}s to it.`}</span>
              <button className="btn primary icon-text" type="button" onClick={() => setTab("packs")}>
                <Upload size={15} /> {"Go to Packs"}
              </button>
            </div>
          )}
        />
        {visible.length > 0 && (
          <Pager
            start={shown.start}
            count={shown.rows.length}
            total={visible.length}
            note={visible.length !== sets.length ? `${sets.length} sets in all` : undefined}
            limit={pageSize}
            onLimit={setPageSize}
            hasPrev={shown.page > 1}
            hasNext={shown.page < shown.pages}
            onPrev={() => setPage(shown.page - 1)}
            onNext={() => setPage(shown.page + 1)}
          />
        )}
      </>}
      {previewSet && <StickerSetPreviewModal set={previewSet} onClose={() => setPreviewSet(null)} />}
      {createOpen && <CreateStickerSetModal kind={kind} onClose={() => setCreateOpen(false)} onCreated={() => void load()} />}
      {uploadOpen && <UploadStickerPackModal kind={kind} onClose={() => setUploadOpen(false)} onImported={() => void load()} />}
    </PageFrame>
  );
}
