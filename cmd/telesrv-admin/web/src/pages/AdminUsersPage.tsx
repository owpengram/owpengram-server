import { KeyRound, Lock, ShieldCheck, Trash2, UserPlus } from "../components/icons";
import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { RelativeTime } from "../components/kit";
import { RefreshButton } from "../components/Menu";
import { Modal, ModalHead } from "../components/Modal";
import { Alert, EmptyRow, LoadingRow, PageFrame } from "../components/ui";
import { groupPermissions, permissionAll, permissionHint, permissionTitle } from "../permissions";
import type { AdminConsoleUser, AdminConsoleSystemOperator } from "../types";

// The operator-accounts screen. The table only reports; every change happens in
// a modal. Creating an operator, changing access and setting a password are
// routine edits (no reason asked, recorded in the audit log); deleting one is
// irreversible and asks for the username to be typed.
//
// Everything here is additionally enforced server-side by admins.manage --
// hiding the section is a convenience, not the boundary.
export function AdminUsersPage() {
  const [rows, setRows] = useState<AdminConsoleUser[]>([]);
  const [system, setSystem] = useState<AdminConsoleSystemOperator | null>(null);
  const [available, setAvailable] = useState<string[]>([]);
  const [viewer, setViewer] = useState<{ id: number; full_access: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<AdminConsoleUser | null>(null);
  const [resetting, setResetting] = useState<AdminConsoleUser | null>(null);
  const [creating, setCreating] = useState(false);

  async function load() {
    setBusy(true);
    setError("");
    try {
      const result = await api.adminUsers();
      setRows(result.rows ?? []);
      setSystem(result.system ?? null);
      setAvailable(result.available_permissions ?? []);
      setViewer(result.viewer ?? null);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
      setLoaded(true);
    }
  }

  useEffect(() => {
    void load();
  }, []);

  return (
    <PageFrame
      title={"Operators"}
      actions={
        <>
          <RefreshButton onClick={() => void load()} busy={busy} />
          <button className="btn primary icon-text" type="button" onClick={() => setCreating(true)}>
            <UserPlus size={15} /> {"New operator"}
          </button>
        </>
      }
    >
      {error && <Alert>{error}</Alert>}
      <div className="table-wrap">
        <table className="data-table">
          <thead>
            <tr>
              <th>{"Username"}</th>
              <th>{"Can do"}</th>
              <th>{"Status"}</th>
              <th>{"Last login"}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            {/* The built-in operator first: it has the most rights and no
                database row, so a list that started with the named accounts
                would put the most powerful login last, or nowhere. */}
            {system && (
              <tr>
                <td className="mono">
                  {system.username} <span className="pill">{"built-in"}</span>
                </td>
                <td><PermissionChips permissions={system.permissions} /></td>
                <td><span className="pill good">{"Enabled"}</span></td>
                <td>{system.last_login_at ? <RelativeTime value={system.last_login_at} /> : <span className="muted-cell">{"Never"}</span>}</td>
                <td>
                  <span className="muted icon-text">
                    <Lock size={13} /> {"Set in the server environment"}
                  </span>
                </td>
              </tr>
            )}
            {rows.map((row) => (
              <tr key={row.id}>
                <td className="mono">{row.username}</td>
                <td><PermissionChips permissions={row.permissions} /></td>
                <td>
                  {row.enabled
                    ? <span className="pill good">{"Enabled"}</span>
                    : <span className="pill">{"Disabled"}</span>}
                </td>
                <td>{row.last_login_at ? <RelativeTime value={row.last_login_at} /> : <span className="muted-cell">{"Never"}</span>}</td>
                <td className="operator-actions">
                  <button className="btn icon-text" type="button" onClick={() => setEditing(row)}>
                    <ShieldCheck size={14} /> {"Access"}
                  </button>
                  <button className="btn icon-text" type="button" onClick={() => setResetting(row)}>
                    <KeyRound size={14} /> {"Password"}
                  </button>
                  {/* Only a main administrator (full access) may delete, and
                      never the account they are signed in with. The server
                      checks both again; this only keeps the button honest. */}
                  {viewer?.full_access && viewer.id !== row.id && (
                    <ActionButton
                      tier="destructive"
                      label={`Delete operator ${row.username}`}
                      path={"/api/actions/delete-admin-operator"}
                      tone="danger"
                      payload={() => ({ id: row.id })}
                      target={{ name: row.username, detail: row.enabled ? "Operator · enabled" : "Operator · disabled" }}
                      consequence={"The account is removed and signed out everywhere. Its past actions stay in the audit log under its name."}
                      confirmText={row.username}
                      confirmHint={"the username"}
                      confirmLabel={"Delete operator"}
                      successMessage={"Operator deleted"}
                      onDone={() => void load()}
                      renderTrigger={(open, disabled) => (
                        <button className="btn danger icon-text" type="button" disabled={disabled} onClick={open}>
                          <Trash2 size={14} /> {"Delete"}
                        </button>
                      )}
                    />
                  )}
                </td>
              </tr>
            ))}
            {rows.length === 0 && !system &&
              (busy || !loaded ? <LoadingRow colSpan={5} /> : <EmptyRow colSpan={5} />)}
          </tbody>
        </table>
      </div>

      {creating && (
        <OperatorModal
          title={"New operator"}
          available={available}
          onClose={() => setCreating(false)}
          onDone={() => { setCreating(false); void load(); }}
        />
      )}
      {editing && (
        <OperatorModal
          title={`Access for ${editing.username}`}
          available={available}
          existing={editing}
          onClose={() => setEditing(null)}
          onDone={() => { setEditing(null); void load(); }}
        />
      )}
      {resetting && (
        <PasswordModal
          operator={resetting}
          onClose={() => setResetting(null)}
          onDone={() => { setResetting(null); void load(); }}
        />
      )}
    </PageFrame>
  );
}

function PermissionChips({ permissions }: { permissions: string[] }) {
  if (permissions.length === 0) {
    return <span className="muted">{"nothing yet"}</span>;
  }
  return (
    <span className="chip-row">
      {permissions.map((p) => (
        <span className="chip" key={p} title={p}>{permissionTitle(p)}</span>
      ))}
    </span>
  );
}

// PermissionPicker lists the rights by what they let someone do, split into the
// section of the console each governs -- twenty-six checkboxes in one run is a
// wall nobody reads, and the grouping is what makes "what can this person
// actually touch" answerable at a glance.
//
// The raw permission string stays as each row's tooltip, so the screen never
// hides what is actually being stored.
//
// "*" gets its own row rather than a box in the grid below, because
// assignablePermissions() deliberately leaves it out of the assignable list
// (cmd/telesrv-admin/security.go) -- without this row an operator holding the
// wildcard, like the one the first-run wizard creates, renders as every box
// unticked while Has() answers true for everything, and there is no way to take
// it away again. While it is on the grid is disabled: normalisePermissions
// collapses "*" plus anything back to just "*", so ticking a box there would be
// a no-op the screen would otherwise show as a change.
function PermissionPicker({
  available,
  selected,
  onToggle,
  onToggleGroup,
  onToggleAll
}: {
  available: string[];
  selected: string[];
  onToggle: (permission: string, on: boolean) => void;
  onToggleGroup: (permissions: string[], on: boolean) => void;
  onToggleAll: (on: boolean) => void;
}) {
  const full = selected.includes(permissionAll);
  return (
    <div className="permission-groups">
      <section className="permission-group">
        <div className="permission-grid">
          <label className="permission-item" title={permissionAll}>
            <input type="checkbox" checked={full} onChange={(event) => onToggleAll(event.target.checked)} />
            <span className="permission-copy">
              <strong>{"Full access"}</strong>
              <small>{"Every right below, including ones added in future updates. Turn off to pick rights individually."}</small>
            </span>
          </label>
        </div>
      </section>
      {groupPermissions(available).map((group) => {
        const all = group.permissions.every((p) => selected.includes(p));
        return (
          <section className="permission-group" key={group.title}>
            <div className="permission-group-head">
              <div>
                <strong>{group.title}</strong>
                <small>{group.hint}</small>
              </div>
              <button
                className="btn compact"
                type="button"
                disabled={full}
                onClick={() => onToggleGroup(group.permissions, !all)}
              >
                {all ? "Clear" : "Select all"}
              </button>
            </div>
            <div className="permission-grid">
              {group.permissions.map((permission) => (
                <label className="permission-item" key={permission} title={permission}>
                  <input
                    type="checkbox"
                    checked={full || selected.includes(permission)}
                    disabled={full}
                    onChange={(event) => onToggle(permission, event.target.checked)}
                  />
                  <span className="permission-copy">
                    <strong>{permissionTitle(permission)}</strong>
                    <small>{permissionHint(permission)}</small>
                  </span>
                </label>
              ))}
            </div>
          </section>
        );
      })}
    </div>
  );
}

// OperatorModal creates a new operator, or edits an existing one's access. The
// same shape either way: the only difference is whether a username and password
// are being chosen.
//
// Laid out as head / scrolling body / action bar like every other command modal
// in the panel, so a long permission list scrolls inside the dialog instead of
// pushing its own confirm button off the screen.
function OperatorModal({
  title,
  available,
  existing,
  onClose,
  onDone
}: {
  title: string;
  available: string[];
  existing?: AdminConsoleUser;
  onClose: () => void;
  onDone: () => void;
}) {
  const [username, setUsername] = useState(existing?.username ?? "");
  const [password, setPassword] = useState("");
  const [permissions, setPermissions] = useState<string[]>(existing?.permissions ?? []);
  const [enabled, setEnabled] = useState(existing?.enabled ?? true);
  const isEdit = Boolean(existing);

  // Only the shape the server insists on: a username it will accept, and a
  // password that is actually present. Length is the operator's business.
  const incomplete = isEdit
    ? false
    : username.trim().length < 3 || password.trim() === "";

  return (
    <Modal label={title} onClose={onClose} className="command-modal">
        <ModalHead title={title} onClose={onClose} />

        <div className="command-body">
          {!isEdit && (
            <div className="operator-identity">
              <label className="duration-field">
                <span>{"Username"}</span>
                <input
                  data-autofocus
                  value={username}
                  spellCheck={false}
                  autoCapitalize="none"
                  placeholder={"letters, digits, dot, dash or underscore"}
                  onChange={(event) => setUsername(event.target.value)}
                />
              </label>
              <label className="duration-field">
                <span>{"Password"}</span>
                <input
                  type="password"
                  value={password}
                  autoComplete="new-password"
                  onChange={(event) => setPassword(event.target.value)}
                />
              </label>
            </div>
          )}

          <PermissionPicker
            available={available}
            selected={permissions}
            onToggle={(permission, on) =>
              setPermissions((current) =>
                on ? [...current, permission] : current.filter((p) => p !== permission)
              )
            }
            onToggleGroup={(group, on) =>
              setPermissions((current) =>
                on
                  ? [...current, ...group.filter((p) => !current.includes(p))]
                  : current.filter((p) => !group.includes(p))
              )
            }
            onToggleAll={(on) =>
              setPermissions((current) =>
                on ? [permissionAll] : current.filter((p) => p !== permissionAll)
              )
            }
          />

          <label className="permission-item standalone">
            <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />
            <span className="permission-copy">
              <strong>{"Account is enabled"}</strong>
              <small>{"A disabled operator cannot sign in"}</small>
            </span>
          </label>

          {isEdit && (
            <Alert>{"The new access applies from this operator's next request. They stay signed in."}</Alert>
          )}
        </div>

        <div className="modal-actions toolbar">
          <button className="btn" type="button" onClick={onClose}>{"Cancel"}</button>
          <ActionButton
            tier="routine"
            label={isEdit ? "Save access" : "Create operator"}
            path={isEdit ? "/api/actions/set-admin-operator-access" : "/api/actions/create-admin-operator"}
            tone="primary"
            successMessage={isEdit ? "Access saved" : "Operator created"}
            disabled={incomplete}
            icon={isEdit ? <ShieldCheck size={15} /> : <UserPlus size={15} />}
            payload={() =>
              isEdit
                ? { id: existing?.id, permissions, enabled }
                : { username: username.trim(), password, permissions, enabled }
            }
            onDone={onDone}
          />
        </div>
    </Modal>
  );
}

function PasswordModal({
  operator,
  onClose,
  onDone
}: {
  operator: AdminConsoleUser;
  onClose: () => void;
  onDone: () => void;
}) {
  const [password, setPassword] = useState("");

  return (
    <Modal label={`Password for ${operator.username}`} onClose={onClose} className="command-modal narrow">
        <ModalHead title={`Password for ${operator.username}`} onClose={onClose} />

        <div className="command-body">
          <label className="duration-field">
            <span>{"New password"}</span>
            <input
              data-autofocus
              type="password"
              value={password}
              autoComplete="new-password"
              onChange={(event) => setPassword(event.target.value)}
            />
          </label>
          <Alert>{"Changing the password signs this operator out of any session they already have."}</Alert>
        </div>

        <div className="modal-actions toolbar">
          <button className="btn" type="button" onClick={onClose}>{"Cancel"}</button>
          <ActionButton
            tier="routine"
            label={"Set password"}
            path={"/api/actions/set-admin-operator-password"}
            tone="primary"
            successMessage={"Password changed"}
            disabled={password.trim() === ""}
            icon={<KeyRound size={15} />}
            payload={() => ({ id: operator.id, password })}
            onDone={onDone}
          />
        </div>
    </Modal>
  );
}
