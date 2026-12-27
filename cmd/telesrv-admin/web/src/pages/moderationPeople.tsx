import { useEffect, useState } from "react";
import { api } from "../api";
import type { ConfirmTarget } from "../components/ActionButton";
import { IdentityCell } from "../components/kit";
import { Badge } from "../components/ui";
import type { Navigate } from "../routing";
import type { ModerationPeer, ModerationPeople } from "../types";

// The moderation pages speak in peer ids; these helpers turn them into people
// (GET /api/moderation/people).

export const emptyPeople: ModerationPeople = { users: {}, channels: {}, categories: {}, reports: {} };

export type PeopleRequest = {
  users?: number[];
  channels?: number[];
  cases?: number[];
  reports?: number[];
};

function idsParam(ids: number[] | undefined): string {
  return [...new Set((ids ?? []).filter((id) => Number.isSafeInteger(id) && id > 0))].slice(0, 200).join(",");
}

// useModerationPeople loads names for the ids of a page. A failure leaves the
// ids readable as before; it is not worth an error banner.
export function useModerationPeople(request: PeopleRequest | null): ModerationPeople {
  const [people, setPeople] = useState<ModerationPeople>(emptyPeople);
  const key = request
    ? [idsParam(request.users), idsParam(request.channels), idsParam(request.cases), idsParam(request.reports)].join("|")
    : "";
  useEffect(() => {
    if (!request || key === "|||") return;
    let cancelled = false;
    const params = new URLSearchParams();
    const [users, channels, cases, reports] = key.split("|");
    if (users) params.set("users", users);
    if (channels) params.set("channels", channels);
    if (cases) params.set("cases", cases);
    if (reports) params.set("reports", reports);
    api
      .moderationPeople(params)
      .then((next) => {
        if (!cancelled) setPeople(next);
      })
      .catch(() => undefined);
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);
  return people;
}

function userName(first: string, last: string): string {
  return `${first || ""} ${last || ""}`.trim();
}

// peerName is the plain-text name of a peer, for sorting and dialogs.
export function peerName(people: ModerationPeople, peer: ModerationPeer): string {
  if (peer.Type === "channel") {
    const ch = people.channels[String(peer.ID)];
    return ch?.title || `Chat ${peer.ID}`;
  }
  const u = people.users[String(peer.ID)];
  return (u && userName(u.first_name, u.last_name)) || (u?.username ? `@${u.username}` : `User ${peer.ID}`);
}

// peerTarget is what a confirmation dialog shows about the peer.
export function peerTarget(people: ModerationPeople, peer: ModerationPeer): ConfirmTarget {
  if (peer.Type === "channel") {
    const ch = people.channels[String(peer.ID)];
    return {
      id: peer.ID,
      kind: "channel",
      name: ch?.title || `Chat ${peer.ID}`,
      username: ch?.username || undefined,
      detail: `${ch?.broadcast && !ch.megagroup ? "Channel" : "Group"} · ID ${peer.ID}`
    };
  }
  const u = people.users[String(peer.ID)];
  return {
    id: peer.ID,
    kind: "user",
    name: (u && userName(u.first_name, u.last_name)) || `User ${peer.ID}`,
    firstName: u?.first_name,
    lastName: u?.last_name,
    username: u?.username || undefined,
    detail: `ID ${peer.ID}`
  };
}

// The handle an operator types to confirm an irreversible action on the peer.
export function peerConfirmText(people: ModerationPeople, peer: ModerationPeer): string {
  const t = peerTarget(people, peer);
  return t.username ? `@${t.username}` : t.name;
}

function StateBadges({ frozen, scam, fake, deleted }: { frozen?: boolean; scam?: boolean; fake?: boolean; deleted?: boolean }) {
  return (
    <>
      {deleted && <Badge tone="neutral">{"Deleted"}</Badge>}
      {frozen && <Badge tone="danger">{"Frozen"}</Badge>}
      {scam && <Badge tone="danger">{"Scam"}</Badge>}
      {fake && <Badge tone="warn">{"Fake"}</Badge>}
    </>
  );
}

// PeerIdentity is an IdentityCell for a moderation peer, linked to its page.
export function PeerIdentity({
  people,
  peer,
  navigate,
  size = 28
}: {
  people: ModerationPeople;
  peer: ModerationPeer;
  navigate: Navigate;
  size?: number;
}) {
  if (peer.Type === "channel") {
    const ch = people.channels[String(peer.ID)];
    return (
      <IdentityCell
        id={peer.ID}
        kind="channel"
        name={ch?.title || `Chat ${peer.ID}`}
        username={ch?.username || undefined}
        sub={`${ch ? (ch.broadcast && !ch.megagroup ? "Channel" : "Group") : "Chat"} · ID ${peer.ID}`}
        href={`/channels/${peer.ID}`}
        navigate={navigate}
        badges={ch && <StateBadges scam={ch.scam} fake={ch.fake} deleted={ch.deleted} />}
        size={size}
      />
    );
  }
  const u = people.users[String(peer.ID)];
  return (
    <IdentityCell
      id={peer.ID}
      kind="user"
      name={(u && userName(u.first_name, u.last_name)) || `User ${peer.ID}`}
      firstName={u?.first_name}
      lastName={u?.last_name}
      username={u?.username || undefined}
      sub={`ID ${peer.ID}`}
      href={`/accounts/${peer.ID}`}
      navigate={navigate}
      badges={u && <StateBadges frozen={u.frozen} scam={u.scam} fake={u.fake} deleted={u.deleted} />}
      size={size}
    />
  );
}
