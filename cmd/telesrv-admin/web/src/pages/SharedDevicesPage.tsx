import { Smartphone } from "@gravity-ui/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { DataTable, type Column } from "../components/DataTable";
import { IdentityCell, RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Pager, type PageSize } from "../components/Pager";
import { Alert, Badge, Metric, PageFrame, SectionHead } from "../components/ui";
import { displayContact, displayName, formatRelative } from "../lib/format";
import { useAccountIdentity } from "../permissions";
import type { Navigate } from "../routing";
import type { SharedDeviceGroup } from "../types";

type SharedAccount = SharedDeviceGroup["Accounts"][number];

// SharedDevicesPage surfaces authorizations that look like they came from the
// same physical device but belong to different accounts -- a lead worth
// investigating for multi-accounting, not a verdict: device_model and
// system_version are self-reported by the client and easy to spoof, and a
// matching IP alone is common and innocent behind NAT, shared wifi, or
// carrier CGNAT. Treat every group here as "worth a look", not "guilty".
export function SharedDevicesPage({ navigate }: { navigate: Navigate }) {
  const [groups, setGroups] = useState<SharedDeviceGroup[]>([]);
  const [hasMore, setHasMore] = useState(false);
  // offsets of every page before the current one, for "Previous".
  const [history, setHistory] = useState<number[]>([]);
  const [offset, setOffset] = useState(0);
  const [nextOffset, setNextOffset] = useState(0);
  const [limit, setLimit] = useState<PageSize>(20);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function load(at: number): Promise<boolean> {
    setBusy(true);
    setError("");
    const params = new URLSearchParams({ limit: String(limit), offset: String(at) });
    try {
      const result = await api.sharedDeviceGroups(params);
      setGroups(result.rows ?? []);
      setNextOffset(result.next_offset);
      setHasMore(Boolean(result.has_more));
      return true;
    } catch (err) {
      setError(errorMessage(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  function reload() {
    setHistory([]);
    setOffset(0);
    void load(0);
  }

  useEffect(() => {
    reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [limit]);

  async function goNext() {
    if (!hasMore) return;
    if (await load(nextOffset)) {
      setHistory((prev) => [...prev, offset]);
      setOffset(nextOffset);
    }
  }

  async function goPrev() {
    if (history.length === 0) return;
    const at = history[history.length - 1];
    if (await load(at)) {
      setHistory((prev) => prev.slice(0, -1));
      setOffset(at);
    }
  }

  const totalFlaggedAccounts = groups.reduce((sum, group) => sum + group.AccountCount, 0);
  const contactLabel = useAccountIdentity() === "email" ? "Email" : "Phone";

  const columns: Column<SharedAccount>[] = [
    {
      key: "name",
      label: "Account",
      sortValue: (a) => displayName(a),
      render: (a) => (
        <IdentityCell id={a.UserID} name={displayName(a) === "-" ? `User ${a.UserID}` : displayName(a)} firstName={a.FirstName} lastName={a.LastName} username={a.Username} sub={`ID ${a.UserID}`} />
      )
    },
    { key: "phone", label: contactLabel, sortValue: (a) => displayContact(a), render: (a) => displayContact(a) || <span className="muted-cell">—</span> },
    {
      key: "active",
      label: "Active from this device",
      firstDir: "desc",
      sortValue: (a) => new Date(a.ActiveAt).getTime() || 0,
      render: (a) => <RelativeTime value={a.ActiveAt} />
    }
  ];

  return (
    <PageFrame
      title={"Shared devices"}
      actions={
        <RefreshButton busy={busy} onClick={reload} />
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="metric-row">
        <Metric label={"Device groups on page"} value={String(groups.length)} />
        <Metric label={"Accounts flagged on page"} value={String(totalFlaggedAccounts)} tone="warn" />
      </div>
      <p className="about-text">
        {"Each group below is one device (same model, system, platform and IP address) that more than one account signed in from. "}
        {"The app reports its own model and system, and many people can share an IP address, so treat a group as a lead, not proof."}
      </p>

      <div className="stacked-sections">
        {groups.map((group) => (
          <section className="section-block" key={`${group.DeviceModel}|${group.SystemVersion}|${group.Platform}|${group.IP}`}>
            <SectionHead
              title={group.DeviceModel || "Unknown device"}
              text={`${group.Platform || "Unknown platform"} ${group.SystemVersion} · ${group.IP} · last active ${formatRelative(group.LastActiveAt)}`}
              action={<Badge tone="warn"><Smartphone width={12} height={12} /> {`${group.AccountCount} accounts`}</Badge>}
            />
            <DataTable
              columns={columns}
              rows={group.Accounts}
              rowKey={(a) => a.UserID}
              onRowClick={(a) => navigate(`/accounts/${a.UserID}`)}
              rowHref={(a) => `/accounts/${a.UserID}`}
              navigate={navigate}
              defaultSort={{ key: "active", dir: "desc" }}
            />
          </section>
        ))}
        {groups.length === 0 && !busy && <p className="about-text empty-centered">{"No device is shared by more than one account."}</p>}
      </div>

      <Pager
        start={offset}
        count={groups.length}
        note={"Device groups, most recently active first"}
        limit={limit}
        onLimit={setLimit}
        hasPrev={history.length > 0}
        hasNext={hasMore}
        onPrev={() => void goPrev()}
        onNext={() => void goNext()}
        busy={busy}
      />
    </PageFrame>
  );
}
