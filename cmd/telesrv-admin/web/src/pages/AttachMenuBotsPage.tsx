import { useEffect, useMemo, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column } from "../components/DataTable";
import { RefreshCw } from "../components/icons";
import { Alert, Badge, Metric, PageFrame } from "../components/ui";
import { formatDate, formatRelative } from "../lib/format";
import { permissionBotsManage, useCan } from "../permissions";
import type { AttachMenuBot, AttachMenuBotsResponse } from "../types";

// Bots registered for the attachment (paperclip) and side menu. A bot
// registers itself by setting a web app menu button; clients see it only
// after it is approved here, and then only the users who added it -- unless
// it is also promoted, which offers it to everyone. Built-in bots never get
// an entry.

function statusBadge(bot: AttachMenuBot) {
  if (bot.review_status === "approved") {
    return <Badge tone="good">{bot.promoted ? "Approved, promoted" : "Approved"}</Badge>;
  }
  if (bot.review_status === "disabled") return <Badge tone="warn">{"Disabled"}</Badge>;
  return <Badge>{"Pending review"}</Badge>;
}

export function AttachMenuBotsPage({ navigate }: { navigate: (href: string) => void }) {
  const canManage = useCan(permissionBotsManage);
  const [data, setData] = useState<AttachMenuBotsResponse | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function load() {
    setBusy(true);
    setError("");
    try {
      setData(await api.attachMenuBots());
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => { void load(); }, []);

  const bots = data?.bots ?? [];
  const counts = useMemo(() => ({
    pending: bots.filter((b) => b.review_status === "pending").length,
    approved: bots.filter((b) => b.review_status === "approved").length,
    promoted: bots.filter((b) => b.review_status === "approved" && b.promoted).length
  }), [bots]);

  function review(bot: AttachMenuBot, label: string, status: string, promoted: boolean, tone: "primary" | "warn" | "danger" | "neutral") {
    return (
      <ActionButton
        compact
        tone={tone}
        label={label}
        path="/api/actions/set-attach-menu-bot-review"
        payload={() => ({ bot_user_id: bot.bot_user_id, status, promoted })}
        onDone={() => void load()}
      />
    );
  }

  const columns: Column<AttachMenuBot>[] = [
    {
      key: "bot",
      label: "Bot",
      sortValue: (row) => row.label,
      render: (row) => (
        <div>
          <strong>{row.label}</strong>
          {row.username && <div className="muted-cell">{`@${row.username}`}</div>}
        </div>
      )
    },
    { key: "status", label: "Status", sortValue: (row) => row.review_status, render: (row) => statusBadge(row) },
    {
      key: "where",
      label: "Shown in",
      render: (row) => [row.show_in_attach_menu ? "attachment menu" : "", row.show_in_side_menu ? "side menu" : ""].filter(Boolean).join(", ") || "-"
    },
    { key: "users", label: "Added by", align: "right", firstDir: "desc", sortValue: (row) => row.enabled_users, render: (row) => `${row.enabled_users} users` },
    { key: "icon", label: "Icon", render: (row) => (row.has_own_icon ? "Own" : "Server default") },
    {
      key: "reviewed",
      label: "Reviewed",
      sortValue: (row) => row.reviewed_at ?? "",
      render: (row) => (row.reviewed_at ? <span title={formatDate(row.reviewed_at)}>{`${formatRelative(row.reviewed_at)} by ${row.reviewed_by || "-"}`}</span> : "-")
    },
    {
      key: "actions",
      label: "",
      render: (row) =>
        canManage && !row.system ? (
          <div className="row-actions" onClick={(event) => event.stopPropagation()}>
            {row.review_status !== "approved" && review(row, "Approve", "approved", false, "primary")}
            {row.review_status === "approved" && !row.promoted && review(row, "Promote to everyone", "approved", true, "warn")}
            {row.review_status === "approved" && row.promoted && review(row, "Stop promoting", "approved", false, "neutral")}
            {row.review_status !== "disabled" && review(row, "Disable", "disabled", false, "danger")}
          </div>
        ) : null
    }
  ];

  return (
    <PageFrame
      title={"Attach menu bots"}
      eyebrow={"Bots offered in the attachment (paperclip) and side menu of the apps"}
      actions={
        <button className="btn" type="button" onClick={() => void load()} disabled={busy}>
          <RefreshCw size={15} /> {"Refresh"}
        </button>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"Pending review"} value={String(counts.pending)} tone={counts.pending > 0 ? "warn" : undefined} loading={!data && busy} />
        <Metric label={"Approved"} value={String(counts.approved)} loading={!data && busy} />
        <Metric label={"Promoted to everyone"} value={String(counts.promoted)} loading={!data && busy} />
      </div>
      <p className="wallpaper-note">
        {"A bot registers itself by setting a web app menu button. Pending and disabled bots are hidden from every app. "}
        {"An approved bot is listed only for the people who added it (from its profile or a startattach link); "}
        {"promoting it puts it into everyone's attachment menu, so promote only bots you trust."}
      </p>
      <DataTable
        columns={columns}
        rows={bots}
        rowKey={(row) => row.bot_user_id}
        onRowClick={(row) => navigate(`/bots/${row.bot_user_id}`)}
        loading={busy && !data}
        empty={"No bot has registered for the attachment menu."}
      />
    </PageFrame>
  );
}
