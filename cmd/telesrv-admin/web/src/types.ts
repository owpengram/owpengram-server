// AccountUsername is one collectible username the peer holds. Active mirrors the
// username#b4073647 flag: an inactive collectible is owned but does not resolve.
export type AccountUsername = {
  Username: string;
  Active: boolean;
};

export type AccountRow = {
  ID: number;
  Phone: string;
  Username: string;
  FirstName: string;
  LastName: string;
  // Collectible usernames in projection order; never includes the editable slot
  // above. Always an array, so it can be iterated unconditionally.
  Collectibles: AccountUsername[];
  CreatedAt: string;
  UpdatedAt: string;
  Frozen: boolean;
  Reason: string;
  Verified: boolean;
  Scam: boolean;
  Fake: boolean;
  PremiumUntil: number;
  LastActiveAt: string;
  DeviceCount: number;
  LoginEmail: string;
  // users.signup_email: set for an account that signed up with an email. Its
  // Phone is then a stand-in number, so the panel shows this instead (see
  // displayContact in lib/format.ts). Empty for phone accounts.
  SignupEmail?: string;
};

export type RestrictionRow = {
  Frozen: boolean;
  Since: string | null;
  Until: string | null;
  AppealURL: string;
  Reason: string;
  Actor: string;
  CommandID: string;
  UpdatedAt: string;
};

export type AuthorizationRow = {
  AuthKeyID: string;
  Hash: string;
  Layer: number;
  DeviceModel: string;
  Platform: string;
  SystemVersion: string;
  APIID: number;
  AppVersion: string;
  IP: string;
  PasswordPending: boolean;
  CreatedAt: string;
  ActiveAt: string;
};

export type AuditLogRow = {
  ID: number;
  CommandID: string;
  Actor: string;
  Action: string;
  DryRun: boolean;
  Reason: string;
  Status: string;
  Error: string;
  Result: string;
  CreatedAt: string;
  // Only populated by the global listing (GET /api/audit-logs) -- the
  // per-account/channel/bot AuditLogs arrays already know their own target
  // from the page they're embedded in.
  TargetType?: string;
  TargetID?: number;
  // The target's display name (global listing only); empty when unknown.
  TargetName?: string;
  // True for a private-content view opened in silent mode
  // (TELESRV_ADMIN_PRIVATE_VIEW_SILENT): no password re-entry and no notice to
  // the person, but still audited. The table marks these with a "Silent" badge.
  Silent?: boolean;
};

export type PremiumPlan = {
  Months: number;
  DurationDays: number;
  AmountStars: number;
  Enabled: boolean;
  SortOrder: number;
  Label: string;
  ManagedBy: string;
  Version: number;
  UpdatedAt: number;
};

export type PremiumPlanListResponse = {
  rows: PremiumPlan[];
};

export type AccountRatingEventKind = "stars" | "activity" | "moderation" | "manual" | "recompute";

export type AccountRatingRow = {
  UserID: string;
  Username: string;
  FirstName: string;
  LastName?: string;
  Level: number;
  Stars: string;
  CurrentLevelStars: string;
  NextLevelStars: string;
  HasNextLevel: boolean;
  StarsComponent: string;
  ActivityComponent: string;
  PenaltyComponent: string;
  ManualComponent: string;
  PendingStars: string;
  PendingDate: string;
  ComputedAt: string;
  UpdatedAt: string;
  Version: string;
  Computed: boolean;
};

// Stars ledger audit (cmd/telesrv-admin/stars_ledger.go). int64 fields are
// decimal strings so large values never pass through a float.
export type StarsAccountRow = {
  UserID: string;
  Phone: string;
  SignupEmail?: string;
  Username: string;
  FirstName: string;
  LastName: string;
  Deleted: boolean;
  Balance: string;
  Granted: boolean;
  UpdatedAt: string;
  TxnCount: string;
};

export type StarsTotals = {
  Accounts: string;
  TotalBalance: string;
  AdminCredited: string;
  AdminDebited: string;
};

export type StarsTopResponse = {
  rows: StarsAccountRow[];
  has_more: boolean;
  next_before_id: string;
  totals?: StarsTotals;
};

export type CryptoInvoiceRow = {
  ID: string;
  UserID: string;
  Username: string;
  FirstName: string;
  Deleted: boolean;
  Chain: string;
  Asset: string;
  Stars: string;
  USDCents: string;
  Rate: string;
  Address: string;
  Amount: string;
  Received: string;
  Confirmed: string;
  Surplus: string;
  SurplusResolved: boolean;
  Status: string;
  Late: boolean;
  Confirmations: number;
  TxHash: string;
  TxConfirmations: string;
  TxURL: string;
  AddressURL: string;
  StarsCredited: string;
  CreditedBy: string;
  Note: string;
  CreatedAt: string;
  ExpiresAt: string;
  CreditedAt: string | null;
  // Hosted provider invoices (NOWPayments); "" for the server wallet.
  Provider: string;
  ProviderInvoiceID: string;
  ProviderURL: string;
  ProviderSandbox: boolean;
  ProviderPaymentID: string;
  ProviderStatus: string;
  PayCurrency: string;
  ActuallyPaid: string;
  OutcomeAmount: string;
  OutcomeCurrency: string;
  // Provider payments beyond the one the invoice was settled by (paid
  // twice); Resolution "" = needs the operator.
  Extra: CryptoExtraPayment[] | null;
};

export type CryptoExtraPayment = {
  PaymentID: string;
  Status: string;
  PayCurrency: string;
  PayAmount: string;
  ActuallyPaid: string;
  Resolution: string;
  ResolvedBy: string;
  StarsCredited: string;
  Note: string;
  CreatedAt: string;
};

export type CryptoPayTotals = {
  Invoices: string;
  Credited: string;
  StarsCredited: string;
  USDCredited: string;
  NeedsAttention: string;
};

export type CryptoInvoiceListResponse = {
  rows: CryptoInvoiceRow[];
  has_more: boolean;
  next_before_id: string;
  totals?: CryptoPayTotals;
};

export type StarsLedgerEntryRow = {
  ID: string;
  Amount: string;
  Date: string;
  Reason: string;
  Title: string;
  Description: string;
  PeerType: string;
  PeerID: string;
};

// wave3-money: a bot's or a channel's Stars wallet.
export type StarsWalletStatusRow = {
  Balance: string;
  Available: string;
  Pending: string;
  OverallRevenue: string;
  NextReleaseAt: string;
};

export type StarsWalletEntryRow = {
  ID: string;
  Amount: string;
  Date: string;
  Reason: string;
  PeerType: string;
  PeerID: string;
  ActorID: string;
  Key: string;
  HoldUntil: string;
};

export type StarsWalletResponse = {
  status: StarsWalletStatusRow;
  entries: StarsWalletEntryRow[];
  has_more: boolean;
  next_before_id?: string;
};

export type StarsLedgerResponse = {
  account: StarsAccountRow;
  entries: StarsLedgerEntryRow[];
  has_more: boolean;
  next_before_id: string;
};

export type AccountRatingListResponse = {
  rows: AccountRatingRow[];
  has_more: boolean;
  next_before_id: string;
};

export type AccountRatingEventRow = {
  ID: string;
  UserID: string;
  Kind: AccountRatingEventKind;
  Amount: string;
  Reason: string;
  Actor: string;
  CommandKey: string;
  CreatedAt: string;
};

export type AccountRatingDetail = {
  rating: AccountRatingRow;
  events: AccountRatingEventRow[];
};

export type PremiumPaymentIntent = {
  ID: number;
  FormID: number;
  BuyerUserID: number;
  Kind: "self" | "gift";
  RecipientUserID: number;
  Months: number;
  DurationDays: number;
  AmountStars: number;
  PlanVersion: number;
  Status: "pending" | "paid" | "expired" | "refunded";
  IssuedAt: number;
  ExpiresAt: number;
  PaidAt: number;
  RefundedAt: number;
  StarsTransactionID: number;
  CreatedAt: number;
  UpdatedAt: number;
};

export type AuditLogListResponse = {
  rows: AuditLogRow[];
  // Paging of the global listing (GET /api/audit-logs), newest first.
  has_more?: boolean;
  next_before_id?: number;
};

export type AccountDetail = {
  Account: AccountRow;
  About: string;
  LastSeenAt: number;
  Verified: boolean;
  Scam: boolean;
  Fake: boolean;
  Support: boolean;
  Bot: boolean;
  Deleted?: boolean;
  Restriction: RestrictionRow;
  HasRestriction: boolean;
  Authorizations: AuthorizationRow[];
  AuditLogs: AuditLogRow[];
};

export type ChannelRow = {
  ID: number;
  AccessHash: string;
  CreatorUserID: number;
  Title: string;
  About: string;
  Username: string;
  Broadcast: boolean;
  Megagroup: boolean;
  Forum: boolean;
  Monoforum: boolean;
  Verified: boolean;
  Scam: boolean;
  Fake: boolean;
  Gigagroup: boolean;
  Deleted: boolean;
  AntiSpam: boolean;
  ParticipantsHidden: boolean;
  NoForwards: boolean;
  JoinToSend: boolean;
  JoinRequest: boolean;
  SlowmodeSeconds: number;
  ParticipantsCount: number;
  AdminsCount: number;
  KickedCount: number;
  BannedCount: number;
  TopMessageID: number;
  PinnedMessageID: number;
  PTS: number;
  Date: number;
  CreatedAt: string;
  UpdatedAt: string;
};

export type ChannelDetail = {
  Channel: ChannelRow;
  ChannelJSON: string;
  AuditLogs: AuditLogRow[];
  FeedExcluded: boolean;
};

export type BotRow = {
  ID: number;
  Username: string;
  FirstName: string;
  Verified: boolean;
  Scam: boolean;
  Fake: boolean;
  System: boolean;
  OwnerUserID: number;
  CreatedAt: string;
  UpdatedAt: string;
  // The owner's name, resolved by the server; empty when unknown.
  OwnerFirstName?: string;
  OwnerLastName?: string;
  OwnerUsername?: string;
};

export type BotAPIRequestStatRow = {
  bot_user_id: number;
  bot_username: string;
  method: string;
  status: number;
  error: string;
  count: number;
  last_at: string;
};

export type BotAPIRequestStatsResponse = {
  days: number;
  bot_id: number;
  rows: BotAPIRequestStatRow[];
};

export type BotDetail = {
  Bot: BotRow;
  About: string;
  Description: string;
  OwnerUsername: string;
  AuditLogs: AuditLogRow[];
};

export type MessageRow = {
  OwnerUserID: number;
  BoxID: number;
  PrivateMessageID: number;
  MessageSenderID: number;
  PeerID: number;
  FromUserID: number;
  Date: number;
  Outgoing: boolean;
  Body: string;
  PTS: number;
  Deleted: boolean;
  Media: string;
};

export type GroupMessageRow = {
  ChannelID: number;
  ID: number;
  SenderUserID: number;
  FromPeerType: string;
  FromPeerID: number;
  Date: number;
  Post: boolean;
  Body: string;
  PTS: number;
  Deleted: boolean;
  Media: string;
  ViewsCount: number;
  EditDate: number;
  Pinned: boolean;
};

export type UpdateEventRow = {
  PTS: number;
  PTSCount: number;
  Type: string;
  Date: number;
  JSON: string;
};

export type ChannelUpdateEventRow = {
  PTS: number;
  PTSCount: number;
  Type: string;
  MessageID: number;
  Date: number;
  SenderUserID: number;
  JSON: string;
};

export type OutboxRow = {
  ID: number;
  TargetUserID: number;
  PTS: number;
  EventType: string;
  Status: string;
  Attempts: number;
  CreatedAt: string;
  UpdatedAt: string;
};

export type ModerationPeer = {
  Type: "user" | "channel";
  ID: number;
};

export type ModerationCaseRow = {
  ID: number;
  Target: ModerationPeer;
  Status: string;
  Severity: number;
  AssignedTo: string;
  Version: number;
  ReportCount: number;
  DistinctReporterCount: number;
  FirstReportAt: string;
  LastReportAt: string;
  CreatedAt: string;
  UpdatedAt: string;
};

export type ModerationDecision = {
  ID: number;
  CaseID: number;
  AppealID: number;
  Kind: string;
  Actor: string;
  Reason: string;
  CommandID: string;
  CreatedAt: string;
};

export type ModerationAction = {
  ID: number;
  CaseID: number;
  DecisionID: number;
  Kind: string;
  Payload: Record<string, unknown>;
  Status: string;
  Attempts: number;
  LastError: string;
  CommandID: string;
  CreatedAt: string;
  UpdatedAt: string;
};

export type ModerationAppeal = {
  ID: number;
  CaseID: number;
  AppellantUserID: number;
  Text: string;
  Status: string;
  PreviousCaseStatus: string;
  Reviewer: string;
  ReviewReason: string;
  CreatedAt: string;
  ReviewedAt: string;
};

export type ModerationCaseDetail = {
  Case: ModerationCaseRow;
  ReportIDs: number[];
  Decisions: ModerationDecision[];
  Actions: ModerationAction[];
  Appeals: ModerationAppeal[];
};

export type ModerationReport = {
  ID: number;
  ReporterUserID: number;
  Source: string;
  Target: ModerationPeer;
  Reason: string;
  Option: string;
  Comment: string;
  Items: Array<Record<string, unknown>>;
  MediaHolds: Array<Record<string, unknown>>;
  CreatedAt: string;
};

// GET /api/moderation/people: names behind the ids the moderation pages show.
export type ModerationPerson = {
  id: number;
  first_name: string;
  last_name: string;
  username: string;
  frozen: boolean;
  scam: boolean;
  fake: boolean;
  deleted: boolean;
  bot: boolean;
};

export type ModerationChat = {
  id: number;
  title: string;
  username: string;
  broadcast: boolean;
  megagroup: boolean;
  scam: boolean;
  fake: boolean;
  deleted: boolean;
};

export type ModerationPeople = {
  users: Record<string, ModerationPerson>;
  channels: Record<string, ModerationChat>;
  // case id -> the reason most of its reports give
  categories: Record<string, string>;
  reports: Record<string, { reporter_user_id: number; reason: string; created_at: string }>;
};

export type CollectibleUsernameStatus = "vault" | "owned" | "burned";

export type CollectiblePeerType = "" | "user" | "channel";

export type CollectibleCurrency = "XTR" | "TON" | "USD";

// int64 columns arrive as JSON strings to survive the 2^53 boundary.
export type CollectibleUsernameRow = {
  ID: string;
  Username: string;
  Status: CollectibleUsernameStatus;
  OwnerPeerType: CollectiblePeerType;
  OwnerPeerID: string;
  OwnerUsername: string;
  OwnerName: string;
  PurchaseDate: string;
  Currency: CollectibleCurrency;
  Amount: string;
  CryptoCurrency: string;
  CryptoAmount: string;
  URL: string;
  OriginalOwnerPeerType: string;
  OriginalOwnerPeerID: string;
  OriginalOwnerUsername: string;
  TransferCount: number;
  Version: string;
  // Mirrors the holder's username-registry row: an owned asset can still be
  // hidden from the profile.
  RegistryActive: boolean;
  RegistrySortOrder: number;
  CreatedAt: string;
  UpdatedAt: string;
};

export type CollectibleUsernameTransferKind = "mint" | "transfer" | "revoke" | "burn";

export type CollectibleUsernameTransferRow = {
  ID: string;
  CollectibleID: string;
  Kind: CollectibleUsernameTransferKind;
  FromPeerType: string;
  FromPeerID: string;
  FromUsername: string;
  ToPeerType: string;
  ToPeerID: string;
  ToUsername: string;
  Currency: string;
  Amount: string;
  Actor: string;
  Reason: string;
  CommandKey: string;
  CreatedAt: string;
};

export type CollectibleUsernameListResponse = {
  rows: CollectibleUsernameRow[] | null;
  has_more: boolean;
  next_before_id: string;
};

export type CollectibleUsernameDetail = {
  asset: CollectibleUsernameRow;
  transfers: CollectibleUsernameTransferRow[] | null;
};

// Official platform verification. Every int64 the backend tags `,string` stays a
// decimal string here: application ids, peer ids and the optimistic-locking
// version all outgrow the exact range of a JSON number, and a rounded version
// would send a decision against the wrong revision of the row.
export type VerificationTargetType = "bot" | "channel" | "supergroup" | "user";

export type VerificationStatus =
  | "draft"
  | "submitted"
  | "in_review"
  | "approved"
  | "rejected"
  | "cancelled";

export type VerificationEventKind =
  | "created"
  | "updated"
  | "submitted"
  | "claimed"
  | "approved"
  | "rejected"
  | "cancelled"
  | "revoked"
  | "notified";

export type VerificationApplicationRow = {
  ID: string;
  ApplicantUserID: string;
  ApplicantUsername: string;
  ApplicantName: string;
  TargetType: VerificationTargetType;
  TargetID: string;
  TargetTitle: string;
  TargetUsername: string;
  TargetVerified: boolean;
  Category: string;
  Description: string;
  OfficialWebsite: string;
  // Go marshals an empty slice as null, so both shapes have to be tolerated.
  SocialLinks: string[] | null;
  PressLinks: string[] | null;
  AdditionalNote: string;
  Status: VerificationStatus;
  ReviewerAdminID: string;
  DecisionReason: string;
  // InternalNote is the reviewer handover note: operator-only, never shown to the
  // applicant.
  InternalNote: string;
  CorrelationID: string;
  CreatedAt: string;
  UpdatedAt: string;
  SubmittedAt: string;
  ReviewedAt: string;
  Version: string;
};

export type VerificationEventRow = {
  ID: string;
  Kind: VerificationEventKind;
  FromStatus: string;
  ToStatus: string;
  Actor: string;
  Reason: string;
  Note: string;
  CreatedAt: string;
};

export type VerificationApplicationListResponse = {
  rows: VerificationApplicationRow[] | null;
  has_more: boolean;
  next_before_id: string;
};

export type VerificationApplicationDetail = {
  application: VerificationApplicationRow;
  events: VerificationEventRow[] | null;
  // Both flags describe the target as it is now, not as it was at submission.
  applicant_controls_target: boolean;
  target_verified: boolean;
};

// Counts are decimal strings for the same exactness reason as the ids; the
// backend always sends all six statuses.
export type VerificationCountsResponse = {
  counts: Record<string, string> | null;
};

// Third-party bot verification (core.telegram.org/api/bots/verification): a
// verifier bot marks a peer with its OWN icon and description, rendered before the
// name. It is a different mechanism from the official checkmark above — the two
// never read each other's state — so it gets its own row types rather than reusing
// VerificationApplicationRow.
//
// Every int64 the backend tags `,string` stays a decimal string here: bot ids, peer
// ids, custom emoji document ids and the optimistic-locking version all outgrow the
// exact range of a JSON number.
export type BotVerificationPeerType = "user" | "channel";

export type CustomVerificationRequestStatus = "pending" | "approved" | "rejected" | "revoked";

// MarkCount is tagged `,string` like the ids (it is the count that would cascade
// away with a revocation, read as int64), while VerificationIconRow.UsedByVerifiers
// is a plain number — it counts verifier rows and cannot approach the exactness
// limit. Both are rendered through String(), so neither shape can surprise a cell.
export type BotVerifierRow = {
  BotID: string;
  BotUsername: string;
  BotName: string;
  // IconDocumentID is the custom emoji document the verifier marks with. Clients
  // resolve it through messages.getCustomEmojiDocuments, so an id naming no
  // fetchable document renders as no badge at all.
  IconDocumentID: string;
  IconName: string;
  CompanyName: string;
  DefaultDescription: string;
  // CanModifyCustomDescription mirrors botVerifierSettings flags.1: when false the
  // verifier may only apply DefaultDescription.
  CanModifyCustomDescription: boolean;
  // Enabled is the operator kill switch: a disabled verifier keeps its granted
  // marks but can no longer mark anything new.
  Enabled: boolean;
  GrantedBy: string;
  GrantReason: string;
  MarkCount: string;
  CreatedAt: string;
  UpdatedAt: string;
  Version: string;
};

export type VerificationIconRow = {
  ID: string;
  DocumentID: string;
  // OwnerBotID is "0" for a catalogue entry any verifier may use, and a bot id
  // when the operator reserved the icon for one verifier.
  OwnerBotID: string;
  OwnerBotUsername: string;
  Name: string;
  Active: boolean;
  UsedByVerifiers: number;
  CreatedAt: string;
  UpdatedAt: string;
};

export type CustomVerificationRow = {
  ID: string;
  VerifierBotID: string;
  VerifierBotUsername: string;
  CompanyName: string;
  PeerType: BotVerificationPeerType;
  PeerID: string;
  PeerTitle: string;
  PeerUsername: string;
  // Denormalised at grant time, so a mark keeps the icon it was granted with even
  // after the verifier changes its own.
  IconDocumentID: string;
  Description: string;
  CreatedAt: string;
  UpdatedAt: string;
  Version: string;
};

export type CustomVerificationRequestRow = {
  ID: string;
  VerifierBotID: string;
  VerifierBotUsername: string;
  ApplicantUserID: string;
  ApplicantUsername: string;
  PeerType: BotVerificationPeerType;
  PeerID: string;
  PeerTitle: string;
  PeerUsername: string;
  Reason: string;
  RequestedDescription: string;
  Status: CustomVerificationRequestStatus;
  DecidedBy: string;
  DecisionReason: string;
  // InternalNote is the operator handover note: never shown to the applicant.
  InternalNote: string;
  CorrelationID: string;
  CreatedAt: string;
  UpdatedAt: string;
  ApprovedAt: string;
  RejectedAt: string;
  Version: string;
};

export type BotVerifierListResponse = {
  rows: BotVerifierRow[] | null;
};

export type VerificationIconListResponse = {
  rows: VerificationIconRow[] | null;
};

export type CustomVerificationListResponse = {
  rows: CustomVerificationRow[] | null;
  has_more: boolean;
  next_before_id: string;
};

export type CustomVerificationRequestListResponse = {
  rows: CustomVerificationRequestRow[] | null;
  has_more: boolean;
  next_before_id: string;
};

export type CustomVerificationRequestDetail = {
  request: CustomVerificationRequestRow;
  // The verifier row as it is now: it can be disabled, or revoked entirely, after
  // the application was filed.
  verifier: BotVerifierRow | null;
  // mark_active describes the peer right now, not the application status: an
  // approved application whose mark a verifier later withdrew reads false.
  mark_active: boolean;
};

// Counts are decimal strings for the same exactness reason as the ids; the backend
// always sends all four statuses.
export type BotVerificationCountsResponse = {
  counts: Record<string, string> | null;
};

export type AdminSession = {
  actor: string;
  // The right set the signed session was issued with; ["*"] means everything.
  permissions?: string[] | null;
  // Mirrors the server's TELESRV_HIDE_THIRD_PARTY_VERIFICATION (default true):
  // while true, the panel drops the "Third-party marks" nav entry and its
  // routes, regardless of what permissions the session carries -- the feature
  // is not fully finished. The server also refuses the underlying routes with
  // 404, so this is a UI convenience on top of a real enforcement, not the
  // enforcement itself.
  hide_third_party_verification?: boolean;
  // Mirrors the server's TELESRV_MONETIZATION_ENABLED (default true). False
  // hides the Premium, Stars, Payments, gift and username pages of the
  // Economy section. Missing reads as true (an older admin binary).
  monetization_enabled?: boolean;
  // Mirrors the server's TELESRV_ADMIN_PRIVATE_VIEW_SILENT (default false).
  // When true the private-content gate drops the password field and the
  // "the person is notified" copy, shows a silent-mode banner and a covert
  // indicator; every view is still written to the audit log. Missing reads as
  // false (an older admin binary, or the public server which keeps it off).
  silent_private_view?: boolean;
  // "email" when accounts on this server sign up and sign in with an email
  // (TELESRV_EMAIL_SIGNUP_ENABLE), "phone" otherwise. Missing reads as phone.
  account_identity?: AccountIdentity;
  // False until the first-run setup wizard has been finished -- see
  // identity.Store.SetupPending. Missing/undefined is treated as true (an
  // admin binary older than this field never gates on it), so only an
  // explicit false shows the wizard.
  setup_completed?: boolean;
  // Whether the wizard's storage step is done (.env says where PostgreSQL
  // lives), and whether owpengram-server is listening yet. Missing is read
  // as true/true, like setup_completed.
  storage_configured?: boolean;
  server_ready?: boolean;
  // Random per admin-process-start value -- see the Go handler's doc
  // comment. Used by Server Settings' Restart/Update flow to detect a
  // genuinely new admin process after asking it to bounce.
  boot_id?: string;
  // Every MTProto TL schema layer this server binary can admit and encode
  // for (oldest first) -- the server is multi-layer, so this is the whole
  // supported set, not just the newest one. Shown in the sidebar footer
  // above the build/commit line.
  api_layers?: number[];
  // The release line this binary belongs to ("O8"), and what the daily
  // GitHub check found. `update.available` is true when a newer release is
  // published; `update.url` is its release page (the update itself is manual).
  version?: string;
  update?: {
    enabled: boolean;
    current: string;
    latest?: string;
    available: boolean;
    url?: string;
    notes?: string;
  };
  // This admin binary's own build -- shown under "Version" in the sidebar
  // footer so an operator can tell which build is actually running.
  build?: {
    commit: string;
    short_commit: string;
    dirty: boolean;
    build_time: string;
  };
};

export type AdminLoginResult = AdminSession & {
  csrf_token: string;
};

export type MessageDetail = {
  Message: MessageRow;
  MessageJSON: string;
  DialogJSON: string;
  PrivateJSON: string;
  UpdateEvents: UpdateEventRow[];
  Outbox: OutboxRow[];
};

export type GroupMessageDetail = {
  Message: GroupMessageRow;
  MessageJSON: string;
  ChannelJSON: string;
  UpdateEvents: ChannelUpdateEventRow[];
};

export type CommandResult = {
  command_id: string;
  action: string;
  status: string;
  already_executed: boolean;
  dry_run: boolean;
  target_user_id?: number;
  target_peer?: unknown;
  message: string;
  details?: Record<string, unknown>;
  error?: string;
};

export type StickerSetRow = {
  // String, not number: these are 18-19 digit snowflake ids, past JS's 2^53
  // safe-integer limit.
  ID: string;
  ShortName: string;
  Title: string;
  Count: number;
  Kind: string;
  SystemKey: string;
  Official: boolean;
  Archived: boolean;
  Installed: boolean;
  SortOrder: number;
  CreatedAt: string;
  // Id of the set's first document, for a small list thumbnail — empty when
  // the set has no documents. Same string-not-number reasoning as ID.
  CoverDocumentID: string;
  // PackID names the sticker pack that owns the set ("" for sets made here,
  // by users or by the old seed): the pack sets its title, stickers and
  // order, so those are read-only in the panel.
  PackID: string;
  // FeaturedHidden: the pack keeps the set out of Trending.
  FeaturedHidden: boolean;
};

export type StickerSetListResponse = { rows: StickerSetRow[] };

// StickerPackRow is one imported sticker / emoji pack (see
// docs/sticker-packs.md). The system pack built into the server is never
// listed.
export type StickerPackRow = {
  PackID: string;
  Kind: "stickers" | "emoji";
  Name: string;
  Author: string;
  Description: string;
  Version: number;
  SetCount: number;
  ItemCount: number;
  LiveSets: number;
  Source: string;
  ImportedAt: string;
};

// StickerPackImportResult is stickerpack.Result on the server: what an
// import of one pack did (or, for a dry run, would do).
export type StickerPackImportResult = {
  pack_id: string;
  kind: string;
  name: string;
  version: number;
  from_version?: number;
  source: string;
  status: "imported" | "upgraded" | "repaired" | "up_to_date" | "older_version_ignored";
  dry_run?: boolean;
  sets: number;
  items: number;
  sets_created: number;
  sets_adopted: number;
  sets_updated: number;
  sets_removed: number;
  items_removed: number;
  uploaded: number;
  reused: number;
  reactions?: number;
  effects?: number;
  skipped?: { set_id: string; short_name: string; reason: string }[];
  error?: string;
};

export type StickerPackUploadItem = { document_id: string; name?: string; emoji: string[]; mime: string; bytes: number; has_thumb: boolean };
export type StickerPackUploadSet = {
  id: string;
  short_name: string;
  title: string;
  type: string;
  format: string;
  system_key?: string;
  featured: boolean;
  count: number;
  items?: StickerPackUploadItem[];
};

// StickerPackUpload is a pack uploaded in the panel and checked, waiting for
// the operator to confirm (stickerpack.Upload on the server).
export type StickerPackUpload = {
  upload_id: string;
  file_name: string;
  bytes: number;
  author?: string;
  description?: string;
  license?: string;
  license_note?: string;
  homepage?: string;
  result: StickerPackImportResult;
  expires_at: string;
  sets?: StickerPackUploadSet[];
};

// GifCatalogCategories mirrors domain.GifCatalogCategories -- the titles
// internal/seed/catalog/emoji_groups.json uses for the GIF picker's category
// icons. "" (rendered as "Uncategorized") is always a valid value too.
export const GIF_CATALOG_CATEGORIES = [
  "Love", "Approval", "Disapproval", "Cheers", "Laughter",
  "Astonishment", "Sadness", "Anger", "Neutral", "Doubt", "Silly",
];

export type GifCatalogRow = {
  // String, not number: 18-19 digit snowflake ids, past JS's 2^53
  // safe-integer limit.
  ID: string;
  Title: string;
  DocumentID: string;
  Enabled: boolean;
  SortOrder: number;
  Category: string;
  CreatedBy: string;
  CreatedAt: string;
  // PackID names the GIF pack the entry came from; "" for a panel upload.
  PackID: string;
};

export type GifCatalogListResponse = { rows: GifCatalogRow[] };

// GifPackRow is one imported GIF pack (see docs/gif-packs.md): the live
// version and how many of its GIFs the catalog holds now.
export type GifPackRow = {
  PackID: string;
  Name: string;
  Author: string;
  Description: string;
  Version: number;
  GifCount: number;
  InCatalog: number;
  Source: string;
  ImportedAt: string;
};

// GifPackImportResult is what an import of one GIF pack did (or, for a dry
// run, would do) -- gifpack.Result on the server.
export type GifPackImportResult = {
  pack_id: string;
  name: string;
  version: number;
  from_version?: number;
  source: string;
  status: "imported" | "upgraded" | "repaired" | "up_to_date" | "older_version_ignored";
  dry_run?: boolean;
  uploaded: number;
  reused: number;
  adopted: number;
  removed: number;
  legacy_removed: number;
  error?: string;
};

// GifPackUpload is a pack uploaded in the panel and checked, waiting for the
// operator to confirm the import (gifpack.Upload on the server).
export type GifPackUpload = {
  upload_id: string;
  file_name: string;
  bytes: number;
  author?: string;
  description?: string;
  categories: Record<string, number>;
  result: GifPackImportResult;
  expires_at: string;
  gifs?: { id: string; title: string; category: string; bytes: number }[];
};

// WallpaperLook is how a gallery wallpaper is drawn: colours are 0xRRGGBB
// (1 = solid, 2 = gradient, 3-4 = freeform gradient), intensity is the
// pattern opacity (negative = dark pattern mode), rotation is 0..315 by 45.
export type WallpaperLook = {
  dark: boolean;
  colors?: number[];
  intensity?: number;
  rotation?: number;
  blur?: boolean;
  motion?: boolean;
};

export type GalleryWallpaper = {
  // String: 64-bit ids, past JS's safe-integer limit.
  id: string;
  slug?: string;
  // seed = built-in default set, image = uploaded, fill = solid/gradient.
  kind: "seed" | "image" | "fill";
  default: boolean;
  pattern: boolean;
  hidden: boolean;
  position: number;
  document_id?: string;
  mime_type?: string;
  width?: number;
  height?: number;
  size?: number;
  has_thumb: boolean;
  look: WallpaperLook;
  created_at?: number;
};

export type WallpaperGalleryResponse = {
  // false = the gallery is still the built-in default set.
  customized: boolean;
  wallpapers: GalleryWallpaper[];
  max: number;
  max_upload_bytes: number;
};

// AttachMenuBot is one bot registered for the attachment/side menu
// (GET /api/attach-menu-bots).
export type AttachMenuBot = {
  bot_user_id: string;
  label: string;
  username: string;
  owner_user_id: string;
  review_status: "pending" | "approved" | "disabled";
  promoted: boolean;
  show_in_attach_menu: boolean;
  show_in_side_menu: boolean;
  has_own_icon: boolean;
  enabled_users: number;
  system: boolean;
  reviewed_by: string;
  reviewed_at?: string;
  created_at: string;
};

export type AttachMenuBotsResponse = {
  bots: AttachMenuBot[];
};

// StarGiftCatalogRow is one entry of the admin-curated StarGift storefront.
// Auction/collectible fields are deliberately absent -- see
// cmd/telesrv-admin/readstore.go's StarGiftCatalogRow doc comment.
export type StarGiftCatalogRow = {
  GiftID: string;
  Enabled: boolean;
  SortOrder: number;
  Revision: number;
  Title: string;
  Stars: string;
  ConvertStars: string;
  DocumentID: string;
  SourceFormat: string;
  Width: number;
  Height: number;
  Limited: boolean;
  SoldOut: boolean;
  Birthday: boolean;
  RequirePremium: boolean;
  AvailabilityTotal: number;
  AvailabilityRemains: number;
  Auction: boolean;
  ReceivedCount: string;
  CreatedAt: string;
  UpdatedAt: string;
};

export type StarGiftCatalogListResponse = { rows: StarGiftCatalogRow[] };

export type StarGiftCollectibleAttributeRow = {
  id: string;
  kind: "model" | "pattern" | "backdrop";
  name: string;
  rarity_kind: "permille" | "uncommon" | "rare" | "epic" | "legendary";
  rarity_permille: number;
  crafted: boolean;
  official_document_id: string;
  sort_order: number;
  source_name?: string;
  source_format?: "tgs" | "lottie";
  backdrop_id?: number;
  center_color?: number;
  edge_color?: number;
  pattern_color?: number;
  text_color?: number;
};

export type StarGiftCollectiblePreview = {
  found: boolean;
  gift_id: string;
  revision?: number;
  upgrade_stars?: string;
  supply_total?: number;
  issued?: number;
  slug_prefix?: string;
  models?: StarGiftCollectibleAttributeRow[];
  patterns?: StarGiftCollectibleAttributeRow[];
  backdrops?: StarGiftCollectibleAttributeRow[];
};

// GiftPack is one archive on the operator's shelf, rendered from its own
// manifest. Uploading a pack does not put anything in the catalog: these are
// previewable, and importable whole or one gift at a time.
export type GiftPack = {
  id: string;
  name: string;
  author: string;
  description: string;
  icon: string;
  gifts: GiftPackGift[];
};

export type GiftPackAttr = { id: string; name: string; permille: number; rarity?: string };

export type GiftPackGift = {
  slug: string;
  title: string;
  stars: number;
  convert_stars: number;
  flags: string[];
  upgrade?: {
    stars: number;
    supply: number;
    models: GiftPackAttr[];
    patterns: GiftPackAttr[];
    backdrops: { name: string; center: string; edge: string; pattern: string; text: string; permille: number }[];
  };
};

export type AccountListResponse = {
  query: string;
  limit: number;
  rows: AccountRow[];
  has_more: boolean;
  next_before_id: number;
  next_before_active_us: number;
  listing: boolean;
};

export type AccountStatsResponse = {
  // Live accounts; deleted ones are counted separately.
  total: number;
  deleted?: number;
  online: number;
  // How many accounts each list filter matches across the whole server.
  filters?: { premium: number; verified: number; frozen: number; has_email: number };
};

// SharedDeviceAccount is one account whose authorizations matched a
// SharedDeviceGroup's device fingerprint.
export type SharedDeviceAccount = {
  UserID: number;
  Phone: string;
  SignupEmail?: string;
  Username: string;
  FirstName: string;
  LastName: string;
  ActiveAt: string;
};

// SharedDeviceGroup is a device fingerprint (device model + OS + platform +
// IP) shared by more than one distinct account -- a heuristic multi-account
// signal, not proof (device_model/system_version are client-reported and
// spoofable, and IP alone collides behind NAT/shared wifi/carrier CGNAT).
export type SharedDeviceGroup = {
  DeviceModel: string;
  SystemVersion: string;
  Platform: string;
  IP: string;
  AccountCount: number;
  LastActiveAt: string;
  Accounts: SharedDeviceAccount[];
};

export type SharedDeviceGroupListResponse = {
  limit: number;
  offset: number;
  rows: SharedDeviceGroup[];
  has_more: boolean;
  next_offset: number;
};

export type StorageStatsResponse = {
  PhysicalBytes: string;
  LogicalBytes: string;
  SystemBytes: string;
  DocumentCount: string;
  PhotoCount: string;
  AccountCount: string;
  BackendKind: string;
  // When these totals were computed (RFC 3339). They are cached server-side
  // and refreshed every couple of minutes, so the page says how old they are.
  as_of?: string;
};

export type DashboardCounts = {
  // Live accounts (deleted ones excluded).
  Users: number;
  // Deleted account tombstones; absent on older servers.
  DeletedUsers?: number;
  // Live accounts created in the last 30 UTC days, today included.
  NewUsers30?: number;
  OnlineUsers: number;
  Bots: number;
  BroadcastChannels: number;
  Supergroups: number;
  StickerSets: number;
  EmojiSets: number;
  Gifs: number;
  PendingReports: number;
  PendingVerifications: number;
};

export type HostStatsSnapshot = {
  CPUPercent: number;
  MemUsedBytes: number;
  MemTotalBytes: number;
  DiskFreeBytes: number;
  DiskTotalBytes: number;
  // False when the disk-space sample itself failed (wrong path, not
  // created yet, etc) -- DiskFreeBytes/DiskTotalBytes are stale/zero in
  // that case, not "the disk is actually full". Independent of Ready,
  // which only covers CPU/memory.
  DiskReady: boolean;
  Ready: boolean;
};

export type HostSample = {
  t: number;
  cpu: number;
  mem: number;
};

export type DashboardResponse = {
  counts: DashboardCounts;
  // Absent until the server's first storage count has finished (the
  // overview never waits for it); filled in on a later poll.
  storage?: StorageStatsResponse;
  storage_as_of?: string;
  host?: HostStatsSnapshot;
  // The last ~15 minutes of host samples, oldest first; empty after a restart.
  host_history?: HostSample[];
  update?: { available: boolean; latest?: string; url?: string; notes?: string };
};

// One UTC day of the server's statistics history (server_stats_daily). The
// nullable fields are only known since the live server started collecting
// them and are null for older days.
export type DayActivity = {
  date: string;
  new_users: number;
  messages: number;
  private_messages: number;
  group_messages: number;
  channel_posts: number;
  new_bots: number;
  new_groups: number;
  new_channels: number;
  photos: number;
  documents: number;
  media_bytes: number;
  group_calls: number;
  peak_online: number | null;
  peak_online_at?: string;
  active_users: number | null;
  calls: number | null;
  calls_answered: number | null;
  // Active accounts by "client/os" (android/android, desktop/windows, web/ios, ...).
  apps?: Record<string, number>;
};

export type DashboardActivity = {
  days: DayActivity[];
  active_day: number;
  active_week: number;
  active_month: number;
  // false: the server has no stored history yet (last 30 days, counts only).
  history?: boolean;
  first_day?: string;
  peak_online_all_time: number | null;
  peak_online_all_time_day?: string;
  peak_online_all_time_at?: string;
};

export type ActivityRange = "30" | "90" | "365" | "all";

// An operator's note on one UTC day of the statistics (server_stats_notes),
// e.g. "account count corrected after the abuse cleanup". Several per day.
export type StatsNote = {
  id: number;
  day: string;
  text: string;
  created_at: string;
  created_by: string;
};

// "Online now" over the last 24 hours, one point per 5 minutes.
export type OnlineCurve = {
  points: { t: number; online: number }[];
};

// One content-addressed object in the storage inventory (deduplicated across
// the file_blobs rows that share it). MimeType is the stored uploader hint.
export type StorageObjectRow = {
  Backend: string;
  ObjectKey: string;
  SizeBytes: string;
  ReferenceCount: string;
  MimeType: string;
  CreatedAt: string;
};

export type StorageObjectListResponse = {
  rows: StorageObjectRow[] | null;
  has_more: boolean;
  next_offset: number;
};

// Read-only reconciliation of the active blob backend against file_blobs.
export type StorageOrphanReport = {
  Backend: string;
  Supported: boolean;
  OnDiskCount: number;
  ReferencedCount: number;
  OrphanCount: number;
  OrphanBytes: number;
  YoungCount: number;
  Orphans: { ObjectKey: string; SizeBytes: number }[] | null;
  Truncated: boolean;
};

export type AccountStorageRow = {
  UserID: string;
  Username: string;
  FirstName: string;
  Bytes: string;
  FileCount: string;
};

export type AccountStorageListResponse = {
  rows: AccountStorageRow[] | null;
  has_more: boolean;
  next_offset: number;
};

export type ChannelListResponse = {
  query: string;
  limit: number;
  rows: ChannelRow[];
  has_more: boolean;
  next_before_id: number;
  next_before_updated_us: number;
  listing: boolean;
  // How many chats each list filter matches across the whole server.
  filter_counts?: { channels: number; groups: number; verified: number };
};

export type BotListResponse = {
  query: string;
  limit: number;
  rows: BotRow[];
  has_more: boolean;
  next_before_id: number;
  listing: boolean;
  // How many bots each list filter matches across the whole server.
  filter_counts?: { verified: number; system: number; user: number };
};

export type BroadcastRow = {
  ID: number;
  Message: string;
  TargetMode: string;
  TargetCount: number;
  MaterializedCount: number;
  SentCount: number;
  FailedCount: number;
  EnumerationDone: boolean;
  CreatedBy: string;
  CreatedAt: string;
};

export type BroadcastListResponse = {
  limit: number;
  rows: BroadcastRow[];
  has_more: boolean;
  next_before_id: number;
  // All campaigns, the newest one's creation time, and how many accounts an
  // "All users" broadcast would reach right now.
  summary?: { total: number; last_created_at: string | null; all_users_audience: number };
};

export type EmojiRow = {
  DocumentID: string;
  Alt: string;
  MimeType: string;
  Size: number;
  SetTitle: string;
  CreatedAt: string;
};

export type EmojiListResponse = {
  query: string;
  rows: EmojiRow[];
  has_more: boolean;
  next_before_id: number;
  listing: boolean;
};

export type MessageListResponse = {
  owner_user_id: number;
  peer_id: number;
  before_date: number;
  before_id: number;
  limit: number;
  rows: MessageRow[];
};

export type GroupMessageListResponse = {
  channel_id: number;
  before_date: number;
  before_id: number;
  limit: number;
  rows: GroupMessageRow[];
};

export type ServerIdentity = {
  name: string;
  description: string;
  icon_ext?: string;
  // welcome_message_*_template: raw admin-panel override for the 777000
  // login-notification message, empty when unset (falls back to the
  // TELESRV_WELCOME_MESSAGE_*_TEMPLATE env var, then a built-in default).
  welcome_message_phone_template?: string;
  welcome_message_email_template?: string;
  // default_welcome_message_*_template: the effective fallback text this
  // admin process currently reads (env var if set, else the compiled-in
  // copy) -- shown when the override above is empty.
  default_welcome_message_phone_template: string;
  default_welcome_message_email_template: string;
  // login_code_message_template: raw admin-panel override for the 777000
  // login-code delivery message, empty when unset (falls back to the
  // TELESRV_LOGIN_CODE_MESSAGE_TEMPLATE env var, then a built-in default).
  // Unlike the welcome_message_* templates there is only one -- the
  // message never varies by delivery channel. Must contain the {{code}}
  // placeholder exactly once (enforced server-side on save).
  login_code_message_template?: string;
  // default_login_code_message_template: the effective fallback text this
  // admin process currently reads -- shown when the override above is empty.
  default_login_code_message_template: string;
};

export type EnvField = {
  key: string;
  default_value: string;
  description: string;
  enabled_by_default: boolean;
  sensitive: boolean;
  value: string;
};

export type AccountIdentity = "email" | "phone";

// GET /api/server/sign-in (cmd/telesrv-admin/signin.go).
export type SignInOverview = {
  identity: AccountIdentity;
  accounts?: {
    accounts: number;
    email_signup: number;
    phone_with_email: number;
    phone_only: number;
  };
};

export type EnvGroup = {
  title: string;
  description: string;
  fields: EnvField[];
};

// AttentionItem is a valid but risky state of the server (GET
// /api/server/attention): sign-in by test code, email sign-in without a mail
// server, Premium on sale with payments off.
export type AttentionItem = {
  id: string;
  title: string;
  text: string;
  href: string;
  key?: string;
};

// An invalid .env setting (GET /api/server/config-issues). blocking: the
// server will not start because of it; otherwise the server ignores it and
// runs with the setting's default.
export type ConfigIssue = {
  key: string;
  problem: string;
  blocking: boolean;
};

export type ServerStatus = {
  CtlPID: number;
  CtlAlive: boolean;
  ServerPID: number;
  ServerAlive: boolean;
  AdminPID: number;
  AdminAlive: boolean;
  // Every other service the server uses and has enabled (database, AI model
  // server, voice transcription, mail, ...). Mirrors serviceStatus in
  // cmd/telesrv-admin/services.go; a disabled service has no entry.
  services?: ServiceStatus[];
};

export type ServiceStatus = {
  id: string;
  name: string;
  detail: string;
  up: boolean;
  state: "running" | "reachable" | "down" | "not_ready";
  // A third-party service: the panel only knows it answers ("Reachable").
  // Listed under "External services".
  remote: boolean;
  pid?: number;
  // Why it is down.
  note?: string;
};

// Where PostgreSQL and uploaded media live -- the first-run wizard's storage
// step. Mirrors storageSettings in cmd/telesrv-admin/serverstorage.go.
export type StorageSettings = {
  postgres_mode: "embedded" | "external";
  // The stored connection string with its password shown as ****.
  postgres_dsn: string;
  embedded_dir: string;
  blob_backend: "localfs" | "s3";
  blob_dir: string;
  s3_endpoint: string;
  s3_bucket: string;
  s3_region: string;
  s3_access_key_id: string;
  // Only ever sent to the server, never returned.
  s3_secret_access_key?: string;
  s3_secret_set: boolean;
  s3_use_ssl: boolean;
  s3_path_style: boolean;
  s3_create_bucket: boolean;
  configured: boolean;
};

export type ServerStartupLog = {
  // The currently launching owpengram-server's own log lines, from its
  // startup marker onward. Null/empty before the log file exists yet.
  lines: string[] | null;
};

// One admin console operator. Mirrors AdminConsoleUser in adminusers.go; the
// password hash deliberately has no representation here.
export type AdminConsoleUser = {
  id: number;
  username: string;
  permissions: string[];
  enabled: boolean;
  token_epoch: number;
  created_at: string;
  updated_at: string;
  last_login_at?: string | null;
};

// The built-in operator backed by TELESRV_ADMIN_UI_PASSWORD / _TOKEN. It has no
// database row, so it carries no id and cannot be edited from the panel.
export type AdminConsoleSystemOperator = {
  username: string;
  permissions: string[];
  enabled: boolean;
  system: true;
  // When the built-in operator last signed in; absent when it never has.
  last_login_at?: string;
};

export type AdminConsoleUserList = {
  // Who is looking: their operator id (0 for the built-in login) and whether
  // they hold full access -- only then is Delete offered, never on their own row.
  viewer?: { id: number; full_access: boolean };
  system?: AdminConsoleSystemOperator;
  rows: AdminConsoleUser[];
  // The rights the server is willing to assign, so the editor cannot drift
  // from what the routes actually enforce.
  available_permissions: string[];
};


// The two branding fields the login screen may read without a session.
export type PublicBranding = {
  name: string;
  has_icon: boolean;
};

// --- Payments (internal/app/cryptopay) --------------------------------------

// A payment provider card (cryptopay ProviderSummary). Never holds a
// credential, not even a masked one.
export type PaymentProviderState = "enabled" | "disabled" | "not_configured" | "problem";

export type PaymentProvider = {
  id: string;
  name: string;
  kind: "crypto" | "card" | "other" | string;
  kind_label: string;
  summary: string;
  website?: string;
  dashboard?: string;
  setup: string[];
  fees?: string;
  method_title: string;
  method_hint?: string;
  supports_connection_test: boolean;
  supports_test_mode: boolean;
  enabled: boolean;
  configured: boolean;
  ready: boolean;
  test_mode: boolean;
  state: PaymentProviderState;
  state_text: string;
  problems: string[];
  open_invoices: number;
  needs_attention: number;
  updated_by?: string;
  updated_at?: string;
  settings_version: number;
};

// A way to pay the checkout offers now (an enabled, working provider).
export type PaymentMethod = {
  id: string;
  title: string;
  hint?: string;
  kind: string;
  provider: string;
  test_mode: boolean;
};

export type PaymentsPricing = {
  currency: string;
  packages_setting: CryptoSettingValue;
  settings_version: number;
  package_rows: CryptoPackageRow[] | null;
  minimum_usd?: string;
  minimum_note?: string;
  apply_error?: string;
};

export type PaymentsOverview = {
  available: boolean;
  methods: PaymentMethod[];
  providers: PaymentProvider[];
  pricing: PaymentsPricing;
};

// --- NOWPayments settings (internal/app/cryptopay provider.go) -------------

// One crypto payment setting: the value in effect, whether it was saved in
// the admin panel or is the built-in default, and that default.
export type CryptoSettingValue = { value: string; source: "panel" | "default"; default: string };

// One Stars package of the settings table. offered: on sale (not below the
// minimum payment); added: the minimum package the server adds.
export type CryptoPackageRow = { stars: number; usd: string; offered: boolean; added: boolean };

// Crypto payments settings (NOWPayments). provider "nowpayments" = on,
// "off" = off. The API key and IPN secret are never sent back: only whether
// they are set and a masked hint.
export type CryptoProviderView = {
  provider: "nowpayments" | "off" | string;
  enabled: boolean;
  active: boolean;
  sandbox: boolean;
  api_base_url: string;
  api_key_set: boolean;
  api_key_hint?: string;
  ipn_secret_set: boolean;
  ipn_secret_hint?: string;
  ipn_callback_url: string;
  return_url_example: string;
  // The buyer pays NOWPayments' fees on top of the price (is_fee_paid_by_user).
  fee_paid_by_user: boolean;
  // The payout currency the minimum payment is measured for.
  payout_currency: string;
  payout_currency_set: boolean;
  packages: string[];
  minimum_usd?: string;
  minimum_note?: string;
  package_rows: CryptoPackageRow[] | null;
  packages_setting: CryptoSettingValue;
  settings_version: number;
  apply_error?: string;
  problems: string[];
  version: number;
  updated_by?: string;
  updated_at?: string;
  open_invoices: number;
  needs_attention: number;
  credentials_sealed: boolean;
};

export type CryptoProviderTestResult = {
  base_url: string;
  sandbox: boolean;
  status_ok: boolean;
  status_error?: string;
  key_ok: boolean;
  key_error?: string;
  coins: number;
  coins_sample?: string[];
};

// Account trace and IP bans (/api/evasion/*). Every int64 id arrives as a string.
export type EvasionPeer = {
  user_id: string;
  name: string;
  username: string;
  bot: boolean;
  deleted: boolean;
  frozen: boolean;
  frozen_until?: string;
  found: boolean;
};

export type EvasionLinkReason = { code: string; detail?: string; weight: number };

export type EvasionLink = {
  user_id: string;
  linked_user_id: string;
  score: number;
  reasons: EvasionLinkReason[] | null;
  user: EvasionPeer;
  linked: EvasionPeer;
};

export type EvasionLoginRecord = {
  id: string;
  user_id: string;
  session: string;
  ip: string;
  subnet: string;
  event: string;
  device_model: string;
  platform: string;
  system_version: string;
  app_version: string;
  api_id: number;
  layer: number;
  lang_code: string;
  first_seen_at: string;
  last_seen_at: string;
};

export type EvasionProfileChange = {
  id: string;
  peer_type: string;
  peer_id: string;
  field: string;
  old_value: string;
  new_value: string;
  changed_at: string;
};

export type AccountEvasion = {
  user_id: string;
  login_history: EvasionLoginRecord[] | null;
  name_history: EvasionProfileChange[] | null;
  live: EvasionLink[] | null;
  live_error?: string;
  retention_days: number;
};

export type EvasionIPBan = {
  id: string;
  network: string;
  reason: string;
  actor: string;
  created_at: string;
  expires_at: string;
  lifted_by?: string;
  lifted_at?: string;
  active: boolean;
};
