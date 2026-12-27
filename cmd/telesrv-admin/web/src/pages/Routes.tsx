import type { ReactNode } from "react";
import { type Navigate, type RouteState } from "../routing";
import { AccountDetailPage } from "./AccountDetailPage";
import { AccountsPage } from "./AccountsPage";
import { SharedDevicesPage } from "./SharedDevicesPage";
import { CollectibleUsernameDetailPage } from "./CollectibleUsernameDetailPage";
import { CollectibleUsernamesPage } from "./CollectibleUsernamesPage";
import { ChannelDetailPage } from "./ChannelDetailPage";
import { ChannelsPage } from "./ChannelsPage";
import { BotDetailPage } from "./BotDetailPage";
import { BotsPage } from "./BotsPage";
import { AttachMenuBotsPage } from "./AttachMenuBotsPage";
import { BroadcastsPage } from "./BroadcastsPage";
import { Dashboard } from "./Dashboard";
import { IPBansPage } from "./IPBansPage";
import { MessagesPage } from "./MessagesPage";
import { StickerSetsPage } from "./StickerSetsPage";
import { GifCatalogPage } from "./GifCatalogPage";
import { WallpapersPage } from "./WallpapersPage";
import { AdminUsersPage } from "./AdminUsersPage";
import { AuditLogPage } from "./AuditLogPage";
import { PremiumPlansPage } from "./PremiumPlansPage";
import { StarsDetailPage } from "./StarsDetailPage";
import { StarsPage } from "./StarsPage";
import { PaymentsPage } from "./PaymentsPage";
import { AccountRatingDetailPage } from "./AccountRatingDetailPage";
import { AccountRatingsPage } from "./AccountRatingsPage";
import { StarGiftCatalogPage } from "./StarGiftCatalogPage";
import { GiveGiftsPage } from "./GiveGiftsPage";
import { ServerSettingsPage } from "./ServerSettingsPage";
import { ModerationCaseDetailPage } from "./ModerationCaseDetailPage";
import { ModerationCasesPage } from "./ModerationCasesPage";
import { StoragePage } from "./StoragePage";
import { BotVerificationPage } from "./BotVerificationPage";
import { BotVerificationRequestPage } from "./BotVerificationRequestPage";
import { VerificationDetailPage } from "./VerificationDetailPage";
import { VerificationPage } from "./VerificationPage";
import {
  MonetizationOffGate,
  PermissionGate,
  ThirdPartyVerificationHiddenGate,
  permissionAccountsRead,
  permissionAdminsManage,
  permissionAuditRead,
  permissionBotVerificationReview,
  permissionBotsRead,
  permissionBroadcastsRead,
  permissionChannelsRead,
  permissionContentRead,
  permissionDashboardRead,
  permissionMessagesRead,
  permissionModerationReview,
  permissionPremiumManage,
  permissionRatingsRead,
  permissionServerManage,
  permissionStarGiftsRead,
  permissionStarGiftsManage,
  permissionStarsRead,
  permissionStorageRead,
  permissionUsernamesRead,
  permissionVerificationReview
} from "../permissions";

export function Routes({ route, navigate }: { route: RouteState; navigate: Navigate }) {
  // Every section is wrapped in the right it needs. Without this the page
  // rendered, fired its request, and showed the backend's "permission X is
  // required" as a red bar over an empty table -- an error where a refusal
  // belongs. Gating here means the request is never made either.
  const gate = (permission: string, node: ReactNode) => (
    <PermissionGate navigate={navigate} permission={permission}>{node}</PermissionGate>
  );
  // Premium, Stars, Payments, gift and username pages: hidden from the menu
  // while TELESRV_MONETIZATION_ENABLED=false; a direct URL explains why.
  const moneyGate = (permission: string, node: ReactNode) => (
    <MonetizationOffGate navigate={navigate}>{gate(permission, node)}</MonetizationOffGate>
  );
  const accountID = route.path.match(/^\/accounts\/(\d+)$/)?.[1];
  const channelID = route.path.match(/^\/channels\/(\d+)$/)?.[1];
  const botID = route.path.match(/^\/bots\/(\d+)$/)?.[1];
  const moderationCaseID = route.path.match(/^\/moderation\/(\d+)$/)?.[1];
  // int64 ids stay strings so large values never lose precision.
  const collectibleUsernameID = route.path.match(/^\/collectible-usernames\/(\d+)$/)?.[1];
  const verificationID = route.path.match(/^\/verification\/(\d+)$/)?.[1];
  const accountRatingUserID = route.path.match(/^\/account-ratings\/(\d+)$/)?.[1];
  const starsUserID = route.path.match(/^\/stars\/(\d+)$/)?.[1];
  // Third-party verification: a separate section with its own rights, matched before
  // the official one so neither prefix can shadow the other.
  const botVerificationRequestID = route.path.match(/^\/bot-verification\/(\d+)$/)?.[1];
  if (botVerificationRequestID) {
    return (
      <ThirdPartyVerificationHiddenGate navigate={navigate}>
        <PermissionGate navigate={navigate} permission={permissionBotVerificationReview}>
          <BotVerificationRequestPage id={botVerificationRequestID} navigate={navigate} />
        </PermissionGate>
      </ThirdPartyVerificationHiddenGate>
    );
  }
  if (route.path === "/bot-verification") {
    return (
      <ThirdPartyVerificationHiddenGate navigate={navigate}>
        <PermissionGate navigate={navigate} permission={permissionBotVerificationReview}>
          <BotVerificationPage navigate={navigate} />
        </PermissionGate>
      </ThirdPartyVerificationHiddenGate>
    );
  }
  // The detail match has to be tested before the exact "/verification" branch, and
  // the whole section is wrapped in the permission gate so a direct URL explains
  // itself instead of rendering an empty queue.
  if (verificationID) {
    return (
      <PermissionGate navigate={navigate} permission={permissionVerificationReview}>
        <VerificationDetailPage id={verificationID} navigate={navigate} />
      </PermissionGate>
    );
  }
  if (route.path === "/verification") {
    return (
      <PermissionGate navigate={navigate} permission={permissionVerificationReview}>
        <VerificationPage navigate={navigate} />
      </PermissionGate>
    );
  }
  if (collectibleUsernameID) {
    return moneyGate(permissionUsernamesRead, <CollectibleUsernameDetailPage id={collectibleUsernameID} navigate={navigate} />);
  }
  if (route.path === "/collectible-usernames") {
    return moneyGate(permissionUsernamesRead, <CollectibleUsernamesPage navigate={navigate} />);
  }
  if (route.path === "/storage") {
    return gate(permissionStorageRead, <StoragePage navigate={navigate} />);
  }
  if (accountID) {
    return gate(permissionAccountsRead, <AccountDetailPage id={Number(accountID)} navigate={navigate} initialTab={route.search.get("tab")} />);
  }
  if (channelID) {
    return gate(permissionChannelsRead, <ChannelDetailPage id={Number(channelID)} navigate={navigate} initialTab={route.search.get("tab")} />);
  }
  if (botID) {
    return gate(permissionBotsRead, <BotDetailPage id={Number(botID)} navigate={navigate} />);
  }
  if (moderationCaseID) {
    return gate(permissionModerationReview, <ModerationCaseDetailPage id={Number(moderationCaseID)} navigate={navigate} />);
  }
  if (route.path === "/accounts/shared-devices") {
    return gate(permissionAccountsRead, <SharedDevicesPage navigate={navigate} />);
  }
  if (route.path === "/accounts") {
    return gate(permissionAccountsRead, <AccountsPage navigate={navigate} />);
  }
  if (route.path === "/channels") {
    return gate(permissionChannelsRead, <ChannelsPage navigate={navigate} />);
  }
  if (route.path === "/bots") {
    return gate(permissionBotsRead, <BotsPage navigate={navigate} />);
  }
  if (route.path === "/attach-menu") {
    return gate(permissionBotsRead, <AttachMenuBotsPage navigate={navigate} />);
  }
  if (route.path === "/ip-bans") {
    return gate(permissionModerationReview, <IPBansPage />);
  }
  if (route.path === "/moderation") {
    return gate(permissionModerationReview, <ModerationCasesPage navigate={navigate} />);
  }
  if (route.path === "/broadcasts") {
    return gate(permissionBroadcastsRead, <BroadcastsPage />);
  }
  if (route.path === "/emoji") {
    return gate(permissionContentRead, <StickerSetsPage kind="emoji" />);
  }
	if (route.path === "/stickers") {
		return gate(permissionContentRead, <StickerSetsPage kind="stickers" />);
	}
  if (route.path === "/gif-catalog") {
    return gate(permissionContentRead, <GifCatalogPage />);
  }
  if (route.path === "/wallpapers") {
    return gate(permissionContentRead, <WallpapersPage />);
  }
  if (route.path === "/admin-users") {
    return (
      <PermissionGate navigate={navigate} permission={permissionAdminsManage}>
        <AdminUsersPage />
      </PermissionGate>
    );
  }
  if (route.path === "/audit-log") {
    return gate(permissionAuditRead, <AuditLogPage navigate={navigate} />);
  }
  if (route.path === "/premium") {
    return moneyGate(permissionPremiumManage, <PremiumPlansPage />);
  }
  if (starsUserID) {
    return moneyGate(permissionStarsRead, <StarsDetailPage userID={starsUserID} navigate={navigate} />);
  }
  if (route.path === "/stars") {
    return moneyGate(permissionStarsRead, <StarsPage navigate={navigate} />);
  }
  // /crypto-payments is the section's old address (bookmarks).
  if (route.path === "/payments" || route.path === "/crypto-payments") {
    return moneyGate(permissionStarsRead, <PaymentsPage navigate={navigate} />);
  }
  if (accountRatingUserID) {
    return gate(permissionRatingsRead, <AccountRatingDetailPage userID={accountRatingUserID} navigate={navigate} />);
  }
  if (route.path === "/account-ratings") {
    return gate(permissionRatingsRead, <AccountRatingsPage navigate={navigate} />);
  }
  if (route.path === "/star-gift-catalog") {
    return moneyGate(permissionStarGiftsRead, <StarGiftCatalogPage />);
  }
  if (route.path === "/give-gifts") {
    return moneyGate(permissionStarGiftsManage, <GiveGiftsPage navigate={navigate} />);
  }
  if (route.path === "/server-settings") {
    return (
      <PermissionGate navigate={navigate} permission={permissionServerManage}>
        <ServerSettingsPage focusKey={route.search.get("key") ?? ""} navigate={navigate} routeKey={route} />
      </PermissionGate>
    );
  }
  // Both tabs keep their own path so a link to one still opens on it -- the
  // tab is a view of /messages, not a hidden bit of component state.
  if (route.path === "/messages" || route.path.startsWith("/messages/")) {
    return gate(permissionMessagesRead, (
      <MessagesPage
        navigate={navigate}
        tab={route.path.startsWith("/messages/groups") ? "groups" : "private"}
        onTab={(tab) => navigate(tab === "groups" ? "/messages/groups" : "/messages/private")}
      />
    ));
  }
  return gate(permissionDashboardRead, <Dashboard navigate={navigate} />);
}
