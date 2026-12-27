import { useEffect, useState } from "react";
import { api, errorMessage } from "../api";
import { displayUsername } from "../lib/format";
import { RelativeTime } from "./kit";
import type { BotAPIRequestStatRow } from "../types";
import { Alert, Badge, EmptyRow, SectionHead } from "./ui";

const WINDOWS = [1, 7, 30, 90] as const;

function statusTone(status: number): "good" | "warn" | "danger" | "neutral" {
  if (status < 300) return "good";
  if (status === 429 || status === 409) return "warn";
  if (status >= 400) return "danger";
  return "neutral";
}

// BotAPIStats shows what the Bot API gateway answered: per method, HTTP status
// and error, summed over the chosen window. With botID it covers one bot,
// otherwise every bot (and the bot column is shown).
export function BotAPIStats({ botID, onOpenBot }: { botID?: number; onOpenBot?: (id: number) => void }) {
  const [days, setDays] = useState<number>(7);
  const [rows, setRows] = useState<BotAPIRequestStatRow[] | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancelled = false;
    setError("");
    api
      .botAPIStats(days, botID)
      .then((res) => {
        if (!cancelled) setRows(res.rows ?? []);
      })
      .catch((err) => {
        if (!cancelled) setError(errorMessage(err));
      });
    return () => {
      cancelled = true;
    };
  }, [days, botID]);

  const all = botID === undefined;
  const total = (rows ?? []).reduce((sum, row) => sum + row.count, 0);
  const failed = (rows ?? []).filter((row) => row.status >= 400).reduce((sum, row) => sum + row.count, 0);
  const columns = all ? 6 : 5;

  return (
    <section className="section-block">
      <SectionHead
        title={"Bot API requests"}
        text={rows ? `${total.toLocaleString("en-US")} requests, ${failed.toLocaleString("en-US")} errors · counted by the gateway, updated every minute` : "Loading"}
        action={
          <select value={String(days)} onChange={(event) => setDays(Number(event.target.value))} aria-label={"Window"}>
            {WINDOWS.map((d) => (
              <option key={d} value={String(d)}>
                {d === 1 ? "Today" : `Last ${d} days`}
              </option>
            ))}
          </select>
        }
      />
      {error && <Alert>{error}</Alert>}
      <div className="table-wrap">
        <table className="data-table">
          <thead>
            <tr>
              {all && <th>Bot</th>}
              <th>Method</th>
              <th>Status</th>
              <th>Error</th>
              <th>Count</th>
              <th>Last</th>
            </tr>
          </thead>
          <tbody>
            {(rows ?? []).map((row) => (
              <tr
                key={`${row.bot_user_id}/${row.method}/${row.status}/${row.error}`}
                style={all && onOpenBot && row.bot_user_id > 0 ? { cursor: "pointer" } : undefined}
                onClick={all && onOpenBot && row.bot_user_id > 0 ? () => onOpenBot(row.bot_user_id) : undefined}
              >
                {all && (
                  <td>
                    {row.bot_user_id > 0 ? (
                      displayUsername(row.bot_username) || `Bot ${row.bot_user_id}`
                    ) : (
                      <span className="muted-cell">{"Invalid token"}</span>
                    )}
                  </td>
                )}
                <td className="mono">{row.method}</td>
                <td>
                  <Badge tone={statusTone(row.status)}>{row.status}</Badge>
                </td>
                <td className="mono truncate">{row.error || "—"}</td>
                <td className="mono">{row.count.toLocaleString("en-US")}</td>
                <td><RelativeTime value={row.last_at} /></td>
              </tr>
            ))}
            {rows && rows.length === 0 && <EmptyRow colSpan={columns} />}
          </tbody>
        </table>
      </div>
    </section>
  );
}
