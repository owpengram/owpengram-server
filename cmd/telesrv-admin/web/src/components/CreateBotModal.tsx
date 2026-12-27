import { Plus } from "./icons";
import { useState } from "react";
import { toInt } from "../lib/format";
import { ActionButton } from "./ActionButton";
import { Modal, ModalHead } from "./Modal";

// CreateBotModal collects the new bot's fields. Creating a bot is a routine
// edit, so it runs on "Create bot"; the token is shown once in ActionButton's
// own result dialog.
export function CreateBotModal({ onClose, onCreated }: { onClose: () => void; onCreated: () => void }) {
  const [ownerID, setOwnerID] = useState("");
  const [botName, setBotName] = useState("");
  const [botUsername, setBotUsername] = useState("");

  // The server checks the username rules; here only that nothing is missing.
  const ready = toInt(ownerID) > 0 && botName.trim() !== "" && botUsername.trim().replace(/^@/, "") !== "";

  return (
    <Modal label={"Create bot"} onClose={onClose} className="command-modal">
        <ModalHead title={"Create bot"} onClose={onClose} />
        <div className="command-body">
          <p>{"Creates a bot account owned by the given user. Its token is shown once, right after the bot is created."}</p>
          <div className="bot-create-fields">
            <label className="duration-field">
              <span>{"Owner user ID"}</span>
              <input
                value={ownerID}
                onChange={(event) => setOwnerID(event.target.value)}
                type="number"
                min="1"
                placeholder="123456789"
              />
            </label>
            <label className="duration-field">
              <span>{"Display name"}</span>
              <input value={botName} onChange={(event) => setBotName(event.target.value)} placeholder={"e.g. Service Bot"} maxLength={64} />
            </label>
            <label className="duration-field">
              <span>{"Username"}</span>
              <input value={botUsername} onChange={(event) => setBotUsername(event.target.value)} placeholder="my_service_bot" />
            </label>
          </div>
          <span className="bot-create-note">{"Username must be 5-32 characters and end with 'bot'."}</span>
        </div>
        <div className="modal-actions">
          <button className="btn" type="button" onClick={onClose}>{"Close"}</button>
          <ActionButton
            label={"Create bot"}
            icon={<Plus size={15} />}
            tone="primary"
            tier="routine"
            disabled={!ready}
            successMessage={"Bot created"}
            path="/api/actions/create-bot"
            payload={() => ({
              owner_user_id: toInt(ownerID),
              name: botName.trim(),
              username: botUsername.trim().replace(/^@/, "")
            })}
            secretField="token"
            onDone={onCreated}
          />
        </div>
    </Modal>
  );
}
