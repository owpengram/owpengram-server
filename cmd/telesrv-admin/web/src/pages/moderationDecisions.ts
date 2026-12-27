// The decisions an operator can take on a moderation case, grouped by how far
// they go: Dismiss, Label, Restrict, Remove. Pure data and helpers, so the
// grouping and wording are tested without a browser (test/moderationDecisions.test.ts).

export type DecisionPreset =
  | "no_violation"
  | "scam"
  | "fake"
  | "freeze"
  | "scam_freeze"
  | "fake_freeze"
  | "delete_messages"
  | "delete_account";

export type DecisionGroup = "Dismiss" | "Label" | "Restrict" | "Remove";

export type DecisionOption = {
  preset: DecisionPreset;
  group: DecisionGroup;
  // What the option is called in the list, and on the submit button.
  label: string;
  // One line: what happens to the target.
  consequence: string;
  // Whether it cannot be undone (appeals cannot restore it).
  irreversible: boolean;
};

export const DECISION_GROUPS: DecisionGroup[] = ["Dismiss", "Label", "Restrict", "Remove"];

export const DECISION_OPTIONS: DecisionOption[] = [
  {
    preset: "no_violation",
    group: "Dismiss",
    label: "Dismiss report",
    consequence: "No rule was broken. The case closes and nothing happens to the target.",
    irreversible: false
  },
  {
    preset: "scam",
    group: "Label",
    label: "Mark as scam",
    consequence: "Everyone sees a SCAM warning on the target. Can be cleared later.",
    irreversible: false
  },
  {
    preset: "fake",
    group: "Label",
    label: "Mark as fake",
    consequence: "Everyone sees a FAKE warning on the target. Can be cleared later.",
    irreversible: false
  },
  {
    preset: "freeze",
    group: "Restrict",
    label: "Freeze account",
    consequence: "The account can no longer send messages or join chats until it is unfrozen.",
    irreversible: false
  },
  {
    preset: "scam_freeze",
    group: "Restrict",
    label: "Mark as scam and freeze",
    consequence: "Adds the SCAM warning and freezes the account until it is unfrozen.",
    irreversible: false
  },
  {
    preset: "fake_freeze",
    group: "Restrict",
    label: "Mark as fake and freeze",
    consequence: "Adds the FAKE warning and freezes the account until it is unfrozen.",
    irreversible: false
  },
  {
    preset: "delete_messages",
    group: "Remove",
    label: "Delete reported messages",
    consequence: "Deletes the messages in the report's evidence. This cannot be undone.",
    irreversible: true
  },
  {
    preset: "delete_account",
    group: "Remove",
    label: "Delete account",
    consequence: "Deletes the account and everything in it. This cannot be undone.",
    irreversible: true
  }
];

export function decisionOption(preset: DecisionPreset): DecisionOption {
  return DECISION_OPTIONS.find((o) => o.preset === preset) ?? DECISION_OPTIONS[0];
}

// Restricting and removing are the severe end: their button is drawn in the
// danger tone, dismissing and labelling stay neutral.
export function decisionIsSevere(preset: DecisionPreset): boolean {
  const group = decisionOption(preset).group;
  return group === "Restrict" || group === "Remove";
}

// The submit button names the chosen action; a failed action is retried.
export function decisionButtonLabel(preset: DecisionPreset, retry: boolean): string {
  const label = decisionOption(preset).label;
  return retry ? `Retry: ${label.charAt(0).toLowerCase()}${label.slice(1)}` : label;
}

// Words for the decision and action rows of the case timeline.
const decisionKindLabels: Record<string, string> = {
  no_violation: "Dismissed: no violation",
  violation: "Violation confirmed",
  appeal_granted: "Appeal granted",
  appeal_denied: "Appeal denied"
};

const actionKindLabels: Record<string, string> = {
  mark_scam: "Mark as scam",
  mark_fake: "Mark as fake",
  clear_peer_flags: "Clear scam / fake",
  freeze_account: "Freeze account",
  unfreeze_account: "Unfreeze account",
  delete_private_message: "Delete private messages",
  delete_channel_message: "Delete channel messages",
  delete_account: "Delete account"
};

const actionStatusLabels: Record<string, string> = {
  pending: "Queued",
  processing: "Running",
  succeeded: "Done",
  superseded: "Replaced",
  retry: "Retrying",
  failed: "Failed"
};

const appealStatusLabels: Record<string, string> = {
  pending: "Waiting for review",
  granted: "Granted",
  rejected: "Denied"
};

export function decisionKindLabel(kind: string): string {
  return decisionKindLabels[kind] ?? kind;
}

export function actionKindLabel(kind: string): string {
  return actionKindLabels[kind] ?? kind;
}

export function actionStatusLabel(status: string): string {
  return actionStatusLabels[status] ?? status;
}

export function appealStatusLabel(status: string): string {
  return appealStatusLabels[status] ?? status;
}

// countLabel writes "1 report" / "3 reports".
export function countLabel(count: number, one: string, many = `${one}s`): string {
  return `${count.toLocaleString("en-US")} ${count === 1 ? one : many}`;
}
