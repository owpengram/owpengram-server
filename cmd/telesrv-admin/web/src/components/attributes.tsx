import { AtSign, LifeBuoy, Mail, Palette, Phone, Settings2, Smile, UserRound } from "./icons";
import { useEffect, useState } from "react";
import { ActionButton, type ConfirmTarget } from "./ActionButton";
import { EmojiPicker } from "./EmojiPicker";
import { DevDetails } from "./kit";
import { toInt, toUnixSeconds } from "../lib/format";
import type { ChannelRow } from "../types";

type IDKey = "user_id" | "channel_id";

// SupportAction toggles the official-support flag (users/bots only).
export function SupportAction({ id, support, onDone }: { id: number; support: boolean; onDone: () => void }) {
  return (
    <ActionButton
      label={support ? "Clear support" : "Mark as support"}
      icon={<LifeBuoy size={15} />}
      tier="routine"
      successMessage={support ? "Support mark cleared" : "Marked as support"}
      path="/api/actions/set-support"
      payload={() => ({ user_id: id, support: !support })}
      onDone={onDone}
    />
  );
}

// UsernameAction sets or clears (empty) a username.
export function UsernameAction({ idKey, id, path, current, onDone }: {
  idKey: IDKey;
  id: number;
  path: string;
  current: string;
  onDone: () => void;
}) {
  const [username, setUsername] = useState(current.replace(/^@/, ""));
  return (
    <div className="attr-block">
      <label className="duration-field">
        <span>{"Username"}</span>
        <input value={username} onChange={(e) => setUsername(e.target.value)} placeholder="username" />
      </label>
      <ActionButton
        label={"Set username"}
        icon={<AtSign size={15} />}
        tier="routine"
        successMessage={"Username saved"}
        path={path}
        payload={() => ({ [idKey]: id, username: username.trim().replace(/^@/, "") })}
        onDone={onDone}
      />
    </div>
  );
}

// Mirrors domain.MaxBotNameLength / MaxBotAboutLen / MaxBotDescriptionLen, which
// count code points, hence [...value].length rather than value.length.
const botNameMax = 64;
const botAboutMax = 120;
const botDescriptionMax = 512;

// BotInfoAction edits a bot's display name, about (profile bio) and description
// (shown before the chat is started). Only the changed fields are sent.
export function BotInfoAction({ id, name, about, description, onDone }: {
  id: number;
  name: string;
  about: string;
  description: string;
  onDone: () => void;
}) {
  const [nextName, setNextName] = useState(name);
  const [nextAbout, setNextAbout] = useState(about);
  const [nextDescription, setNextDescription] = useState(description);

  useEffect(() => {
    setNextName(name);
    setNextAbout(about);
    setNextDescription(description);
  }, [id, name, about, description]);

  const patch: Record<string, unknown> = {};
  if (nextName.trim() !== name) patch.name = nextName.trim();
  if (nextAbout.trim() !== about) patch.about = nextAbout.trim();
  if (nextDescription.trim() !== description) patch.description = nextDescription.trim();

  const count = (value: string) => [...value.trim()].length;
  const invalid = !nextName.trim()
    || ("name" in patch && count(nextName) > botNameMax)
    || ("about" in patch && count(nextAbout) > botAboutMax)
    || ("description" in patch && count(nextDescription) > botDescriptionMax);

  return (
    <div className="attr-block">
      <label className="duration-field">
        <span>{`Name (${count(nextName)}/${botNameMax})`}</span>
        <input value={nextName} onChange={(e) => setNextName(e.target.value)} placeholder="Bot name" />
      </label>
      <label className="duration-field">
        <span>{`About, shown in the profile (${count(nextAbout)}/${botAboutMax})`}</span>
        <textarea rows={2} value={nextAbout} onChange={(e) => setNextAbout(e.target.value)} placeholder="Empty clears it" />
      </label>
      <label className="duration-field">
        <span>{`Description, shown before the chat starts (${count(nextDescription)}/${botDescriptionMax})`}</span>
        <textarea rows={4} value={nextDescription} onChange={(e) => setNextDescription(e.target.value)} placeholder="Empty clears it" />
      </label>
      <ActionButton
        label={"Save name and description"}
        icon={<UserRound size={15} />}
        tier="routine"
        path="/api/actions/set-bot-info"
        payload={() => ({ bot_user_id: id, ...patch })}
        disabled={invalid || Object.keys(patch).length === 0}
        onDone={onDone}
      />
    </div>
  );
}

// ProfileNameAction force-sets a user's first and last name.
export function ProfileNameAction({ id, path, currentFirstName, currentLastName, onDone }: {
  id: number;
  path: string;
  currentFirstName: string;
  currentLastName: string;
  onDone: () => void;
}) {
  const [firstName, setFirstName] = useState(currentFirstName);
  const [lastName, setLastName] = useState(currentLastName);
  return (
    <div className="attr-block">
      <label className="duration-field">
        <span>{"First name"}</span>
        <input value={firstName} onChange={(e) => setFirstName(e.target.value)} placeholder="First name" />
      </label>
      <label className="duration-field">
        <span>{"Last name"}</span>
        <input value={lastName} onChange={(e) => setLastName(e.target.value)} placeholder="Last name" />
      </label>
      <ActionButton
        label={"Set name"}
        icon={<UserRound size={15} />}
        tier="routine"
        successMessage={"Name saved"}
        path={path}
        payload={() => ({ user_id: id, first_name: firstName.trim(), last_name: lastName.trim() })}
        onDone={onDone}
      />
    </div>
  );
}

// PhoneAction force-sets a user's phone number. The backend rejects a value
// already tied to another account.
export function PhoneAction({ id, path, current, target, onDone }: {
  id: number;
  path: string;
  current: string;
  target?: ConfirmTarget;
  onDone: () => void;
}) {
  const [phone, setPhone] = useState(current);
  return (
    <div className="attr-block">
      <label className="duration-field">
        <span>{"Phone number"}</span>
        <input value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="15551234567" />
      </label>
      <ActionButton
        label={"Set phone"}
        icon={<Phone size={15} />}
        tier="destructive"
        target={target}
        consequence={`The account signs in with ${phone.trim() ? `+${phone.trim().replace(/^\+/, "")}` : "the new number"} from now on; the old number stops working for sign-in.`}
        confirmLabel={"Change phone"}
        path={path}
        payload={() => ({ user_id: id, phone: phone.trim() })}
        onDone={onDone}
      />
    </div>
  );
}

// LoginEmailAction sets, or (left empty) clears, the login/signup email
// factor. The backend rejects an email already tied to another account.
export function LoginEmailAction({ id, path, current, target, onDone }: {
  id: number;
  path: string;
  current: string;
  target?: ConfirmTarget;
  onDone: () => void;
}) {
  const [email, setEmail] = useState(current);
  return (
    <div className="attr-block">
      <label className="duration-field">
        <span>{"Login email"}</span>
        <input value={email} onChange={(e) => setEmail(e.target.value)} placeholder="name@example.com (empty clears it)" type="email" />
      </label>
      <ActionButton
        label={email.trim() ? "Set login email" : "Clear login email"}
        icon={<Mail size={15} />}
        tier="destructive"
        target={target}
        consequence={email.trim()
          ? `Sign-in codes for this account go to ${email.trim()} from now on.`
          : "The account loses its login email: sign-in codes can no longer be sent by email."}
        path={path}
        payload={() => ({ user_id: id, email: email.trim() })}
        onDone={onDone}
      />
    </div>
  );
}

// ColorAction sets or clears a name/profile color (Layer 228 peer color).
export function ColorAction({ idKey, id, path, onDone }: {
  idKey: IDKey;
  id: number;
  path: string;
  onDone: () => void;
}) {
  const [forProfile, setForProfile] = useState(false);
  const [hasColor, setHasColor] = useState(true);
  const [color, setColor] = useState("0");
  const [bgEmoji, setBgEmoji] = useState("");
  return (
    <div className="attr-block">
      <label className="checkline"><input type="checkbox" checked={forProfile} onChange={(e) => setForProfile(e.target.checked)} /> {"Profile color (otherwise the name color)"}</label>
      <label className="checkline"><input type="checkbox" checked={hasColor} onChange={(e) => setHasColor(e.target.checked)} /> {"Use a color"}</label>
      <label className="duration-field">
        <span>{"Color number (0–20, as in the app's color list)"}</span>
        <input type="number" min="0" max="20" value={color} onChange={(e) => setColor(e.target.value)} />
      </label>
      <DevDetails label={"Background pattern"}>
        <label className="duration-field">
          <span>{"Custom emoji ID for the background pattern (empty = none)"}</span>
          <input value={bgEmoji} onChange={(e) => setBgEmoji(e.target.value)} placeholder={"None"} inputMode="numeric" />
        </label>
      </DevDetails>
      <ActionButton
        label={"Set color"}
        icon={<Palette size={15} />}
        tier="routine"
        successMessage={"Color saved"}
        path={path}
        payload={() => ({
          [idKey]: id,
          for_profile: forProfile,
          has_color: hasColor,
          color: toInt(color),
          background_emoji_id: (bgEmoji.trim() || "0")
        })}
        onDone={onDone}
      />
    </div>
  );
}

// EmojiStatusAction sets (a custom emoji, picked or pasted by ID) or clears an
// emoji status. "Until" is an ordinary date and time; empty means it stays.
export function EmojiStatusAction({ idKey, id, path, onDone }: {
  idKey: IDKey;
  id: number;
  path: string;
  onDone: () => void;
}) {
  const [documentID, setDocumentID] = useState("");
  const [until, setUntil] = useState("");
  const chosen = documentID.trim() !== "" && documentID.trim() !== "0";
  return (
    <div className="attr-block">
      <EmojiPicker label={"Emoji"} value={documentID} onChange={setDocumentID} />
      <label className="duration-field">
        <span>{"Shown until (empty = until changed)"}</span>
        <input type="datetime-local" value={until} onChange={(e) => setUntil(e.target.value)} />
      </label>
      <DevDetails>
        <label className="duration-field">
          <span>{"Custom emoji ID"}</span>
          <input value={documentID} onChange={(e) => setDocumentID(e.target.value)} placeholder={"Paste an ID that search does not find"} inputMode="numeric" />
        </label>
      </DevDetails>
      <div className="action-stack">
        <ActionButton
          label={"Set emoji status"}
          icon={<Smile size={15} />}
          tier="routine"
          successMessage={"Emoji status saved"}
          disabled={!chosen}
          path={path}
          payload={() => ({ [idKey]: id, document_id: documentID.trim(), until: toUnixSeconds(until) })}
          onDone={onDone}
        />
        <ActionButton
          label={"Clear emoji status"}
          tier="routine"
          successMessage={"Emoji status cleared"}
          path={path}
          payload={() => ({ [idKey]: id, document_id: "0", until: 0 })}
          onDone={onDone}
        />
      </div>
    </div>
  );
}

// ChannelSettingsAction force-applies moderation settings to a channel/supergroup.
export function ChannelSettingsAction({ channel, onDone }: { channel: ChannelRow; onDone: () => void }) {
  const [gigagroup, setGigagroup] = useState(channel.Gigagroup);
  const [antispam, setAntispam] = useState(channel.AntiSpam);
  const [hidden, setHidden] = useState(channel.ParticipantsHidden);
  const [noforwards, setNoforwards] = useState(channel.NoForwards);
  const [joinToSend, setJoinToSend] = useState(channel.JoinToSend);
  const [joinRequest, setJoinRequest] = useState(channel.JoinRequest);
  const [slowmode, setSlowmode] = useState(String(channel.SlowmodeSeconds));

  // Re-sync the toggles with the persisted state whenever the channel reloads
  // (e.g. after applying a change), so previously-applied settings stay checked.
  useEffect(() => {
    setGigagroup(channel.Gigagroup);
    setAntispam(channel.AntiSpam);
    setHidden(channel.ParticipantsHidden);
    setNoforwards(channel.NoForwards);
    setJoinToSend(channel.JoinToSend);
    setJoinRequest(channel.JoinRequest);
    setSlowmode(String(channel.SlowmodeSeconds));
  }, [channel]);

  // Send only the fields the admin actually changed. The backend applies a
  // partial patch (nil = leave unchanged), so an unrelated setting is never
  // reset when another one is applied.
  function buildPatch() {
    const patch: Record<string, unknown> = { channel_id: channel.ID };
    if (gigagroup !== channel.Gigagroup) patch.gigagroup = gigagroup;
    if (antispam !== channel.AntiSpam) patch.antispam = antispam;
    if (hidden !== channel.ParticipantsHidden) patch.participants_hidden = hidden;
    if (noforwards !== channel.NoForwards) patch.noforwards = noforwards;
    if (joinToSend !== channel.JoinToSend) patch.join_to_send = joinToSend;
    if (joinRequest !== channel.JoinRequest) patch.join_request = joinRequest;
    if (toInt(slowmode) !== channel.SlowmodeSeconds) patch.slowmode_seconds = toInt(slowmode);
    return patch;
  }
  return (
    <div className="attr-block">
      <label className="checkline"><input type="checkbox" checked={gigagroup} onChange={(e) => setGigagroup(e.target.checked)} /> {"Gigagroup"}</label>
      <label className="checkline"><input type="checkbox" checked={antispam} onChange={(e) => setAntispam(e.target.checked)} /> {"Aggressive anti-spam"}</label>
      <label className="checkline"><input type="checkbox" checked={hidden} onChange={(e) => setHidden(e.target.checked)} /> {"Hide members"}</label>
      <label className="checkline"><input type="checkbox" checked={noforwards} onChange={(e) => setNoforwards(e.target.checked)} /> {"Restrict forwarding"}</label>
      <label className="checkline"><input type="checkbox" checked={joinToSend} onChange={(e) => setJoinToSend(e.target.checked)} /> {"Join to send messages"}</label>
      <label className="checkline"><input type="checkbox" checked={joinRequest} onChange={(e) => setJoinRequest(e.target.checked)} /> {"Join by request"}</label>
      <label className="duration-field">
        <span>{"Slowmode (seconds)"}</span>
        <input type="number" min="0" max="86400" value={slowmode} onChange={(e) => setSlowmode(e.target.value)} />
      </label>
      <ActionButton
        label={"Apply settings"}
        icon={<Settings2 size={15} />}
        tier="routine"
        successMessage={"Settings applied"}
        path="/api/actions/set-channel-settings"
        payload={buildPatch}
        onDone={onDone}
      />
    </div>
  );
}
