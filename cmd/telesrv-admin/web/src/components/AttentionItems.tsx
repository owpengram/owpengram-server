import { AlertTriangle, CircleAlert } from "./icons";
import { useConfigIssues } from "./ConfigIssues";
import type { Navigate } from "../routing";

// NeedsAttention is the Overview's list of what an operator should look at:
// settings the server ignores or cannot start with, and valid but risky
// states (sign-in by test code, email sign-in without a mail server, Premium
// on sale with payments off). It reads the same provider as the banner, so
// both always agree. Renders nothing when all is well, unless showEmpty.
export function NeedsAttention({ navigate, showEmpty = false }: { navigate: Navigate; showEmpty?: boolean }) {
  const { issues, attention } = useConfigIssues();
  const risky = attention.filter((a) => !a.key || !issues.some((i) => i.key === a.key));
  const total = issues.length + risky.length;
  if (total === 0) {
    return showEmpty ? <p className="attention-empty">{"Nothing needs attention."}</p> : null;
  }
  return (
    <ul className="attention-items">
      {issues.map((issue, index) => (
        <li key={`issue-${issue.key}-${index}`} className={issue.blocking ? "danger" : "warn"}>
          {issue.blocking ? <CircleAlert size={16} /> : <AlertTriangle size={16} />}
          <span className="attention-text">
            <strong>{issue.blocking ? "Invalid setting stops the server" : "Invalid setting ignored"}</strong>
            <span className="mono">{issue.problem}</span>
          </span>
          {issue.key && (
            <button className="btn compact" type="button" onClick={() => navigate(`/server-settings?key=${encodeURIComponent(issue.key)}`)}>
              {"Fix"}
            </button>
          )}
        </li>
      ))}
      {risky.map((item) => (
        <li key={item.id} className="warn">
          <AlertTriangle size={16} />
          <span className="attention-text">
            <strong>{item.title}</strong>
            <span>{item.text}</span>
          </span>
          <button className="btn compact" type="button" onClick={() => navigate(item.href)}>
            {"Fix"}
          </button>
        </li>
      ))}
    </ul>
  );
}
