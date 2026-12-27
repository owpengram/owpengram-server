import { Check, Copy } from "./icons";
import { useState } from "react";
import { api, errorMessage } from "../api";
import { Modal, ModalHead } from "./Modal";
import { copyToClipboard } from "../clipboard";
import { Alert } from "./ui";

// CopyBotTokenModal writes a non-system bot's token straight to the
// clipboard without ever rendering it on screen -- the value only ever
// lives in the fetch response and the clipboard API call; React state only
// ever tracks whether the copy succeeded, never the token itself.
export function CopyBotTokenModal({ botID, onClose }: { botID: number; onClose: () => void }) {
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [copied, setCopied] = useState(false);

  async function copyToken() {
    if (!reason.trim()) {
      setError("Give a reason first: it goes to the audit log.");
      return;
    }
    setBusy(true);
    setError("");
    setCopied(false);
    try {
      const result = await api.action("/api/actions/export-bot-token", {
        command_id: "",
        reason: reason.trim(),
        confirm: true,
        bot_user_id: botID
      });
      const token = result.details?.token;
      if (result.error || typeof token !== "string" || !token) {
        setError(result.error || "No token returned.");
        return;
      }
      await copyToClipboard(token);
      setCopied(true);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal label={"Copy bot token"} onClose={onClose} dismissible={!busy} className="command-modal confirm-modal">
        <ModalHead title={"Copy bot token"} onClose={onClose} disabled={busy} />
        <div className="command-body">
          <p>{"The token is written straight to your clipboard and is never shown on screen. Paste it wherever it's needed right after copying."}</p>
          <label className="form-field">
            <span>{"Reason"}</span>
            <textarea value={reason} onChange={(event) => setReason(event.target.value)} rows={2} placeholder={"Why is the token needed? It goes to the audit log."} />
          </label>
          {error && <Alert>{error}</Alert>}
          {copied && (
            <div className="secret-reveal">
              <div className="secret-reveal-label"><Check size={14} /> {"Token copied to clipboard."}</div>
            </div>
          )}
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose} disabled={busy} data-autofocus>{"Close"}</button>
          <button className="btn icon-text" type="button" onClick={() => void copyToken()} disabled={busy || !reason.trim()}>
            <Copy size={15} /> {copied ? "Copy again" : "Copy token"}
          </button>
        </div>
    </Modal>
  );
}
