// Human labels for the audit log. Commands are recorded under machine names
// ("account.set_frozen", "set-admin-operator-access"); the table reads them as
// "Freeze or unfreeze" with the area ("Account") beside it.

const AREAS: Record<string, string> = {
  account: "Account",
  channel: "Group or channel",
  messages: "Messages",
  bot: "Bot",
  broadcast: "Broadcasts",
  stickers: "Stickers",
  sticker_packs: "Sticker packs",
  gif_catalog: "GIFs",
  gif_packs: "GIF packs",
  star_gift_catalog: "Gift catalog",
  usernames: "Usernames",
  verification: "Verification",
  botverification: "Third-party marks",
  wallpaper_gallery: "Wallpapers",
  cryptopay: "Payments",
  premium: "Premium",
  rating: "Ratings",
  storage: "Storage",
  evasion: "Moderation",
  private: "Private content",
  moderation: "Reports"
};

const LABELS: Record<string, string> = {
  "account.set_frozen": "Freeze or unfreeze",
  "account.grant_premium": "Grant Premium",
  "account.grant_stars": "Grant Stars",
  "account.grant_stars_all": "Grant Stars to everyone",
  "account.debit_stars": "Debit Stars",
  "account.delete": "Delete account",
  "account.revoke_sessions": "End sessions",
  "account.set_flags": "Set scam/fake marks",
  "channel.set_flags": "Set scam/fake marks",
  "channel.auto_subscribe_backfill": "Join existing users to auto-subscribe channels",
  "messages.delete_private_messages": "Delete messages",
  "messages.delete_private_history": "Delete chat history",
  "bot.export_token": "Show bot token",
  "broadcast.create": "Send broadcast",
  "storage.manual_purge": "Purge storage",
  "storage.purge_orphans": "Purge orphaned files",
  "evasion.ip_ban": "Ban IP",
  "evasion.ip_ban_lift": "Lift IP ban",
  "evasion.freeze_network": "Freeze linked accounts",
  "private.read_chat": "Opened a private chat",
  "create-admin-operator": "Create operator",
  "set-admin-operator-access": "Change operator access",
  "set-admin-operator-password": "Change operator password",
  "delete-admin-operator": "Delete operator",
  "add-stats-note": "Add day note",
  "delete-stats-note": "Delete day note",
  "restart-server": "Restart server",
  "update-server": "Update server",
  "update-server-env": "Change settings"
};

function sentence(words: string): string {
  const text = words.replace(/[_-]+/g, " ").replace(/\s+/g, " ").trim();
  return text ? text.charAt(0).toUpperCase() + text.slice(1) : "";
}

export function auditActionLabel(action: string): { label: string; area: string } {
  const raw = (action ?? "").trim();
  if (!raw) return { label: "", area: "" };
  if (LABELS[raw]) {
    const dot = raw.indexOf(".");
    return { label: LABELS[raw], area: dot > 0 ? AREAS[raw.slice(0, dot)] ?? "" : "Operators" };
  }
  if (raw.startsWith("private.unlock_")) {
    return { label: `Unlocked private ${sentence(raw.slice("private.unlock_".length)).toLowerCase()}`, area: AREAS.private };
  }
  const dot = raw.lastIndexOf(".");
  if (dot < 0) return { label: sentence(raw), area: "" };
  const head = raw.slice(0, raw.indexOf("."));
  return { label: sentence(raw.slice(dot + 1)), area: AREAS[head] ?? sentence(head) };
}

// The panel stores this reason for a routine edit saved without one
// (cmd/telesrv-admin/command_tier.go).
export const ROUTINE_REASON = "Routine edit (no reason given)";

export function isRoutineReason(reason: string): boolean {
  return (reason ?? "").trim() === ROUTINE_REASON;
}

// auditTargetHref links a target to its page when there is one.
// A bot is a user: the action ("bot.export_token") says which page it is.
export function auditTargetHref(type: string | undefined, id: number | undefined, action = ""): string {
  if (!type || !id) return "";
  if (type === "user") return action.startsWith("bot.") ? `/bots/${id}` : `/accounts/${id}`;
  if (type === "channel") return `/channels/${id}`;
  return "";
}
