import { ArrowDown, ArrowUp, ArrowRotateLeft, Eye, EyeSlash, Pencil, Picture, Plus, Palette, TrashBin } from "@gravity-ui/icons";
import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { Loader2, Upload, X } from "../components/icons";
import { MenuButton, RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { permissionContentManage, useCan } from "../permissions";
import type { GalleryWallpaper, WallpaperGalleryResponse, WallpaperLook } from "../types";

// The server's wallpaper gallery: the list clients show under "Choose a
// wallpaper" (account.getWallPapers). Until the first change it is the
// built-in default set; any change turns it into this server's own list.
// Hidden and deleted wallpapers keep working for people who already use
// them -- they only leave the gallery.

const ROTATIONS = [0, 45, 90, 135, 180, 225, 270, 315];

function hex(color: number): string {
  return `#${(color & 0xffffff).toString(16).padStart(6, "0")}`;
}

function parseHex(value: string): number {
  return parseInt(value.replace("#", ""), 16) & 0xffffff;
}

// Approximates the client rendering: 1 colour = solid, 2 = linear gradient
// along the rotation (0 = top to bottom), 3-4 = freeform, drawn here as
// soft corner blobs.
function backgroundOf(look: WallpaperLook): string {
  const colors = (look.colors ?? []).map(hex);
  if (colors.length === 0) return "var(--panel-strong)";
  if (colors.length === 1) return colors[0];
  if (colors.length === 2) return `linear-gradient(${180 + (look.rotation ?? 0)}deg, ${colors[0]}, ${colors[1]})`;
  const corners = ["0% 0%", "100% 30%", "0% 100%", "100% 100%"];
  return colors
    .map((color, index) => `radial-gradient(circle at ${corners[index]}, ${color} 0%, transparent 70%)`)
    .concat(colors[0])
    .join(", ");
}

function WallpaperPreview({ wallpaper, look }: { wallpaper: GalleryWallpaper; look: WallpaperLook }) {
  const [broken, setBroken] = useState(false);
  const thumb = wallpaper.has_thumb && !broken ? api.wallpaperThumbURL(wallpaper.id) : "";
  if (wallpaper.pattern) {
    const intensity = look.intensity ?? 50;
    const strength = Math.min(100, Math.abs(intensity)) / 100;
    if (intensity < 0) {
      // Dark pattern mode: black background, the gradient shows through
      // the pattern.
      const mask: CSSProperties = thumb
        ? { WebkitMaskImage: `url("${thumb}")`, maskImage: `url("${thumb}")`, WebkitMaskSize: "cover", maskSize: "cover" }
        : {};
      return (
        <div className="wallpaper-preview" style={{ background: "#000" }}>
          <div className="wallpaper-preview-layer" style={{ background: backgroundOf(look), opacity: strength, ...mask }} />
        </div>
      );
    }
    return (
      <div className="wallpaper-preview" style={{ background: backgroundOf(look) }}>
        {thumb && <img className="wallpaper-preview-layer pattern" src={thumb} alt="" style={{ opacity: strength }} onError={() => setBroken(true)} />}
      </div>
    );
  }
  if (wallpaper.kind === "fill" || !thumb) {
    return <div className="wallpaper-preview" style={{ background: backgroundOf(look) }} />;
  }
  return (
    <div className="wallpaper-preview">
      <img className={`wallpaper-preview-layer ${look.blur ? "blurred" : ""}`} src={thumb} alt="" onError={() => setBroken(true)} />
    </div>
  );
}

// wallpaperTitle names a card: its slug when it has one (every built-in
// wallpaper does), else what kind of wallpaper it is.
export function wallpaperTitle(wallpaper: GalleryWallpaper): string {
  return wallpaper.slug?.trim() || kindLabel(wallpaper);
}

function kindLabel(wallpaper: GalleryWallpaper): string {
  if (wallpaper.kind === "image") return "Uploaded";
  if (wallpaper.kind === "fill") return (wallpaper.look.colors?.length ?? 0) > 1 ? "Gradient" : "Solid colour";
  if (wallpaper.pattern) return "Pattern";
  if (!wallpaper.document_id) return (wallpaper.look.colors?.length ?? 0) > 1 ? "Gradient" : "Solid colour";
  return "Image";
}

export function WallpapersPage() {
  const canManage = useCan(permissionContentManage);
  const [data, setData] = useState<WallpaperGalleryResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [uploadOpen, setUploadOpen] = useState(false);
  const [fillOpen, setFillOpen] = useState(false);
  const [editing, setEditing] = useState<GalleryWallpaper | null>(null);
  // The reset dialog belongs to an ActionButton whose trigger is the
  // "Reset to defaults" item of the header's overflow menu.
  const openReset = useRef<() => void>(() => undefined);

  async function load() {
    setBusy(true);
    setError("");
    try {
      setData(await api.wallpaperGallery());
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => { void load(); }, []);

  const wallpapers = data?.wallpapers ?? [];
  const counts = useMemo(() => ({
    shown: wallpapers.filter((wp) => !wp.hidden).length,
    hidden: wallpapers.filter((wp) => wp.hidden).length,
    own: wallpapers.filter((wp) => wp.kind !== "seed").length
  }), [wallpapers]);
  const full = data ? wallpapers.length >= data.max : true;

  // Quick actions (show/hide, move) skip the reason prompt: they are
  // trivially undone, and the audit log still records each one.
  async function quick(path: string, payload: Record<string, unknown>, reason: string) {
    setBusy(true);
    setError("");
    try {
      await api.action(path, { ...payload, command_id: "", reason, confirm: true });
      await load();
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
    }
  }

  function move(index: number, delta: number) {
    const target = index + delta;
    if (target < 0 || target >= wallpapers.length) return;
    const ids = wallpapers.map((wp) => wp.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    void quick("/api/actions/reorder-gallery-wallpapers", { ids }, "Reorder wallpaper gallery");
  }

  const overflow = [
    ...(canManage
      ? [{ label: "Add colour wallpaper", icon: <Palette width={15} height={15} />, onSelect: () => setFillOpen(true), disabled: full }]
      : []),
    ...(canManage && data?.customized
      ? [{ label: "Reset to defaults", icon: <ArrowRotateLeft width={15} height={15} />, onSelect: () => openReset.current(), danger: true }]
      : [])
  ];

  return (
    <PageFrame
      title={"Wallpapers"}
      actions={
        <>
          {canManage && (
            <button className="btn primary icon-text" type="button" onClick={() => setUploadOpen(true)} disabled={full}>
              <Plus width={15} height={15} /> {"Upload wallpaper"}
            </button>
          )}
          {overflow.length > 0 && <MenuButton label={"More wallpaper actions"} items={overflow} />}
          <RefreshButton onClick={() => void load()} busy={busy} />
          {canManage && data?.customized && (
            <ActionButton
              tier="destructive"
              label={"Reset to defaults"}
              confirmLabel={"Reset gallery"}
              path="/api/actions/reset-wallpaper-gallery"
              payload={() => ({})}
              target={{ name: "Wallpaper gallery", detail: `${wallpapers.length} wallpapers, ${counts.own} added on this server` }}
              consequence={"The gallery goes back to the built-in default set. Wallpapers added on this server leave the gallery; people already using one keep it."}
              confirmText={"reset"}
              onDone={() => void load()}
              renderTrigger={(open) => {
                openReset.current = open;
                return null;
              }}
            />
          )}
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"Shown"} value={String(counts.shown)} loading={!data && busy} />
        <Metric label={"Hidden"} value={String(counts.hidden)} loading={!data && busy} />
        <Metric label={"Added on this server"} value={String(counts.own)} loading={!data && busy} />
      </div>
      <p className="wallpaper-note">
        {"Changes reach clients the next time they open the wallpaper list. Hidden and deleted wallpapers stay working for chats and people already using them. "}
        {data && !data.customized && "This server still shows the built-in default set; the first change turns it into this server's own list."}
      </p>
      <div className="wallpaper-grid">
        {wallpapers.map((wp, index) => {
          const title = wallpaperTitle(wp);
          return (
            <article className={`wallpaper-card ${wp.hidden ? "is-hidden" : ""}`} key={wp.id}>
              <WallpaperPreview wallpaper={wp} look={wp.look} />
              <div className="wallpaper-card-title" title={title}>{title}</div>
              <div className="wallpaper-card-meta">
                {wp.slug && <span className="wallpaper-card-kind">{kindLabel(wp)}</span>}
                {wp.look.dark && <Badge>{"Dark"}</Badge>}
                {wp.hidden && <Badge tone="warn">{"Hidden"}</Badge>}
              </div>
              {canManage && (
                <div className="wallpaper-card-actions">
                  <button className="icon-btn" type="button" title={"Move earlier"} aria-label={`Move ${title} earlier`} disabled={busy || index === 0} onClick={() => move(index, -1)}>
                    <ArrowUp width={14} height={14} />
                  </button>
                  <button className="icon-btn" type="button" title={"Move later"} aria-label={`Move ${title} later`} disabled={busy || index === wallpapers.length - 1} onClick={() => move(index, 1)}>
                    <ArrowDown width={14} height={14} />
                  </button>
                  <button
                    className="icon-btn"
                    type="button"
                    title={wp.hidden ? "Show in the gallery" : "Hide from the gallery"}
                    aria-label={wp.hidden ? `Show ${title} in the gallery` : `Hide ${title} from the gallery`}
                    disabled={busy}
                    onClick={() => void quick("/api/actions/set-gallery-wallpaper-hidden", { id: wp.id, hidden: !wp.hidden }, wp.hidden ? "Show gallery wallpaper" : "Hide gallery wallpaper")}
                  >
                    {wp.hidden ? <Eye width={14} height={14} /> : <EyeSlash width={14} height={14} />}
                  </button>
                  {(wp.kind !== "seed" || wp.pattern || !wp.document_id) && (
                    <button className="icon-btn" type="button" title={"Edit look"} aria-label={`Edit the look of ${title}`} disabled={busy} onClick={() => setEditing(wp)}>
                      <Pencil width={14} height={14} />
                    </button>
                  )}
                  <ActionButton
                    tier="destructive"
                    label={"Delete wallpaper"}
                    path="/api/actions/delete-gallery-wallpaper"
                    payload={() => ({ id: wp.id })}
                    target={{ name: title, detail: kindLabel(wp) }}
                    consequence={"It leaves the gallery for good. Chats and people already using it keep it."}
                    onDone={() => void load()}
                    renderTrigger={(open, disabled) => (
                      <MenuButton
                        label={`More actions for ${title}`}
                        className="icon-btn wallpaper-card-more"
                        items={[{ label: "Delete", icon: <TrashBin width={15} height={15} />, danger: true, disabled: disabled || busy, onSelect: open }]}
                      />
                    )}
                  />
                </div>
              )}
            </article>
          );
        })}
        {data && wallpapers.length === 0 && (
          <div className="wallpaper-empty"><Picture width={20} height={20} /> {"The gallery is empty: clients show only the wallpapers people saved themselves."}</div>
        )}
      </div>
      {uploadOpen && data && <UploadWallpaperModal maxBytes={data.max_upload_bytes} onClose={() => setUploadOpen(false)} onDone={() => void load()} />}
      {fillOpen && <LookModal mode={{ kind: "fill" }} onClose={() => setFillOpen(false)} onDone={() => void load()} />}
      {editing && <LookModal mode={{ kind: "edit", wallpaper: editing }} onClose={() => setEditing(null)} onDone={() => void load()} />}
    </PageFrame>
  );
}

function ModalShell({ title, sub, busy, onClose, children, footer }: {
  title: string;
  sub?: string;
  busy: boolean;
  onClose: () => void;
  children: ReactNode;
  footer: ReactNode;
}) {
  return (
    <Modal label={title} onClose={onClose} dismissible={!busy} className="command-modal">
      <ModalHead title={title} sub={sub} onClose={onClose} disabled={busy} />
      <div className="command-body">{children}</div>
      <div className="modal-actions">{footer}</div>
    </Modal>
  );
}

function UploadWallpaperModal({ maxBytes, onClose, onDone }: { maxBytes: number; onClose: () => void; onDone: () => void }) {
  const [file, setFile] = useState<File | null>(null);
  const [previewURL, setPreviewURL] = useState<string | null>(null);
  const [dark, setDark] = useState(false);
  const [blur, setBlur] = useState(false);
  const [motion, setMotion] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => () => { if (previewURL) URL.revokeObjectURL(previewURL); }, [previewURL]);

  function pick(picked: File | null) {
    setError("");
    if (picked && picked.size > maxBytes) {
      setError(`The image is larger than ${Math.round(maxBytes / (1 << 20))} MB.`);
      picked = null;
    }
    setFile(picked);
    setPreviewURL(picked ? URL.createObjectURL(picked) : null);
  }

  async function submit() {
    if (!file) {
      setError("Choose a JPEG or PNG image.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const form = new FormData();
      form.set("metadata", JSON.stringify({ command_id: "", reason: "", confirm: true, kind: "image", look: { dark, blur, motion } }));
      form.set("file", file, file.name);
      await api.createGalleryWallpaper(form);
      onDone();
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <ModalShell
      title={"Upload wallpaper"}
      busy={busy}
      onClose={onClose}
      footer={
        <>
          <button className="btn" type="button" onClick={onClose} disabled={busy}>{"Cancel"}</button>
          <button className="btn primary icon-text" type="button" onClick={submit} disabled={busy || !file}>
            {busy ? <Loader2 className="spin" size={15} /> : <Upload size={15} />}
            {"Upload"}
          </button>
        </>
      }
    >
      <label className={`gift-file-picker ${file ? "has-file" : ""}`}>
        <input type="file" accept=".jpg,.jpeg,.png,image/jpeg,image/png" onChange={(event) => pick(event.target.files?.[0] ?? null)} />
        <span className="gift-file-copy">
          <span className="gift-field-label">{"Image"}</span>
          <strong>{file ? file.name : `JPEG or PNG, up to ${Math.round(maxBytes / (1 << 20))} MB; portrait works best (e.g. 1440 x 2960)`}</strong>
        </span>
        <span className="gift-file-action">{file ? "Change file" : "Choose file"}</span>
      </label>
      {previewURL && (
        <div className="wallpaper-upload-preview">
          <img src={previewURL} alt="" style={blur ? { filter: "blur(6px)" } : undefined} />
        </div>
      )}
      <div className="wallpaper-checks">
        <label><input type="checkbox" checked={dark} onChange={(event) => setDark(event.target.checked)} /> {"Dark wallpaper"}</label>
        <label><input type="checkbox" checked={blur} onChange={(event) => setBlur(event.target.checked)} /> {"Blurred"}</label>
        <label><input type="checkbox" checked={motion} onChange={(event) => setMotion(event.target.checked)} /> {"Motion (parallax)"}</label>
      </div>
      {error && <Alert>{error}</Alert>}
    </ModalShell>
  );
}

type LookMode = { kind: "fill" } | { kind: "edit"; wallpaper: GalleryWallpaper };

// LookModal adds a solid/gradient wallpaper, or edits the look of an
// existing one: colours and rotation for colour and pattern wallpapers,
// pattern intensity, dark flag, blur/motion for images.
function LookModal({ mode, onClose, onDone }: { mode: LookMode; onClose: () => void; onDone: () => void }) {
  const wallpaper = mode.kind === "edit" ? mode.wallpaper : null;
  const initial: WallpaperLook = wallpaper?.look ?? { dark: false, colors: [0x7bb6f0, 0x3a6fd8], rotation: 0 };
  const colored = !wallpaper || wallpaper.kind === "fill" || wallpaper.pattern || (wallpaper.kind === "seed" && !wallpaper.document_id);
  const isImage = !!wallpaper && !colored;
  const [dark, setDark] = useState(initial.dark);
  const [colors, setColors] = useState<number[]>(initial.colors?.length ? initial.colors : [0x7bb6f0]);
  const [rotation, setRotation] = useState(initial.rotation ?? 0);
  const [intensity, setIntensity] = useState(initial.intensity ?? 50);
  const [blur, setBlur] = useState(initial.blur ?? false);
  const [motion, setMotion] = useState(initial.motion ?? false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const look: WallpaperLook = {
    dark,
    blur: blur || undefined,
    motion: motion || undefined,
    ...(colored ? { colors, rotation: colors.length === 2 ? rotation : undefined } : {}),
    ...(wallpaper?.pattern ? { intensity } : {})
  };
  const preview: GalleryWallpaper = wallpaper ?? { id: "", kind: "fill", default: true, pattern: false, hidden: false, position: 0, has_thumb: false, look };

  async function submit() {
    setBusy(true);
    setError("");
    try {
      if (wallpaper) {
        await api.action("/api/actions/edit-gallery-wallpaper", { command_id: "", reason: "", confirm: true, id: wallpaper.id, look });
      } else {
        const form = new FormData();
        form.set("metadata", JSON.stringify({ command_id: "", reason: "", confirm: true, kind: "fill", look }));
        await api.createGalleryWallpaper(form);
      }
      onDone();
      onClose();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <ModalShell
      title={wallpaper ? "Edit wallpaper" : "Add colour wallpaper"}
      sub={wallpaper ? wallpaperTitle(wallpaper) : "Solid colour or gradient"}
      busy={busy}
      onClose={onClose}
      footer={
        <>
          <button className="btn" type="button" onClick={onClose} disabled={busy}>{"Cancel"}</button>
          <button className="btn primary icon-text" type="button" onClick={submit} disabled={busy}>
            {busy ? <Loader2 className="spin" size={15} /> : <Palette width={15} height={15} />}
            {wallpaper ? "Save" : "Add"}
          </button>
        </>
      }
    >
      <div className="wallpaper-look-editor">
        <div className="wallpaper-look-preview"><WallpaperPreview wallpaper={preview} look={look} /></div>
        <div className="wallpaper-look-fields">
          {colored && (
            <div className="wallpaper-colors">
              <span className="gift-field-label">{"Colours (1 = solid, 2 = gradient, 3-4 = freeform). Pure black #000000 is refused: Android reads it as no colour."}</span>
              <div className="wallpaper-color-row">
                {colors.map((color, index) => (
                  <span className="wallpaper-color" key={index}>
                    <input type="color" value={hex(color)} onChange={(event) => setColors(colors.map((value, i) => i === index ? parseHex(event.target.value) : value))} />
                    {colors.length > 1 && (
                      <button className="icon-btn" type="button" aria-label={"Remove colour"} onClick={() => setColors(colors.filter((_, i) => i !== index))}><X size={12} /></button>
                    )}
                  </span>
                ))}
                {colors.length < 4 && (
                  <button className="icon-btn" type="button" aria-label={"Add colour"} onClick={() => setColors([...colors, colors[colors.length - 1]])}><Plus width={14} height={14} /></button>
                )}
              </div>
            </div>
          )}
          {colored && colors.length === 2 && (
            <label className="form-field">
              <span>{"Gradient rotation"}</span>
              <select value={rotation} onChange={(event) => setRotation(Number(event.target.value))}>
                {ROTATIONS.map((value) => <option key={value} value={value}>{`${value}°`}</option>)}
              </select>
            </label>
          )}
          {wallpaper?.pattern && (
            <label className="form-field">
              <span>{`Pattern intensity: ${intensity}% ${intensity < 0 ? "(dark mode pattern)" : ""}`}</span>
              <input type="range" min={-100} max={100} step={5} value={intensity} onChange={(event) => setIntensity(Number(event.target.value))} />
            </label>
          )}
          <div className="wallpaper-checks">
            <label><input type="checkbox" checked={dark} onChange={(event) => setDark(event.target.checked)} /> {"Dark wallpaper"}</label>
            {isImage && <label><input type="checkbox" checked={blur} onChange={(event) => setBlur(event.target.checked)} /> {"Blurred"}</label>}
            <label><input type="checkbox" checked={motion} onChange={(event) => setMotion(event.target.checked)} /> {"Motion (parallax)"}</label>
          </div>
        </div>
      </div>
      {error && <Alert>{error}</Alert>}
    </ModalShell>
  );
}
