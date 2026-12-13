// The admin wallet of the crypto payment receiver: settings (runtime, no
// restart), balances, and withdrawals signed in this browser.
//
// Key material rules for this file: the seed phrase, passphrase and private
// keys live only in uncontrolled inputs, refs and local variables of an open
// dialog. They are never put in a URL, storage (local/session/IndexedDB),
// a request body, the console or the clipboard, and they are wiped when the
// step ends or the component unmounts. Only the xpub (public) and signed
// transactions leave the browser.

import { ArrowsRotateRight } from "@gravity-ui/icons";
import { useEffect, useMemo, useRef, useState, type MutableRefObject, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { api, errorMessage } from "../api";
import { ActionButton } from "../components/ActionButton";
import { DataTable, type Column } from "../components/DataTable";
import { AlertTriangle, Eye, EyeOff, KeyRound, Lock, Send, ShieldCheck, X } from "../components/icons";
import { Alert, Badge, Metric, SectionHead, Summary } from "../components/ui";
import { formatDate, formatRelative } from "../lib/format";
import { buildPlannedTx, checksumAddress, isAddress, isChecksumValid, sameAddress, signTx, type LegacyTx } from "../lib/wallet/evm";
import { fromXPub, isWord, mnemonicProblem, newMnemonic, normalizeMnemonic, pickConfirmWords, unlock, type PublicWallet, type UnlockedWallet } from "../lib/wallet/hd";
import type {
  CryptoAddressView,
  CryptoAssetBalance,
  CryptoChainView,
  CryptoPaySettingsView,
  CryptoPendingView,
  CryptoSettingValue,
  CryptoSweepPlan,
  CryptoWalletView
} from "../types";

function short(value: string, head = 10, tail = 6): string {
  return value.length > head + tail + 1 ? `${value.slice(0, head)}…${value.slice(-tail)}` : value;
}

function nonZero(list: CryptoAssetBalance[] | null | undefined): CryptoAssetBalance[] {
  return (list ?? []).filter((b) => b.raw !== "0" && b.raw !== "");
}

function amounts(list: CryptoAssetBalance[] | null | undefined): string {
  const items = nonZero(list);
  return items.length ? items.map((b) => `${b.amount} ${b.symbol}`).join(" · ") : "0";
}

function NetworkBadge({ testnet }: { testnet: boolean }) {
  return testnet ? <Badge tone="warn">TESTNET</Badge> : <Badge tone="danger">MAINNET</Badge>;
}

function SourceBadge({ v }: { v: CryptoSettingValue }) {
  if (v.source === "panel") return <Badge tone="good">panel</Badge>;
  if (v.source === "env") return <Badge>.env</Badge>;
  return <Badge>default</Badge>;
}

// SecretInput is an uncontrolled field: its value lives only in the DOM
// node, never in React state, and is cleared on unmount.
function SecretInput({
  inputRef,
  label,
  multiline,
  placeholder,
  hint
}: {
  inputRef: MutableRefObject<HTMLTextAreaElement | HTMLInputElement | null>;
  label: string;
  multiline?: boolean;
  placeholder?: string;
  hint?: string;
}) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const node = inputRef.current;
    return () => {
      if (node) node.value = "";
    };
  }, [inputRef]);
  const common = {
    autoComplete: "off",
    autoCorrect: "off",
    autoCapitalize: "off",
    spellCheck: false,
    placeholder,
    "data-lpignore": "true",
    "data-1p-ignore": "true",
    "data-form-type": "other",
    className: `secret-input ${shown ? "" : "secret-hidden"}`
  } as const;
  return (
    <label className="form-field wide">
      <span>
        {label}{" "}
        <button className="link-button" type="button" onClick={() => setShown((s) => !s)}>
          {shown ? <EyeOff size={13} /> : <Eye size={13} />} {shown ? "Hide" : "Show"}
        </button>
      </span>
      {multiline ? (
        <textarea ref={inputRef as MutableRefObject<HTMLTextAreaElement | null>} rows={3} {...common} />
      ) : (
        <input ref={inputRef as MutableRefObject<HTMLInputElement | null>} type="text" {...common} />
      )}
      {hint && <small className="muted-cell">{hint}</small>}
    </label>
  );
}

function clearSecret(ref: MutableRefObject<HTMLTextAreaElement | HTMLInputElement | null>) {
  if (ref.current) ref.current.value = "";
}

function Modal({ title, eyebrow, onClose, children, actions }: { title: string; eyebrow: string; onClose: () => void; children: ReactNode; actions: ReactNode }) {
  return createPortal(
    <div className="modal-backdrop" role="presentation">
      <section className="modal command-modal wallet-modal" role="dialog" aria-modal="true" aria-label={title}>
        <div className="modal-head">
          <div>
            <div className="eyebrow">{eyebrow}</div>
            <h2>{title}</h2>
          </div>
          <button className="icon-btn" type="button" onClick={onClose} aria-label="Close">
            <X size={15} />
          </button>
        </div>
        <div className="command-body">{children}</div>
        <div className="modal-actions">{actions}</div>
      </section>
    </div>,
    document.body
  );
}

// ---------------------------------------------------------------------------
// Create / import wallet
// ---------------------------------------------------------------------------

type CreateStep = "choose" | "show" | "confirm" | "import" | "derived";

function CreateWalletModal({ onClose, onUse }: { onClose: () => void; onUse: (xpub: string) => void }) {
  const [step, setStep] = useState<CreateStep>("choose");
  // The generated phrase is shown from this state only while step = "show";
  // the ref keeps it for the confirmation and is wiped right after.
  const phrase = useRef("");
  const [words, setWords] = useState<string[]>([]);
  const [wroteDown, setWroteDown] = useState(false);
  const [checks, setChecks] = useState<number[]>([]);
  const [answers, setAnswers] = useState<Record<number, string>>({});
  const [account, setAccount] = useState("0");
  const [error, setError] = useState("");
  const [derived, setDerived] = useState<PublicWallet | null>(null);
  const importRef = useRef<HTMLTextAreaElement | HTMLInputElement | null>(null);
  const passRef = useRef<HTMLTextAreaElement | HTMLInputElement | null>(null);

  useEffect(
    () => () => {
      phrase.current = "";
    },
    []
  );

  function wipe() {
    phrase.current = "";
    setWords([]);
    setAnswers({});
    clearSecret(importRef);
    clearSecret(passRef);
  }

  function close() {
    wipe();
    onClose();
  }

  function generate() {
    phrase.current = newMnemonic();
    setWords(phrase.current.split(" "));
    setWroteDown(false);
    setError("");
    setStep("show");
  }

  function toConfirm() {
    setChecks(pickConfirmWords(24, 3));
    setAnswers({});
    setWords([]); // no longer on screen
    setError("");
    setStep("confirm");
  }

  function derive(mnemonic: string) {
    const acct = Number(account);
    if (!Number.isInteger(acct) || acct < 0 || acct > 1000000) {
      setError("The account number must be a small whole number (0 for the first account).");
      return;
    }
    const passphrase = passRef.current?.value ?? "";
    let w: UnlockedWallet;
    try {
      w = unlock(mnemonic, passphrase, acct);
    } catch (err) {
      setError(errorMessage(err));
      return;
    }
    try {
      setDerived(w.publicWallet(1));
    } finally {
      w.wipe();
    }
    wipe();
    setError("");
    setStep("derived");
  }

  function confirmWords() {
    const list = phrase.current.split(" ");
    for (const pos of checks) {
      if ((answers[pos] ?? "").trim().toLowerCase() !== list[pos - 1]) {
        setError(`Word #${pos} does not match. Check what you wrote down.`);
        return;
      }
    }
    derive(phrase.current);
  }

  function importPhrase() {
    const raw = importRef.current?.value ?? "";
    const problem = mnemonicProblem(raw);
    if (problem) {
      setError(problem);
      return;
    }
    derive(normalizeMnemonic(raw));
  }

  const accountField = (
    <label className="form-field">
      <span>Account number</span>
      <input className="small-input" value={account} onChange={(e) => setAccount(e.target.value.replace(/[^0-9]/g, ""))} inputMode="numeric" />
      <small className="muted-cell">BIP44 account: m/44'/60'/{account || "0"}'. Use 0 unless this seed already has an account you use elsewhere.</small>
    </label>
  );
  const passField = (
    <SecretInput inputRef={passRef} label="BIP39 passphrase (optional)" hint="If you set one, every withdrawal needs it too. Leave empty if unsure." />
  );

  let body: ReactNode;
  let actions: ReactNode;
  switch (step) {
    case "choose":
      body = (
        <>
          <p>
            The wallet is created in this browser. The server only ever receives the <strong>extended public key</strong>: it can
            show deposit addresses and balances but cannot move coins. Moving coins (Withdraw) asks for the seed phrase again.
          </p>
          <div className="wallet-warning">
            <AlertTriangle size={16} />
            <span>
              Use a dedicated wallet for this server, not your personal one. Do this on a trusted computer, without screen sharing
              or untrusted browser extensions.
            </span>
          </div>
        </>
      );
      actions = (
        <>
          <button className="btn" type="button" onClick={close}>Cancel</button>
          <button className="btn icon-text" type="button" onClick={() => { setError(""); setStep("import"); }}>
            <KeyRound size={15} /> Import existing seed
          </button>
          <button className="btn primary icon-text" type="button" onClick={generate}>
            <ShieldCheck size={15} /> Create new wallet
          </button>
        </>
      );
      break;
    case "show":
      body = (
        <>
          <div className="wallet-warning">
            <AlertTriangle size={16} />
            <span>
              Write these 24 words down on paper, in order. They are shown <strong>once</strong>: the server never sees them and
              there is no way to recover them. Anyone who has them controls the coins. Do not photograph, copy or paste them.
            </span>
          </div>
          <ol className="mnemonic-grid">
            {words.map((w, i) => (
              <li key={i}>
                <span>{i + 1}</span>
                <strong>{w}</strong>
              </li>
            ))}
          </ol>
          <label className="checkline">
            <input type="checkbox" checked={wroteDown} onChange={(e) => setWroteDown(e.target.checked)} /> I wrote down all 24 words
          </label>
        </>
      );
      actions = (
        <>
          <button className="btn" type="button" onClick={close}>Cancel</button>
          <button className="btn primary" type="button" disabled={!wroteDown} onClick={toConfirm}>Continue</button>
        </>
      );
      break;
    case "confirm":
      body = (
        <>
          <p>Enter these words from your paper copy to confirm it is complete.</p>
          <div className="confirm-words">
            {checks.map((pos) => (
              <label className="form-field" key={pos}>
                <span>Word #{pos}</span>
                <input
                  value={answers[pos] ?? ""}
                  onChange={(e) => setAnswers((a) => ({ ...a, [pos]: e.target.value }))}
                  autoComplete="off"
                  autoCorrect="off"
                  autoCapitalize="off"
                  spellCheck={false}
                  data-lpignore="true"
                  data-1p-ignore="true"
                  className={answers[pos] && !isWord(answers[pos]) ? "invalid" : ""}
                />
              </label>
            ))}
          </div>
          {passField}
          {accountField}
          {error && <Alert>{error}</Alert>}
        </>
      );
      actions = (
        <>
          <button className="btn" type="button" onClick={close}>Cancel</button>
          <button className="btn" type="button" onClick={generate}>Start over</button>
          <button className="btn primary" type="button" onClick={confirmWords}>Confirm and derive</button>
        </>
      );
      break;
    case "import":
      body = (
        <>
          <p>Enter an existing BIP39 seed phrase. It is used here to compute the public key and then wiped; it is not sent.</p>
          <SecretInput inputRef={importRef} multiline label="Seed phrase (12–24 words)" />
          {passField}
          {accountField}
          {error && <Alert>{error}</Alert>}
        </>
      );
      actions = (
        <>
          <button className="btn" type="button" onClick={close}>Cancel</button>
          <button className="btn primary" type="button" onClick={importPhrase}>Derive public key</button>
        </>
      );
      break;
    case "derived":
      body = derived && (
        <>
          <p>The seed phrase has been wiped from this page. This is what the server will get:</p>
          <div className="wallet-summary">
            <Summary label="Extended public key (xpub)" value={short(derived.accountXPub, 16, 10)} mono />
            <Summary label="Derivation" value={`m/44'/60'/${derived.account}'/0/i`} mono />
            <Summary label="Key id" value={derived.keyId} mono />
            <Summary label="First deposit address" value={derived.addresses[0]} mono />
          </div>
          <p className="muted-cell">
            Check the first address in another wallet (MetaMask, Ledger Live…) restored from the same phrase: it must match.
          </p>
        </>
      );
      actions = (
        <>
          <button className="btn" type="button" onClick={close}>Cancel</button>
          <button className="btn primary" type="button" onClick={() => derived && onUse(derived.accountXPub)}>Use this xpub</button>
        </>
      );
      break;
  }
  return (
    <Modal title={step === "import" ? "Import wallet" : "Create wallet"} eyebrow="Admin wallet" onClose={close} actions={actions}>
      {body}
    </Modal>
  );
}

// ---------------------------------------------------------------------------
// Settings tab
// ---------------------------------------------------------------------------

type Mode = "keep" | "set" | "env";
type FieldState = { mode: Mode; value: string };
const fieldNames = ["enabled", "xpub", "chains", "rpc_url", "confirmations"] as const;
type FieldName = (typeof fieldNames)[number];

const fieldLabels: Record<FieldName, string> = {
  enabled: "Enabled",
  xpub: "Extended public key",
  chains: "Chains",
  rpc_url: "RPC URL",
  confirmations: "Confirmations"
};

const fieldHints: Record<FieldName, string> = {
  enabled: "Take new invoices in @premiumbot.",
  xpub: "Account xpub (m/44'/60'/a'). Use Create wallet, or paste one from a hardware wallet.",
  chains: "Comma list of chain keys, e.g. sepolia or ethereum,base.",
  rpc_url: "One URL for one chain, or chain=url,… . Shown masked: it may contain an API key.",
  confirmations: "Blocks before a payment counts, e.g. 12 or sepolia=3,base=10."
};

function emptyFields(): Record<FieldName, FieldState> {
  return { enabled: { mode: "keep", value: "" }, xpub: { mode: "keep", value: "" }, chains: { mode: "keep", value: "" }, rpc_url: { mode: "keep", value: "" }, confirmations: { mode: "keep", value: "" } };
}

export function CryptoSettingsTab() {
  const [view, setView] = useState<CryptoPaySettingsView | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [fields, setFields] = useState(emptyFields);
  const [creating, setCreating] = useState(false);

  async function load() {
    setBusy(true);
    setError("");
    try {
      setView(await api.cryptoPaySettings());
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load();
  }, []);

  const changes = fieldNames.filter((f) => fields[f].mode !== "keep");
  const xpubPreview = useMemo(() => {
    if (fields.xpub.mode !== "set" || !fields.xpub.value.trim()) return null;
    try {
      return { ok: true as const, w: fromXPub(fields.xpub.value, 1) };
    } catch (err) {
      return { ok: false as const, error: errorMessage(err) };
    }
  }, [fields.xpub]);
  const invalid = fieldNames.some((f) => fields[f].mode === "set" && f !== "enabled" && f !== "rpc_url" && !fields[f].value.trim()) || (xpubPreview !== null && !xpubPreview.ok);

  function setField(name: FieldName, patch: Partial<FieldState>) {
    setFields((cur) => ({ ...cur, [name]: { ...cur[name], ...patch } }));
  }

  if (!view) {
    return (
      <>
        {error && <Alert>{error}</Alert>}
        {!error && <p className="muted-cell">{busy ? "Loading…" : ""}</p>}
      </>
    );
  }

  const values: Record<FieldName, CryptoSettingValue> = {
    enabled: view.enabled,
    xpub: view.xpub,
    chains: view.chains,
    rpc_url: view.rpc_url,
    confirmations: view.confirmations
  };

  return (
    <>
      {error && <Alert>{error}</Alert>}
      {view.apply_error && <Alert>{view.apply_error}</Alert>}
      <div className="metric-row">
        <Metric label="Receiver" value={view.active ? "Taking invoices" : "Off"} tone={view.active ? "good" : "neutral"} />
        <Metric label="Network" value={view.testnet ? "Testnet" : view.active ? "Mainnet" : "—"} tone={view.testnet ? "warn" : "neutral"} />
        <Metric label="Key id" value={view.key_id ? short(view.key_id, 14, 6) : "none"} mono />
        <Metric label="Settings version" value={String(view.version)} />
      </div>
      {view.wallet_ready ? (
        <div className="wallet-summary">
          <Summary label="Derivation" value={view.key_path ?? ""} mono />
          <Summary label="Account" value={view.account >= 0 ? String(view.account) : "unknown (depth-4 key)"} />
          <Summary label="First deposit address" value={view.address0 ?? ""} mono />
          <Summary label="Chains" value={(view.chain_list ?? []).map((c) => `${c.name} (${c.confirmations} conf.)`).join(", ")} />
        </div>
      ) : (
        <p className="muted-cell">No wallet configured{view.wallet_error ? `: ${view.wallet_error}` : ""}. Create one below.</p>
      )}
      {(view.open_invoices ?? []).length > 0 && (
        <p className="muted-cell">
          Open invoices: {(view.open_invoices ?? []).map((o) => `${o.count} on ${o.chain}${o.current_key ? "" : ` (older key ${short(o.key_id, 10, 4)})`}`).join(", ")}. The xpub cannot
          change while invoices of the current key are open.
        </p>
      )}

      <SectionHead
        title="Settings"
        text="Saved here, they override .env and apply immediately, without a restart. “Use .env” removes the override."
        action={
          <button className="btn icon-text" type="button" onClick={() => setCreating(true)}>
            <KeyRound size={15} /> Create or import wallet
          </button>
        }
      />
      <div className="table-wrap">
        <table className="data-table wallet-settings">
          <thead>
            <tr>
              <th>Setting</th>
              <th>In effect</th>
              <th>.env</th>
              <th>Change</th>
            </tr>
          </thead>
          <tbody>
            {fieldNames.map((name) => {
              const v = values[name];
              const f = fields[name];
              return (
                <tr key={name}>
                  <td>
                    <strong>{fieldLabels[name]}</strong>
                    <div className="cell-sub">{fieldHints[name]}</div>
                  </td>
                  <td>
                    <span className="mono">{v.value || "—"}</span> <SourceBadge v={v} />
                  </td>
                  <td className="mono muted-cell">{v.env_value || "—"}</td>
                  <td>
                    <div className="wallet-change">
                      <select
                        value={name === "enabled" && f.mode === "set" ? f.value : f.mode}
                        onChange={(e) => {
                          const sel = e.target.value;
                          if (name === "enabled" && (sel === "true" || sel === "false")) setField(name, { mode: "set", value: sel });
                          else setField(name, { mode: sel as Mode });
                        }}
                        aria-label={`Change ${fieldLabels[name]}`}
                      >
                        <option value="keep">Keep</option>
                        {name === "enabled" ? (
                          <>
                            <option value="true">On</option>
                            <option value="false">Off</option>
                          </>
                        ) : (
                          <option value="set">Set</option>
                        )}
                        <option value="env" disabled={v.source !== "panel"}>Use .env</option>
                      </select>
                      {name !== "enabled" && f.mode === "set" && (
                        <input
                          className="mono"
                          value={f.value}
                          onChange={(e) => setField(name, { value: e.target.value })}
                          placeholder={name === "rpc_url" ? "empty = the chain's public default" : ""}
                          autoComplete="off"
                          spellCheck={false}
                        />
                      )}
                    </div>
                    {name === "xpub" && xpubPreview && (
                      <div className="cell-sub">
                        {xpubPreview.ok ? (
                          <>
                            key {xpubPreview.w.keyId}, account {xpubPreview.w.account >= 0 ? xpubPreview.w.account : "?"}, first address{" "}
                            <span className="mono">{xpubPreview.w.addresses[0]}</span>
                          </>
                        ) : (
                          <span className="danger-text">{xpubPreview.error}</span>
                        )}
                      </div>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      <div className="wallet-actions">
        <button className="btn" type="button" disabled={changes.length === 0} onClick={() => setFields(emptyFields())}>Reset</button>
        <ActionButton
          tone="warn"
          label={changes.length ? `Save and apply (${changes.map((c) => fieldLabels[c].toLowerCase()).join(", ")})` : "Save and apply"}
          icon={<ShieldCheck size={15} />}
          path="/api/actions/cryptopay-settings"
          disabled={changes.length === 0 || invalid}
          payload={() => {
            const out: Record<string, unknown> = { expected_version: view.version };
            for (const name of fieldNames) out[name] = { mode: fields[name].mode, value: fields[name].mode === "set" ? fields[name].value.trim() : "" };
            return out;
          }}
          onError={(err) => (/conflict|version/i.test(errorMessage(err)) ? "The settings were changed elsewhere meanwhile: reload and try again." : undefined)}
          onDone={() => {
            setFields(emptyFields());
            void load();
          }}
        />
      </div>
      {creating && (
        <CreateWalletModal
          onClose={() => setCreating(false)}
          onUse={(xpub) => {
            setFields((cur) => ({ ...cur, xpub: { mode: "set", value: xpub } }));
            setCreating(false);
          }}
        />
      )}
    </>
  );
}

// ---------------------------------------------------------------------------
// Wallet tab
// ---------------------------------------------------------------------------

export function CryptoWalletTab() {
  const [view, setView] = useState<CryptoWalletView | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function load(refresh = false) {
    setBusy(true);
    setError("");
    try {
      setView(await api.cryptoWallet(refresh));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load(false);
  }, []);

  return (
    <>
      <SectionHead
        title="Wallet"
        text={view ? `Balances read from the chain ${formatRelative(view.fetched_at)}.` : undefined}
        action={
          <button className="btn icon-text" type="button" onClick={() => void load(true)} disabled={busy}>
            <ArrowsRotateRight className={busy ? "spin" : undefined} /> Refresh balances
          </button>
        }
      />
      {error && <Alert>{error}</Alert>}
      {view && !view.ready && <Alert>No wallet is configured{view.error ? `: ${view.error}` : ""}. Set an xpub in the Settings tab.</Alert>}
      {view?.ready && (
        <div className="wallet-summary">
          <Summary label="Key id" value={view.key_id ?? ""} mono />
          <Summary label="Derivation" value={view.key_path ?? ""} mono />
          <Summary label="xpub" value={view.xpub_masked ?? ""} mono />
          <Summary label="Receiver" value={view.active ? "taking invoices" : "off (balances still shown)"} />
        </div>
      )}
      {view?.chains.map((cw) => <ChainSection key={cw.chain.key} cw={cw} onChanged={() => void load(true)} />)}
      {view && <PendingTable rows={view.pending} />}
    </>
  );
}

function ChainSection({ cw, onChanged }: { cw: CryptoWalletView["chains"][number]; onChanged: () => void }) {
  const assets = useMemo(() => [cw.chain.native, ...cw.chain.tokens], [cw.chain]);
  const columns: Column<CryptoAddressView>[] = [
    { key: "index", label: "#", className: "mono", sortValue: (r) => r.index, render: (r) => r.index },
    {
      key: "address",
      label: "Address",
      sortValue: (r) => r.address,
      render: (r) =>
        r.address_url ? (
          <a className="mono" href={r.address_url} target="_blank" rel="noreferrer noopener" title={r.address}>
            {short(r.address)}
          </a>
        ) : (
          <span className="mono" title={r.address}>{short(r.address)}</span>
        )
    },
    {
      key: "key",
      label: "Key",
      sortValue: (r) => (r.current_key ? 0 : 1),
      render: (r) => (r.current_key ? <Badge tone="good">current</Badge> : <Badge tone="warn" >{`older ${short(r.key_id, 8, 4)}`}</Badge>)
    },
    {
      key: "invoices",
      label: "Invoices",
      align: "right",
      sortValue: (r) => r.invoices,
      render: (r) => (
        <span>
          {r.invoices}
          {r.open_invoices > 0 && <span className="cell-sub"> {r.open_invoices} open</span>}
        </span>
      )
    },
    ...assets.map(
      (a): Column<CryptoAddressView> => ({
        key: `bal-${a.symbol}`,
        label: a.symbol,
        align: "right",
        firstDir: "desc",
        sortValue: (r) => Number(r.balances?.find((b) => b.symbol === a.symbol)?.amount ?? 0),
        render: (r) => {
          if (r.error) return <span className="danger-text" title={r.error}>error</span>;
          const b = r.balances?.find((x) => x.symbol === a.symbol);
          return b && b.raw !== "0" ? <span className="mono">{b.amount}</span> : <span className="muted-cell">0</span>;
        }
      })
    ),
    {
      key: "last",
      label: "Last invoice",
      firstDir: "desc",
      sortValue: (r) => new Date(r.last_invoice_at).getTime() || 0,
      render: (r) => <span title={formatDate(r.last_invoice_at)}>{formatRelative(r.last_invoice_at)}</span>
    }
  ];
  return (
    <section className="wallet-chain">
      <SectionHead title={cw.chain.name} text={`Chain id ${cw.chain.network_id} · RPC ${cw.chain.rpc_url || "default"}`} action={<NetworkBadge testnet={cw.chain.testnet} />} />
      {cw.error && <Alert>{cw.error}</Alert>}
      {cw.truncated && <Alert>Only the first addresses are listed.</Alert>}
      <div className="metric-row">
        {assets.map((a) => {
          const s = cw.sweepable?.find((b) => b.symbol === a.symbol);
          const t = cw.totals?.find((b) => b.symbol === a.symbol);
          return <Metric key={a.symbol} label={`${a.symbol} (current key${t && s && t.raw !== s.raw ? `; ${t.amount} all keys` : ""})`} value={s?.amount ?? "0"} mono />;
        })}
        <Metric label="Deposit addresses" value={String(cw.addresses.length)} />
      </div>
      <DataTable columns={columns} rows={cw.addresses} rowKey={(r) => `${r.key_id}/${r.index}`} empty="No deposit addresses yet: they appear with the first invoice." />
      <WithdrawPanel chain={cw.chain} sweepable={cw.sweepable} onDone={onChanged} />
    </section>
  );
}

function PendingTable({ rows }: { rows: CryptoPendingView[] }) {
  const columns: Column<CryptoPendingView>[] = [
    { key: "invoice", label: "Invoice", className: "mono", render: (r) => `#${r.invoice_id}` },
    { key: "amount", label: "Amount", align: "right", render: (r) => <span><span className="mono">{r.amount}</span> {r.asset}<span className="cell-sub"> {r.chain}</span></span> },
    { key: "conf", label: "Confirmations", align: "right", render: (r) => `${r.confirmations}/${r.required}` },
    {
      key: "tx",
      label: "Transaction",
      render: (r) =>
        r.tx_url ? (
          <a className="mono" href={r.tx_url} target="_blank" rel="noreferrer noopener">{short(r.tx_hash)}</a>
        ) : (
          <span className="mono">{short(r.tx_hash)}</span>
        )
    },
    { key: "to", label: "To", render: (r) => <span className="mono" title={r.address}>{short(r.address)}</span> },
    { key: "seen", label: "Seen", render: (r) => <span title={formatDate(r.first_seen_at)}>{formatRelative(r.first_seen_at)}</span> }
  ];
  return (
    <section className="wallet-chain">
      <SectionHead title="Incoming, waiting for confirmations" />
      <DataTable columns={columns} rows={rows} rowKey={(r) => `${r.invoice_id}/${r.tx_hash}`} empty="No payments waiting for confirmations." />
    </section>
  );
}

// ---------------------------------------------------------------------------
// Withdraw: plan on the server, sign here, broadcast through the server
// ---------------------------------------------------------------------------

type Signed = { index: number; raw: string; hash: string; from: string; what: string };

function WithdrawPanel({ chain, sweepable, onDone }: { chain: CryptoChainView; sweepable: CryptoAssetBalance[] | null; onDone: () => void }) {
  const [dest, setDest] = useState("");
  const [plan, setPlan] = useState<CryptoSweepPlan | null>(null);
  const [planTo, setPlanTo] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [checked, setChecked] = useState(false);
  const [account, setAccount] = useState("0");
  const [signed, setSigned] = useState<Signed[] | null>(null);
  const phraseRef = useRef<HTMLTextAreaElement | HTMLInputElement | null>(null);
  const passRef = useRef<HTMLTextAreaElement | HTMLInputElement | null>(null);

  const destProblem = !dest.trim()
    ? ""
    : !isAddress(dest)
      ? "Enter a 0x address (40 hex digits)."
      : !isChecksumValid(dest)
        ? "The address checksum (upper/lower case) is wrong: copy it again."
        : "";
  const hasFunds = nonZero(sweepable).length > 0;

  function reset() {
    setPlan(null);
    setSigned(null);
    setChecked(false);
    setError("");
    clearSecret(phraseRef);
    clearSecret(passRef);
  }

  async function makePlan() {
    reset();
    if (destProblem || !dest.trim()) {
      setError(destProblem || "Enter the destination address.");
      return;
    }
    const to = checksumAddress(dest);
    setBusy(true);
    try {
      const p = await api.cryptoSweepPlan(chain.key, to);
      if (!sameAddress(p.to, to) || p.network_id !== chain.network_id || p.chain !== chain.key) {
        throw new Error("The server's plan does not match the destination or chain you asked for.");
      }
      setPlan(p);
      setPlanTo(to);
      setAccount(String(p.account >= 0 ? p.account : 0));
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function sign() {
    if (!plan) return;
    setError("");
    // 1. Rebuild every transaction from the destination typed here and
    //    refuse anything else, before any key is derived.
    let txs: LegacyTx[];
    try {
      txs = plan.transactions.map((p) => buildPlannedTx(p, planTo, plan.tokens ?? []));
    } catch (err) {
      setError(errorMessage(err));
      return;
    }
    const phrase = phraseRef.current?.value ?? "";
    const passphrase = passRef.current?.value ?? "";
    const problem = mnemonicProblem(phrase);
    if (problem) {
      setError(problem);
      return;
    }
    const acct = Number(account);
    let wallet: UnlockedWallet;
    try {
      wallet = unlock(phrase, passphrase, acct);
    } catch (err) {
      setError(errorMessage(err));
      return;
    } finally {
      clearSecret(phraseRef);
      clearSecret(passRef);
    }
    try {
      // 2. The phrase must be the wallet the server watches.
      if (wallet.keyId !== plan.key_id) {
        throw new Error(
          "This seed phrase (with this passphrase and account number) is not the wallet configured on the server. Nothing was signed."
        );
      }
      const chainId = BigInt(plan.network_id);
      const out: Signed[] = plan.transactions.map((p, i) =>
        wallet.withPrivateKey(p.index, (key, address) => {
          if (!sameAddress(address, p.from)) throw new Error(`Deposit address #${p.index} does not match the plan. Nothing was signed.`);
          const s = signTx(txs[i], key, chainId);
          return { index: p.index, raw: s.raw, hash: s.hash, from: address, what: `${p.amount} ${p.symbol}` };
        })
      );
      setSigned(out);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      wallet.wipe();
    }
  }

  const fee = plan ? `${plan.fee_total} ${plan.native_symbol}` : "";
  return (
    <div className="wallet-withdraw">
      <h3>
        <Send size={15} /> Withdraw
      </h3>
      <p className="muted-cell">
        Moves everything on the current key's deposit addresses to one address of yours: tokens first, then {chain.native.symbol} minus the
        fee. The server prepares the transactions; you sign them here with the seed phrase; the server only broadcasts them.
      </p>
      <div className="wallet-dest">
        <label className="form-field wide">
          <span>Destination address</span>
          <input
            className="mono"
            value={dest}
            onChange={(e) => {
              setDest(e.target.value);
              reset();
            }}
            placeholder="0x…"
            autoComplete="off"
            spellCheck={false}
          />
          {destProblem && <small className="danger-text">{destProblem}</small>}
        </label>
        <button className="btn icon-text" type="button" disabled={busy || !dest.trim() || Boolean(destProblem) || !hasFunds} onClick={() => void makePlan()}>
          <ArrowsRotateRight className={busy ? "spin" : undefined} /> Prepare withdrawal
        </button>
      </div>
      {!hasFunds && <p className="muted-cell">Nothing to withdraw on the current key.</p>}
      {error && <Alert>{error}</Alert>}
      {plan && (
        <div className="wallet-plan">
          <div className={`wallet-network ${plan.testnet ? "testnet" : "mainnet"}`}>
            <NetworkBadge testnet={plan.testnet} /> {plan.chain_name} (chain id {plan.network_id})
            {plan.testnet ? " — test coins, no real value." : " — real money: transactions cannot be undone."}
          </div>
          <div className="wallet-summary">
            <Summary label="Destination (as you entered it)" value={planTo} mono />
            <Summary label="You receive" value={amounts(plan.totals)} mono />
            <Summary label="Network fees (paid from the deposit addresses)" value={fee} mono />
            <Summary label="Gas price" value={`${plan.gas_price_gwei} gwei`} mono />
            <Summary label="Transactions" value={`${plan.transactions.length} from ${new Set(plan.transactions.map((t) => t.index)).size} address(es)`} />
          </div>
          {plan.notes.length > 0 && (
            <ul className="wallet-notes">
              {plan.notes.map((n, i) => (
                <li key={i}>{n}</li>
              ))}
            </ul>
          )}
          {plan.transactions.length === 0 ? (
            <p className="muted-cell">Nothing can be moved right now (balances below the fee).</p>
          ) : (
            <>
              <div className="table-wrap">
                <table className="data-table">
                  <thead>
                    <tr>
                      <th>From</th>
                      <th>Sends</th>
                      <th className="align-right">Nonce</th>
                      <th className="align-right">Gas</th>
                      <th>Fee ({plan.native_symbol})</th>
                    </tr>
                  </thead>
                  <tbody>
                    {plan.transactions.map((t, i) => (
                      <tr key={i}>
                        <td className="mono">#{t.index} {short(t.from)}</td>
                        <td className="mono">{t.amount} {t.symbol}</td>
                        <td className="mono align-right">{t.nonce}</td>
                        <td className="mono align-right">{t.gas}</td>
                        <td className="mono">{formatWei(t.fee_raw, plan.native_decimals)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {!signed && (
                <div className="wallet-sign">
                  <div className="wallet-warning">
                    <Lock size={16} />
                    <span>
                      The seed phrase is used in this browser tab only and wiped right after signing; it is never sent. Still, only type it
                      on a computer you trust, with no screen sharing and no untrusted browser extensions.
                    </span>
                  </div>
                  <SecretInput inputRef={phraseRef} multiline label="Seed phrase" />
                  <SecretInput inputRef={passRef} label="BIP39 passphrase (if the wallet has one)" />
                  <label className="form-field">
                    <span>Account number</span>
                    <input className="small-input" value={account} onChange={(e) => setAccount(e.target.value.replace(/[^0-9]/g, ""))} inputMode="numeric" />
                  </label>
                  <label className="checkline">
                    <input type="checkbox" checked={checked} onChange={(e) => setChecked(e.target.checked)} /> I checked the destination, amounts and
                    network above
                  </label>
                  <div className="wallet-actions">
                    <button className="btn" type="button" onClick={reset}>Cancel</button>
                    <button className="btn primary icon-text" type="button" disabled={!checked} onClick={sign}>
                      <KeyRound size={15} /> Sign {plan.transactions.length} transaction(s) here
                    </button>
                  </div>
                </div>
              )}
              {signed && (
                <div className="wallet-sign">
                  <p>
                    <ShieldCheck size={15} /> Signed in this browser, the seed phrase is wiped. Broadcasting sends these {signed.length} transaction(s) to{" "}
                    {plan.testnet ? "the test network" : "the network"}; it cannot be undone.
                  </p>
                  <ul className="wallet-notes mono">
                    {signed.map((s) => (
                      <li key={s.hash}>
                        #{s.index} {s.what} — {short(s.hash, 12, 8)}
                      </li>
                    ))}
                  </ul>
                  <div className="wallet-actions">
                    <button className="btn" type="button" onClick={reset}>Discard</button>
                    <ActionButton
                      tone="danger"
                      label={`Broadcast ${signed.length} transaction(s)${plan.testnet ? " (TESTNET)" : ""}`}
                      icon={<Send size={15} />}
                      path="/api/actions/cryptopay-withdraw"
                      payload={() => ({ chain: plan.chain, to: planTo, transactions: signed.map((s) => ({ index: s.index, raw: s.raw })) })}
                      onDone={() => {
                        reset();
                        onDone();
                      }}
                    />
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </div>
  );
}

function formatWei(raw: string, decimals: number): string {
  try {
    const n = BigInt(raw);
    const base = 10n ** BigInt(decimals);
    const whole = n / base;
    const frac = (n % base).toString().padStart(decimals, "0").replace(/0+$/, "");
    return frac ? `${whole}.${frac}` : whole.toString();
  } catch {
    return raw;
  }
}
