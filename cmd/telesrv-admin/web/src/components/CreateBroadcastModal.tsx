import { Send } from "./icons";
import { useMemo, useState } from "react";
import type { AccountRow } from "../types";
import { ActionButton } from "./ActionButton";
import { MultiUserPicker } from "./EntityPicker";
import { Modal, ModalHead } from "./Modal";

type TargetMode = "all" | "selected";

// CreateBroadcastModal composes the message and target list, then hands off to
// ActionButton as a mass action: a dry run, then the operator types how many
// accounts the message goes to. "All users" is never
// resolved into an id list at all -- the admin service snapshots the
// current eligible user set itself and a background worker enumerates it
// incrementally, so this only ever sends user_ids for "selected" mode,
// where the picker deals with an actual, visible list of accounts.
export function CreateBroadcastModal({
  onClose,
  onCreated,
  allUsersAudience
}: {
  onClose: () => void;
  onCreated: () => void;
  // How many accounts "All users" reaches right now (from the list summary).
  allUsersAudience?: number;
}) {
  const [message, setMessage] = useState("");
  const [targetMode, setTargetMode] = useState<TargetMode>("all");
  const [recipients, setRecipients] = useState<AccountRow[]>([]);

  // The number the operator types to confirm: the picked list, or everyone the
  // server counts as a broadcast recipient right now.
  const audience = targetMode === "selected" ? recipients.length : allUsersAudience;

  const disabled = useMemo(() => {
    if (!message.trim()) return true;
    if (targetMode === "selected" && recipients.length === 0) return true;
    if (targetMode === "all" && !allUsersAudience) return true;
    return false;
  }, [message, targetMode, recipients, allUsersAudience]);

  return (
    <Modal label={"Send broadcast"} onClose={onClose} className="command-modal">
        <ModalHead title={"Send broadcast"} onClose={onClose} />
        <div className="command-body">
          <p>{"Sends a message from the official system account (777000) to all users or to a chosen list. Delivery happens in the background and may take a few minutes for large audiences."}</p>
          <label className="form-field">
            <span>{"Message"}</span>
            <textarea
              value={message}
              onChange={(event) => setMessage(event.target.value)}
              rows={5}
              maxLength={4096}
              placeholder={"What's new..."}
            />
          </label>
          <div className="bot-create-fields">
            <label className="duration-field">
              <span>{"Target"}</span>
              <select value={targetMode} onChange={(event) => setTargetMode(event.target.value as TargetMode)}>
                <option value="all">{"All users"}</option>
                <option value="selected">{"Selected users"}</option>
              </select>
            </label>
          </div>
          {targetMode === "selected" && (
            <MultiUserPicker label={"Recipients"} selected={recipients} onChange={setRecipients} />
          )}
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose}>{"Close"}</button>
          <ActionButton
            label={"Send broadcast"}
            icon={<Send size={15} />}
            tone="primary"
            tier="mass"
            target={{ name: audience !== undefined ? `${audience.toLocaleString("en-US")} ${audience === 1 ? "account" : "accounts"}` : "Accounts", detail: targetMode === "all" ? "All users" : "Selected users" }}
            consequence={"Every one of these accounts gets this message from the official account. Messages that are delivered cannot be taken back."}
            confirmText={audience !== undefined ? String(audience) : undefined}
            confirmHint={"the number of accounts"}
            path="/api/actions/create-broadcast"
            disabled={disabled}
            payload={() => ({
              message: message.trim(),
              target_mode: targetMode,
              user_ids: targetMode === "selected" ? recipients.map((row) => row.ID) : undefined
            })}
            onDone={onCreated}
          />
        </div>
    </Modal>
  );
}
