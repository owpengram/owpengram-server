import { CheckCircle2, FileJson2, Gem, Loader2, Plus, ShieldCheck, Sparkles, Trash2, Upload } from "../components/icons";
import lottie from "lottie-web/build/player/lottie_light_canvas";
import { useEffect, useMemo, useRef, useState } from "react";
import { api, errorMessage } from "../api";
import { Modal, ModalHead } from "../components/Modal";
import { Alert, Badge } from "../components/ui";
import type { CommandResult, StarGiftCatalogRow, StarGiftCollectibleAttributeRow, StarGiftCollectiblePreview } from "../types";

type AnimationData = Record<string, unknown>;
type AnimatedDraft = {
  key: string;
  name: string;
  rarity: string;
  sortOrder: string;
  file: File | null;
  animation: AnimationData | null;
  fileError: string;
};
type BackdropDraft = {
  key: string;
  name: string;
  backdropID: string;
  rarity: string;
  sortOrder: string;
  center: string;
  edge: string;
  pattern: string;
  text: string;
};

let draftSequence = 0;
const nextKey = (kind: string) => `${kind}-${++draftSequence}`;
const backdropPalettes = [
  { center: "#6f5bea", edge: "#34278f", pattern: "#a89df5", text: "#ffffff" },
  { center: "#32a86b", edge: "#17613e", pattern: "#8ee0b3", text: "#ffffff" },
  { center: "#df8d2f", edge: "#8c421e", pattern: "#ffd08a", text: "#ffffff" },
  { center: "#d95878", edge: "#7b2944", pattern: "#f5a1b6", text: "#ffffff" }
];

function rebalanceRarity<T extends { rarity: string }>(rows: T[]): T[] {
  if (!rows.length) return rows;
  const base = Math.floor(1000 / rows.length);
  const remainder = 1000 % rows.length;
  return rows.map((row, index) => ({ ...row, rarity: String(base + (index < remainder ? 1 : 0)) }));
}

const newAnimated = (kind: string, sortOrder: number): AnimatedDraft => ({
  key: nextKey(kind), name: "", rarity: "1", sortOrder: String(sortOrder), file: null, animation: null, fileError: ""
});

function newBackdrop(rows: BackdropDraft[]): BackdropDraft {
  const backdropID = rows.reduce((maximum, row) => {
    const value = Number(row.backdropID);
    return Number.isInteger(value) ? Math.max(maximum, value) : maximum;
  }, 0) + 1;
  const colors = backdropPalettes[rows.length % backdropPalettes.length];
  return { key: nextKey("backdrop"), name: "", backdropID: String(backdropID), rarity: "1", sortOrder: String(rows.length), ...colors };
}

const initialAnimated = (kind: string) => rebalanceRarity([newAnimated(kind, 0), newAnimated(kind, 1)]);
const initialBackdrops = () => {
  const first = newBackdrop([]);
  return rebalanceRarity([first, newBackdrop([first])]);
};

function AnimationPreview({ data, compact = false }: { data: AnimationData; compact?: boolean }) {
  const host = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!host.current) return;
    const player = lottie.loadAnimation({ container: host.current, renderer: "canvas", loop: true, autoplay: true, animationData: structuredClone(data) });
    return () => player.destroy();
  }, [data]);
  return <div className={`collectible-animation ${compact ? "compact" : ""}`} ref={host} />;
}

function RemoteAnimation({ giftID, attribute }: { giftID: string; attribute: StarGiftCollectibleAttributeRow }) {
  const [data, setData] = useState<AnimationData | null>(null);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    let cancelled = false;
    setFailed(false);
    api.giftCollectibleAnimation(giftID, attribute.kind as "model" | "pattern", attribute.id)
      .then((value) => { if (!cancelled) setData(value); })
      .catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; };
  }, [giftID, attribute.id, attribute.kind]);
  if (failed) return <div className="collectible-animation compact failed">!</div>;
  if (!data) return <div className="collectible-animation compact loading"><Loader2 className="spin" size={15} /></div>;
  return <AnimationPreview data={data} compact />;
}

async function parseAnimationFile(file: File): Promise<AnimationData> {
  const bytes = new Uint8Array(await file.arrayBuffer());
  let raw: Uint8Array = bytes;
  if (bytes.length >= 2 && bytes[0] === 0x1f && bytes[1] === 0x8b) {
    if (!("DecompressionStream" in window)) throw new Error("This browser cannot preview TGS files");
    const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"));
    raw = new Uint8Array(await new Response(stream).arrayBuffer());
  }
  const parsed: unknown = JSON.parse(new TextDecoder().decode(raw));
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) throw new Error("Invalid Lottie JSON");
  return parsed as AnimationData;
}

const colorNumber = (value: string) => Number.parseInt(value.replace("#", ""), 16);
const rarityLabel = (attribute: StarGiftCollectibleAttributeRow) => attribute.rarity_kind === "permille" ? `${attribute.rarity_permille}‰` : attribute.rarity_kind;

const collectibleGroupLabels: Record<"models" | "patterns", string> = {
  models: "Models",
  patterns: "Patterns"
};

const collectibleAttributeLabels: Record<"model" | "pattern" | "backdrop", string> = {
  model: "Model",
  pattern: "Pattern",
  backdrop: "Backdrop"
};

const collectibleColorLabels: Record<"center" | "edge" | "pattern" | "text", string> = {
  center: "Center",
  edge: "Edge",
  pattern: "Pattern",
  text: "Text"
};

export function GiftCollectiblesModal({ gift, onClose, onPublished }: { gift: StarGiftCatalogRow; onClose: () => void; onPublished: () => void }) {
  const [active, setActive] = useState<StarGiftCollectiblePreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [preview, setPreview] = useState<CommandResult | null>(null);
  const [upgradeStars, setUpgradeStars] = useState("100");
  const [supplyTotal, setSupplyTotal] = useState("1000");
  const [slugPrefix, setSlugPrefix] = useState(`gift-${gift.GiftID}`);
  const [reason, setReason] = useState("");
  const [models, setModels] = useState<AnimatedDraft[]>(() => initialAnimated("model"));
  const [patterns, setPatterns] = useState<AnimatedDraft[]>(() => initialAnimated("pattern"));
  const [backdrops, setBackdrops] = useState<BackdropDraft[]>(initialBackdrops);

  useEffect(() => {
    let cancelled = false;
    api.giftCollectibles(gift.GiftID).then((value) => {
      if (cancelled) return;
      setActive(value);
      if (value.found) {
        setUpgradeStars(String(value.upgrade_stars ?? 100));
        setSupplyTotal(String(value.supply_total ?? 1000));
        setSlugPrefix(value.slug_prefix ?? `gift-${gift.GiftID}`);
      }
    }).catch((err) => setError(errorMessage(err))).finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [gift.GiftID]);

  const rarityTotals = useMemo(() => ({
    models: models.reduce((sum, value) => sum + Number(value.rarity || 0), 0),
    patterns: patterns.reduce((sum, value) => sum + Number(value.rarity || 0), 0),
    backdrops: backdrops.reduce((sum, value) => sum + Number(value.rarity || 0), 0)
  }), [models, patterns, backdrops]);

  const invalidate = () => setPreview(null);
  const updateAnimated = (kind: "models" | "patterns", key: string, patch: Partial<AnimatedDraft>) => {
    const setter = kind === "models" ? setModels : setPatterns;
    setter((rows) => rows.map((row) => row.key === key ? { ...row, ...patch } : row));
    invalidate();
  };

  async function chooseFile(kind: "models" | "patterns", row: AnimatedDraft, file: File | null) {
    updateAnimated(kind, row.key, { file, animation: null, fileError: "" });
    if (!file) return;
    try {
      const animation = await parseAnimationFile(file);
      updateAnimated(kind, row.key, { animation, fileError: "" });
    } catch (err) {
      updateAnimated(kind, row.key, { animation: null, fileError: errorMessage(err) });
    }
  }

  function buildForm(confirm: boolean, commandID = "") {
    if (!reason.trim()) throw new Error("Enter a reason first: it goes to the audit log.");
    if (models.length < 2 || patterns.length < 2 || backdrops.length < 2) throw new Error("Models, patterns, and backdrops must each contain at least two attributes.");
    const backdropIDs = backdrops.map((row) => Number(row.backdropID));
    if (new Set(backdropIDs).size !== backdropIDs.length) throw new Error("Backdrop IDs must be unique within the pool.");
    for (const row of [...models, ...patterns]) if (!row.file) throw new Error("Every model and pattern needs a TGS or Lottie file.");
    const form = new FormData();
    const animatedMetadata = (rows: AnimatedDraft[]) => rows.map((row) => ({ name: row.name.trim(), rarity_permille: Number(row.rarity), sort_order: Number(row.sortOrder), file_key: row.key }));
    form.set("metadata", JSON.stringify({
      command_id: commandID, reason: reason.trim(), confirm,
      gift_id: gift.GiftID,
      upgrade_stars: upgradeStars, supply_total: Number(supplyTotal), slug_prefix: slugPrefix.trim().toLowerCase(),
      models: animatedMetadata(models), patterns: animatedMetadata(patterns),
      backdrops: backdrops.map((row) => ({
        name: row.name.trim(), backdrop_id: Number(row.backdropID), rarity_permille: Number(row.rarity), sort_order: Number(row.sortOrder),
        center_color: colorNumber(row.center), edge_color: colorNumber(row.edge), pattern_color: colorNumber(row.pattern), text_color: colorNumber(row.text)
      }))
    }));
    for (const row of [...models, ...patterns]) form.set(row.key, row.file as File, (row.file as File).name);
    return form;
  }

  async function validate() {
    setBusy(true); setError(""); setPreview(null);
    try { setPreview(await api.publishGiftCollectibles(buildForm(false))); }
    catch (err) { setError(errorMessage(err)); }
    finally { setBusy(false); }
  }

  async function publish() {
    if (!preview) return;
    setBusy(true); setError("");
    try {
      await api.publishGiftCollectibles(buildForm(true, preview.command_id));
      onPublished(); onClose();
    } catch (err) { setError(errorMessage(err)); }
    finally { setBusy(false); }
  }

  const renderAnimatedRows = (kind: "models" | "patterns", rows: AnimatedDraft[], setRows: (rows: AnimatedDraft[]) => void) => (
    <section className="collectible-section">
      <div className="collectible-section-head">
        <div><strong>{collectibleGroupLabels[kind]}</strong><span>{"Permille values are relative regular-upgrade weights; their total does not need to equal 1000."}</span></div>
        <div className="collectible-section-tools"><Badge tone={rarityTotals[kind] > 0 ? "good" : "neutral"}>{rarityTotals[kind]}‰</Badge><button className="btn compact-btn" type="button" onClick={() => { setRows(rebalanceRarity([...rows, newAnimated(kind === "models" ? "model" : "pattern", rows.length)])); invalidate(); }}><Plus size={13} />{"Add"}</button></div>
      </div>
      <div className="collectible-rows">
        {rows.map((row, index) => <div className="collectible-row animated" key={row.key}>
          <div className="collectible-row-index">{index + 1}</div>
          <label><span>{"Name"}</span><input value={row.name} maxLength={128} onChange={(e) => updateAnimated(kind, row.key, { name: e.target.value })} /></label>
          <label><span>{"Rarity ‰"}</span><input type="number" min="1" max="1000" value={row.rarity} onChange={(e) => updateAnimated(kind, row.key, { rarity: e.target.value })} /></label>
          <label><span>{"Sort order"}</span><input type="number" value={row.sortOrder} onChange={(e) => updateAnimated(kind, row.key, { sortOrder: e.target.value })} /></label>
          <label className="collectible-file"><span>{"Animation file"}</span><input type="file" accept=".tgs,.json,.lottie,application/json,application/x-tgsticker" onChange={(e) => void chooseFile(kind, row, e.target.files?.[0] ?? null)} /><em><FileJson2 size={13} />{row.file?.name ?? "Choose file"}</em></label>
          <div className="collectible-inline-preview">{row.animation ? <AnimationPreview data={row.animation} compact /> : <Sparkles size={16} />}</div>
          <button className="icon-btn danger" type="button" disabled={rows.length <= 2} onClick={() => { setRows(rebalanceRarity(rows.filter((value) => value.key !== row.key))); invalidate(); }} aria-label={"Remove attribute"}><Trash2 size={14} /></button>
          {row.fileError && <span className="collectible-file-error">{row.fileError}</span>}
        </div>)}
      </div>
    </section>
  );

  // Publishing is not a routine edit: the revision is immutable and becomes
  // the pool every future upgrade of this gift draws from, so it keeps its
  // check-then-publish steps and the audit reason the server requires.
  return (
    <Modal label={`Collectible pool for ${gift.Title || `gift #${gift.GiftID}`}`} onClose={onClose} dismissible={!busy} className="command-modal collectible-modal">
      <ModalHead title={"Collectible pool"} sub={`${gift.Title || `Gift #${gift.GiftID}`} · gift #${gift.GiftID}`} onClose={onClose} disabled={busy} />
      <div className="command-body collectible-modal-body">
        {loading ? <div className="collectible-loading"><Loader2 className="spin" />{"Loading"}</div> : active?.found ? <section className="collectible-active">
          <div className="collectible-active-head"><div><Gem size={18} /><div><strong>{`Published revision ${active.revision ?? 0}`}</strong><span>{active.slug_prefix} · ⭐ {active.upgrade_stars} · {active.issued} / {active.supply_total}</span></div></div><Badge tone="good">{"Published"}</Badge></div>
          <div className="collectible-active-grid">
            {[...(active.models ?? []), ...(active.patterns ?? [])].map((attribute) => <article key={`${attribute.kind}-${attribute.id}`}><RemoteAnimation giftID={gift.GiftID} attribute={attribute} /><div><strong>{attribute.name}{attribute.crafted && <Badge>crafted</Badge>}</strong><span>{collectibleAttributeLabels[attribute.kind]} · {rarityLabel(attribute)}</span></div></article>)}
            {(active.backdrops ?? []).map((attribute) => <article key={`backdrop-${attribute.id}`}><div className="collectible-backdrop-preview" style={{ background: `radial-gradient(circle, #${(attribute.center_color ?? 0).toString(16).padStart(6, "0")}, #${(attribute.edge_color ?? 0).toString(16).padStart(6, "0")})`, color: `#${(attribute.text_color ?? 0xffffff).toString(16).padStart(6, "0")}` }}>Aa</div><div><strong>{attribute.name}</strong><span>{"Backdrop"} · {rarityLabel(attribute)}</span></div></article>)}
          </div>
        </section> : <div className="collectible-empty"><Gem size={22} /><div><strong>{"No collectible pool published"}</strong><span>{"Publish models, patterns and backdrops to enable upgrades."}</span></div></div>}

        <section className="collectible-definition">
          <div className="collectible-definition-head"><div><strong>{"Publish a new immutable revision"}</strong><span>{"Check pool tests every file and rarity total before anything is published. A published revision cannot be edited: it becomes the pool every future upgrade of this gift draws from."}</span></div><div className="gift-format-chips"><span>TGS</span><span>Lottie JSON</span></div></div>
          <div className="gift-fields-grid collectible-main-fields">
            <label><span>{"Upgrade price in Stars"}</span><input type="number" min="0" value={upgradeStars} onChange={(e) => { setUpgradeStars(e.target.value); invalidate(); }} /></label>
            <label><span>{"Unique supply"}</span><input type="number" min="1" value={supplyTotal} onChange={(e) => { setSupplyTotal(e.target.value); invalidate(); }} /></label>
            <label><span>{"Public slug prefix"}</span><input value={slugPrefix} maxLength={48} onChange={(e) => { setSlugPrefix(e.target.value.toLowerCase()); invalidate(); }} /></label>
            <label><span>{"Reason (goes to the audit log)"}</span><input value={reason} maxLength={1000} placeholder={"e.g. Winter collection launch"} onChange={(e) => setReason(e.target.value)} /></label>
          </div>
          {renderAnimatedRows("models", models, setModels)}
          {renderAnimatedRows("patterns", patterns, setPatterns)}
          <section className="collectible-section">
            <div className="collectible-section-head"><div><strong>{"Backdrops"}</strong><span>{"Colors are stored as 24-bit RGB values."}</span></div><div className="collectible-section-tools"><Badge tone={rarityTotals.backdrops > 0 ? "good" : "neutral"}>{rarityTotals.backdrops}‰</Badge><button className="btn compact-btn" type="button" onClick={() => { setBackdrops(rebalanceRarity([...backdrops, newBackdrop(backdrops)])); invalidate(); }}><Plus size={13} />{"Add"}</button></div></div>
            <div className="collectible-rows">{backdrops.map((row, index) => <div className="collectible-row backdrop" key={row.key}>
              <div className="collectible-row-index">{index + 1}</div>
              <label><span>{"Name"}</span><input value={row.name} maxLength={128} onChange={(e) => { setBackdrops(backdrops.map((value) => value.key === row.key ? { ...value, name: e.target.value } : value)); invalidate(); }} /></label>
              <label><span>{"Backdrop ID"}</span><input type="number" min="0" value={row.backdropID} onChange={(e) => { setBackdrops(backdrops.map((value) => value.key === row.key ? { ...value, backdropID: e.target.value } : value)); invalidate(); }} /></label>
              <label><span>{"Rarity ‰"}</span><input type="number" min="1" max="1000" value={row.rarity} onChange={(e) => { setBackdrops(backdrops.map((value) => value.key === row.key ? { ...value, rarity: e.target.value } : value)); invalidate(); }} /></label>
              <label><span>{"Sort order"}</span><input type="number" value={row.sortOrder} onChange={(e) => { setBackdrops(backdrops.map((value) => value.key === row.key ? { ...value, sortOrder: e.target.value } : value)); invalidate(); }} /></label>
              {(["center", "edge", "pattern", "text"] as const).map((field) => <label className="collectible-color" key={field}><span>{collectibleColorLabels[field]}</span><input type="color" value={row[field]} onChange={(e) => { setBackdrops(backdrops.map((value) => value.key === row.key ? { ...value, [field]: e.target.value } : value)); invalidate(); }} /></label>)}
              <div className="collectible-backdrop-preview" style={{ background: `radial-gradient(circle, ${row.center}, ${row.edge})`, color: row.text }}>Aa</div>
              <button className="icon-btn danger" type="button" disabled={backdrops.length <= 2} onClick={() => { setBackdrops(rebalanceRarity(backdrops.filter((value) => value.key !== row.key))); invalidate(); }} aria-label={"Remove attribute"}><Trash2 size={14} /></button>
            </div>)}</div>
          </section>
        </section>
        {error && <Alert>{error}</Alert>}
        {preview && <div className="gift-validation"><div className="gift-validation-head"><CheckCircle2 size={17} /><div><strong>{"Attribute pool is valid"}</strong><span>{"Review the normalized assets, then publish this immutable revision."}</span></div></div><pre>{JSON.stringify(preview.details, null, 2)}</pre></div>}
      </div>
      <div className="modal-actions">
        <button className="btn" type="button" onClick={onClose} disabled={busy}>{"Cancel"}</button>
        <button className="btn icon-text" type="button" onClick={validate} disabled={busy}>{busy ? <Loader2 className="spin" size={15} /> : <ShieldCheck size={15} />}{"Check pool"}</button>
        <button className="btn primary icon-text" type="button" onClick={publish} disabled={busy || !preview}><Upload size={15} />{"Publish revision"}</button>
      </div>
    </Modal>
  );
}
