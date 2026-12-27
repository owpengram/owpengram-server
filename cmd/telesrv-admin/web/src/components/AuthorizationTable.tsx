import { Cable, LogOut, ShieldCheck } from "./icons";
import { useEffect, useMemo, useState } from "react";
import { RelativeTime } from "./kit";
import type { AuthorizationRow } from "../types";
import { ActionButton, type ConfirmTarget } from "./ActionButton";
import { EmptyRow } from "./ui";

// AuthorizationTable lists an account's signed-in devices. Signing a device
// out cannot be undone from here (the person has to sign in again), so every
// sign-out is a destructive action with a confirmation.
export function AuthorizationTable({ rows, userID, target, onDone }: { rows: AuthorizationRow[]; userID: number; target?: ConfirmTarget; onDone: () => void }) {
  const [removedHashes, setRemovedHashes] = useState<Set<string>>(() => new Set());

  useEffect(() => {
    setRemovedHashes(new Set());
  }, [userID]);

  const visibleRows = useMemo(
    () => rows.filter((row) => !removedHashes.has(row.Hash)),
    [rows, removedHashes]
  );

  function afterRevoke(mutator: (previous: Set<string>) => Set<string>) {
    setRemovedHashes((previous) => mutator(previous));
    onDone();
  }

  return (
    <div className="authorization-block">
      <div className="table-wrap">
        <table className="data-table authorization-table">
          <thead>
            <tr>
              <th>{"Device"}</th>
              <th>{"Platform"}</th>
              <th>{"IP"}</th>
              <th>{"Last active"}</th>
              <th className="device-actions-head">{"Actions"}</th>
            </tr>
          </thead>
          <tbody>
            {visibleRows.map((row) => (
              <tr key={row.Hash}>
                <td className="device-text">{row.DeviceModel} {row.SystemVersion}</td>
                <td className="device-text">{row.Platform} {row.AppVersion}</td>
                <td>{row.IP}</td>
                <td><RelativeTime value={row.ActiveAt} /></td>
                <td className="device-actions-cell">
                  <div className="device-actions">
                    <ActionButton
                      label={"Sign out"}
                      icon={<LogOut size={13} />}
                      compact
                      tier="destructive"
                      target={target}
                      consequence={`${deviceName(row)} is signed out and has to sign in again.`}
                      confirmLabel={"Sign out device"}
                      path="/api/actions/revoke-sessions"
                      payload={() => ({ user_id: userID, hash: row.Hash })}
                      onDone={() => afterRevoke((previous) => new Set([...previous, row.Hash]))}
                    />
                    <ActionButton
                      label={"Sign out others"}
                      icon={<ShieldCheck size={13} />}
                      compact
                      tier="destructive"
                      target={target}
                      consequence={`Every other device of this account is signed out; only ${deviceName(row)} stays signed in.`}
                      confirmLabel={"Sign out other devices"}
                      path="/api/actions/revoke-sessions"
                      payload={() => ({ user_id: userID, keep_hash: row.Hash })}
                      onDone={() => afterRevoke(() => new Set(rows.filter((item) => item.Hash !== row.Hash).map((item) => item.Hash)))}
                    />
                  </div>
                </td>
              </tr>
            ))}
            {visibleRows.length === 0 && <EmptyRow colSpan={5} />}
          </tbody>
        </table>
      </div>
      <div className="authorization-revoke-all">
        <ActionButton
          label={"Sign out everywhere"}
          icon={<Cable size={15} />}
          tone="danger"
          tier="destructive"
          target={target}
          consequence={"Every device of this account is signed out. The person has to sign in again on each of them."}
          confirmLabel={"Sign out all devices"}
          disabled={visibleRows.length === 0}
          path="/api/actions/revoke-sessions"
          payload={() => ({ user_id: userID, revoke_all: true })}
          onDone={() => afterRevoke(() => new Set(rows.map((item) => item.Hash)))}
        />
      </div>
    </div>
  );
}

function deviceName(row: AuthorizationRow): string {
  return `${row.DeviceModel} ${row.SystemVersion}`.trim() || "This device";
}
