import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { api } from "../api";
import { withBase } from "../lib/base";
import type { AttentionItem, ConfigIssue } from "../types";
import { AlertTriangle, CircleAlert } from "./icons";

// Invalid .env settings, as the server sees them. The panel starts even when
// the server cannot (cmd/telesrv-admin/configcheck.go), so this is where the
// operator learns what is wrong and gets to the field that fixes it.
//
// Read once per page load, every minute, and again after any .env save
// (refresh), so a fix clears the banner without a reload.
//
// The same provider also reads the "needs attention" list (valid settings an
// operator almost never wants on a public server, cmd/telesrv-admin/attention.go).

type ConfigIssuesState = {
  issues: ConfigIssue[];
  attention: AttentionItem[];
  refresh: () => void;
};

const ConfigIssuesContext = createContext<ConfigIssuesState>({ issues: [], attention: [], refresh: () => {} });

export function useConfigIssues(): ConfigIssuesState {
  return useContext(ConfigIssuesContext);
}

export function ConfigIssuesProvider({ enabled, children }: { enabled: boolean; children: ReactNode }) {
  const [issues, setIssues] = useState<ConfigIssue[]>([]);
  const [attention, setAttention] = useState<AttentionItem[]>([]);
  const refresh = useCallback(() => {
    if (!enabled) return;
    api.configIssues()
      .then((result) => setIssues(result.issues ?? []))
      .catch(() => { /* keep the last answer; a failed poll is not news */ });
    api.attention()
      .then((result) => setAttention(result.items ?? []))
      .catch(() => { /* same */ });
  }, [enabled]);

  useEffect(() => {
    refresh();
    if (!enabled) return;
    const timer = window.setInterval(refresh, 60_000);
    return () => window.clearInterval(timer);
  }, [enabled, refresh]);

  const value = useMemo(
    () => ({ issues: enabled ? issues : [], attention: enabled ? attention : [], refresh }),
    [enabled, issues, attention, refresh]
  );
  return <ConfigIssuesContext.Provider value={value}>{children}</ConfigIssuesContext.Provider>;
}

// ConfigIssuesBanner sits above every page. Red when the server cannot start,
// amber when it runs but ignores some values.
export function ConfigIssuesBanner({ onFix, onOpen }: { onFix: (key: string) => void; onOpen?: (href: string) => void }) {
  const { issues, attention } = useConfigIssues();
  const blocking = issues.filter((i) => i.blocking);
  const ignored = issues.filter((i) => !i.blocking);
  // An item whose key is already reported as an invalid setting is said once.
  const risky = attention.filter((a) => !a.key || !issues.some((i) => i.key === a.key));
  if (issues.length === 0 && risky.length === 0) return null;

  return (
    <div className="config-issues">
      {blocking.length > 0 && (
        <section className="config-banner danger" role="alert">
          <span className="config-banner-icon"><CircleAlert size={18} /></span>
          <div className="config-banner-text">
            <strong>{"The server can't start: a setting is invalid"}</strong>
            <IssueList issues={blocking} onFix={onFix} />
            <span>{"Fix the value, save it, then restart the server from Settings > Status."}</span>
          </div>
        </section>
      )}
      {ignored.length > 0 && (
        <section className="config-banner warn" role="status">
          <span className="config-banner-icon"><AlertTriangle size={18} /></span>
          <div className="config-banner-text">
            <strong>{"Invalid settings ignored: the server uses their defaults"}</strong>
            <IssueList issues={ignored} onFix={onFix} />
          </div>
        </section>
      )}
      {risky.length > 0 && (
        <section className="config-banner warn" role="status">
          <span className="config-banner-icon"><AlertTriangle size={18} /></span>
          <div className="config-banner-text">
            <strong>{risky.length === 1 ? risky[0].title : "Needs attention"}</strong>
            <ul className="config-banner-list attention-list">
              {risky.map((item) => (
                <li key={item.id}>
                  <span>{risky.length === 1 ? item.text : <><strong>{item.title}.</strong> {item.text}</>}</span>
                  {onOpen || item.key ? (
                    <button
                      className="btn compact"
                      type="button"
                      onClick={() => (onOpen ? onOpen(item.href) : onFix(item.key ?? ""))}
                    >
                      {"Fix"}
                    </button>
                  ) : (
                    <a className="btn compact" href={withBase(item.href)}>{"Fix"}</a>
                  )}
                </li>
              ))}
            </ul>
          </div>
        </section>
      )}
    </div>
  );
}

function IssueList({ issues, onFix }: { issues: ConfigIssue[]; onFix: (key: string) => void }) {
  return (
    <ul className="config-banner-list">
      {issues.map((issue, index) => (
        <li key={`${issue.key}-${index}`}>
          <span className="mono">{issue.problem}</span>
          {issue.key && (
            <button className="btn compact" type="button" onClick={() => onFix(issue.key)}>
              {"Fix"}
            </button>
          )}
        </li>
      ))}
    </ul>
  );
}

// issueForKey is the blocking-or-not problem reported for one .env key.
export function issueForKey(issues: ConfigIssue[], key: string): ConfigIssue | undefined {
  return issues.find((i) => i.key === key);
}
