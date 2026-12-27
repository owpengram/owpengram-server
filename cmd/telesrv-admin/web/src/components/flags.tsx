import { ShieldAlert, ShieldX } from "./icons";
import { ActionButton, type ConfirmTarget } from "./ActionButton";
import { Badge } from "./ui";

// ScamFakeBadges renders the SCAM/FAKE moderation labels when set.
export function ScamFakeBadges({ scam, fake }: { scam: boolean; fake: boolean }) {
  if (!scam && !fake) {
    return null;
  }
  return (
    <>
      {scam && <Badge tone="danger">{"SCAM"}</Badge>}
      {fake && <Badge tone="danger">{"FAKE"}</Badge>}
    </>
  );
}

// ScamFakeActions renders the two toggles. scam and fake are mutually exclusive
// (a peer is never both in Telegram), so enabling one clears the other; the
// combined setter always receives the full desired state.
//
// Marking is destructive (every client shows the label on the profile and in
// chats): it asks for a reason and shows whom it hits. Clearing the label is a
// routine edit and saves at once.
export function ScamFakeActions({
  idKey,
  id,
  path,
  scam,
  fake,
  target,
  onDone
}: {
  idKey: "user_id" | "channel_id";
  id: number;
  path: string;
  scam: boolean;
  fake: boolean;
  // Who the label goes on, shown in the confirmation.
  target?: ConfirmTarget;
  onDone: () => void;
}) {
  const what = idKey === "channel_id" ? "this chat" : "this account";
  return (
    <div className="action-stack">
      <ActionButton
        label={scam ? "Clear scam label" : "Mark as scam"}
        icon={<ShieldAlert size={15} />}
        tone={scam ? "neutral" : "danger"}
        tier={scam ? "routine" : "destructive"}
        target={target}
        consequence={`Every client shows a SCAM warning on ${what}'s profile and in its chats until the label is cleared.`}
        successMessage={"Scam label cleared"}
        path={path}
        payload={() => ({ [idKey]: id, scam: !scam, fake: !scam ? false : fake })}
        onDone={onDone}
      />
      <ActionButton
        label={fake ? "Clear fake label" : "Mark as fake"}
        icon={<ShieldX size={15} />}
        tone={fake ? "neutral" : "danger"}
        tier={fake ? "routine" : "destructive"}
        target={target}
        consequence={`Every client shows a FAKE warning on ${what}'s profile and in its chats until the label is cleared.`}
        successMessage={"Fake label cleared"}
        path={path}
        payload={() => ({ [idKey]: id, fake: !fake, scam: !fake ? false : scam })}
        onDone={onDone}
      />
    </div>
  );
}
