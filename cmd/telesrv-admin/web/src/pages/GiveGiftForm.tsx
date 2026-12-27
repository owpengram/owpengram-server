import { CheckCircle2, CircleAlert, Gift, Sparkles, User, Users } from "../components/icons";
import { useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton, type ConfirmTarget } from "../components/ActionButton";
import { ChannelPicker, UserPicker } from "../components/EntityPicker";
import { LottiePreview } from "./StarGiftCatalogPage";
import { Alert, JsonBlock } from "../components/ui";
import type { AccountRow, ChannelRow, CommandResult, StarGiftCatalogRow, StarGiftCollectibleAttributeRow, StarGiftCollectiblePreview } from "../types";

const SYSTEM_SENDER = "777000";

type RecipientKind = "user" | "channel";

function attrLabel(attr: StarGiftCollectibleAttributeRow): string {
  const rarity = attr.rarity_permille > 0 ? ` · ${(attr.rarity_permille / 10).toFixed(1)}%` : "";
  return `${attr.name || `#${attr.id}`}${rarity}`;
}

export function GiveGiftForm({ gift, onDone }: { gift: StarGiftCatalogRow; onDone?: () => void }) {
  const [kind, setKind] = useState<RecipientKind>("user");
  const [user, setUser] = useState<AccountRow | null>(null);
  const [channel, setChannel] = useState<ChannelRow | null>(null);
  const [message, setMessage] = useState("");
  const [hideName, setHideName] = useState(false);
  const [upgrade, setUpgrade] = useState(false);
  const [pickAttrs, setPickAttrs] = useState(false);
  const [preview, setPreview] = useState<StarGiftCollectiblePreview | null>(null);
  const [previewError, setPreviewError] = useState("");
  const [modelID, setModelID] = useState("0");
  const [patternID, setPatternID] = useState("0");
  const [backdropID, setBackdropID] = useState("0");
  const [result, setResult] = useState<CommandResult | null>(null);
  const [error, setError] = useState("");

  const recipientID = kind === "user" ? user?.ID ?? 0 : channel?.ID ?? 0;
  const upgradable = kind === "user" && upgrade;

  // Reset the collectible selection whenever the chosen gift changes; the
  // recipient/sender/message are intentionally preserved for fast re-issuing.
  useEffect(() => {
    setUpgrade(false);
    setPickAttrs(false);
    setPreview(null);
    setPreviewError("");
    setModelID("0");
    setPatternID("0");
    setBackdropID("0");
    setResult(null);
    setError("");
  }, [gift.GiftID]);

  useEffect(() => {
    if (!upgradable || preview) return;
    let cancelled = false;
    setPreviewError("");
    api.giftCollectibles(gift.GiftID)
      .then((data) => { if (!cancelled) setPreview(data); })
      .catch((err) => { if (!cancelled) setPreviewError(errorMessage(err)); });
    return () => { cancelled = true; };
  }, [upgradable, preview, gift.GiftID]);

  // Sending a gift cannot be taken back, so it goes through one confirmation
  // dialog that shows who receives it and asks for the audit reason.
  function buildPayload(): Record<string, unknown> {
    return {
      gift_id: gift.GiftID,
      // Gifts are always sent from the official system account (777000).
      sender_user_id: SYSTEM_SENDER,
      user_id: kind === "user" ? String(recipientID) : "0",
      channel_id: kind === "channel" ? String(recipientID) : "0",
      hide_name: hideName,
      message: message.trim(),
      upgrade: upgradable,
      model_attribute_id: upgradable ? modelID : "0",
      pattern_attribute_id: upgradable ? patternID : "0",
      backdrop_attribute_id: upgradable ? backdropID : "0"
    };
  }

  const previewPayload = useMemo(() => buildPayload(), [gift.GiftID, kind, recipientID, message, hideName, upgrade, modelID, patternID, backdropID]);

  // Who receives it, as the confirmation dialog shows it.
  const target: ConfirmTarget | undefined = kind === "user"
    ? user
      ? {
          id: user.ID,
          kind: "user",
          name: `${user.FirstName || ""} ${user.LastName || ""}`.trim() || `User ${user.ID}`,
          firstName: user.FirstName,
          lastName: user.LastName,
          username: user.Username || undefined,
          detail: `ID ${user.ID}`
        }
      : undefined
    : channel
      ? { id: channel.ID, kind: "channel", name: channel.Title || `Channel ${channel.ID}`, username: channel.Username || undefined, detail: `ID ${channel.ID}` }
      : undefined;

  function invalidateStaged() {
    setResult(null);
    setError("");
  }

  return (
    <div className="give-form">
      <header className="give-hero">
        <div className="give-hero-art">
          <LottiePreview giftID={gift.GiftID} revision={gift.Revision} />
        </div>
        <div className="give-hero-info">
          <span className="give-hero-eyebrow">{"Sending"}</span>
          <h2>{gift.Title || `Gift #${gift.GiftID}`}</h2>
          <div className="give-hero-facts">
            <span className="give-hero-price">{`★ ${Number(gift.Stars).toLocaleString("en-US")}`}</span>
            <span>{`converts to ★ ${Number(gift.ConvertStars).toLocaleString("en-US")}`}</span>
            <span className="mono">{`#${gift.GiftID}`}</span>
            {!gift.Enabled && <span className="give-hero-off">{"disabled in the store"}</span>}
          </div>
          <p>{"Free of charge, delivered from the system account 777000."}</p>
        </div>
      </header>

      <section className="give-step">
        <h3><span>1</span>{"Recipient"}</h3>
        <div className="give-seg" role="group" aria-label={"Recipient type"}>
          <button type="button" className={kind === "user" ? "active" : ""} onClick={() => { setKind("user"); invalidateStaged(); }}>
            <User size={15} /> {"User"}
          </button>
          <button type="button" className={kind === "channel" ? "active" : ""} onClick={() => { setKind("channel"); setUpgrade(false); invalidateStaged(); }}>
            <Users size={15} /> {"Channel"}
          </button>
        </div>
        {kind === "user"
          ? <UserPicker label={""} value={user} onChange={(row) => { setUser(row); invalidateStaged(); }} />
          : <ChannelPicker label={""} value={channel} onChange={(row) => { setChannel(row); invalidateStaged(); }} />}
      </section>

      <section className="give-step">
        <h3><span>2</span>{"Options"}</h3>
        {kind === "user" && (
          <label className="gift-switch">
            <input type="checkbox" checked={upgrade} onChange={(event) => { setUpgrade(event.target.checked); if (!event.target.checked) { setPickAttrs(false); setModelID("0"); setPatternID("0"); setBackdropID("0"); } invalidateStaged(); }} />
            <span className="gift-switch-track" aria-hidden="true"><span /></span>
            <span>{"Deliver as an upgraded collectible"}</span>
          </label>
        )}
        {upgrade && previewError && <Alert>{previewError}</Alert>}
        {upgrade && preview && (
          <div className="give-attrs">
            <p className="give-note"><Sparkles size={13} /> {"Model, pattern and backdrop are drawn at random from the published pool."}</p>
            {!pickAttrs
              ? <button className="btn compact-btn" type="button" onClick={() => setPickAttrs(true)}>{"Choose specific attributes"}</button>
              : (
                <div className="give-attrs-grid">
                  <label>
                    <span>{"Model"}</span>
                    <select value={modelID} onChange={(event) => { setModelID(event.target.value); invalidateStaged(); }}>
                      <option value="0">{"Random"}</option>
                      {(preview.models ?? []).map((attr) => <option key={attr.id} value={attr.id}>{attrLabel(attr)}</option>)}
                    </select>
                  </label>
                  <label>
                    <span>{"Pattern"}</span>
                    <select value={patternID} onChange={(event) => { setPatternID(event.target.value); invalidateStaged(); }}>
                      <option value="0">{"Random"}</option>
                      {(preview.patterns ?? []).map((attr) => <option key={attr.id} value={attr.id}>{attrLabel(attr)}</option>)}
                    </select>
                  </label>
                  <label>
                    <span>{"Backdrop"}</span>
                    <select value={backdropID} onChange={(event) => { setBackdropID(event.target.value); invalidateStaged(); }}>
                      <option value="0">{"Random"}</option>
                      {(preview.backdrops ?? []).map((attr) => <option key={attr.id} value={attr.id}>{attrLabel(attr)}</option>)}
                    </select>
                  </label>
                </div>
              )}
          </div>
        )}
        <label className="give-field">
          <span>{"Message to the recipient (optional)"}</span>
          <textarea value={message} rows={2} maxLength={128} onChange={(event) => { setMessage(event.target.value); invalidateStaged(); }} placeholder={"Shown with the gift"} />
        </label>
        <label className="gift-switch">
          <input type="checkbox" checked={hideName} onChange={(event) => { setHideName(event.target.checked); invalidateStaged(); }} />
          <span className="gift-switch-track" aria-hidden="true"><span /></span>
          <span>{"Hide the sender's name"}</span>
        </label>
      </section>

      {error && <Alert>{error}</Alert>}
      {result && (
        <div className={`give-result ${result.error ? "bad" : "done"}`}>
          {result.error ? <CircleAlert size={16} /> : <CheckCircle2 size={16} />}
          <strong>{result.error ? result.error : result.message || "Delivered"}</strong>
        </div>
      )}
      {result?.details && (
        <details className="raw-details">
          <summary>{"Details"}</summary>
          <JsonBlock value={JSON.stringify(result.details, null, 2)} />
        </details>
      )}
      <details className="raw-details">
        <summary>{"Request JSON"}</summary>
        <JsonBlock value={JSON.stringify(previewPayload, null, 2)} />
      </details>

      <div className="give-actions">
        <span className="give-actions-hint">{recipientID > 0 ? "You confirm who receives it before it is sent." : "Choose a recipient first."}</span>
        <ActionButton
          tier="destructive"
          tone="primary"
          label={"Send gift"}
          icon={<Gift size={15} />}
          path="/api/actions/give-star-gift"
          payload={buildPayload}
          disabled={recipientID <= 0}
          target={target}
          consequence={`"${gift.Title || `Gift #${gift.GiftID}`}"${upgradable ? " as an upgraded collectible" : ""} is delivered now from the system account 777000, free of charge. A sent gift cannot be taken back.`}
          onDone={(r) => {
            setResult(r);
            onDone?.();
          }}
        />
      </div>
    </div>
  );
}
