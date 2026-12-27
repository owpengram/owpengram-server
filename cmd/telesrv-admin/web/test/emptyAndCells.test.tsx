import { readFileSync } from "node:fs";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

// lib/base reads <base href> when it loads; there is no DOM here.
vi.hoisted(() => {
  (globalThis as { document?: unknown }).document ??= { querySelector: () => null };
});

import { AuditTable } from "../src/components/AuditTable";
import type { AuditLogRow } from "../src/types";

const row: AuditLogRow = {
  ID: 1,
  CommandID: "c1",
  Actor: "admin",
  Action: "bot.create",
  DryRun: true,
  Reason: "",
  Status: "failed",
  Error: "",
  Result: "",
  CreatedAt: "2026-12-27T10:00:00Z"
};

// The text a copy or a screen reader gets: markup without tags.
function text(html: string): string {
  return html.replace(/<[^>]+>/g, "").replace(/&#x27;/g, "'");
}

describe("audit log action cell", () => {
  it("keeps the action, its badges and its area apart as words", () => {
    const html = renderToStaticMarkup(<AuditTable rows={[row]} showTarget />);
    const cell = /<span class="audit-action-cell">(.*?)<\/td>/s.exec(html)?.[1] ?? "";
    expect(text(cell)).toBe("Create Failed Dry run Bot");
    expect(cell).toContain('class="cell-sub audit-action-area"');
  });
});

// Every stylesheet, as the panel loads them.
function styles(): string {
  const index = readFileSync(new URL("../src/styles.css", import.meta.url), "utf8");
  return [...index.matchAll(/@import "\.\/(styles\/[^"]+)"/g)]
    .map((m) => readFileSync(new URL(`../src/${m[1]}`, import.meta.url), "utf8"))
    .join("\n");
}

describe("empty states", () => {
  const css = styles();
  it("centre a table's empty cell over the cell-level rule that left-aligns every td", () => {
    expect(css).toMatch(/\.data-table td\.empty-cell\s*\{[^}]*text-align:\s*center/);
  });
  it("never narrow a teaching empty state to the left of its table", () => {
    for (const block of css.matchAll(/\.empty-teach\s*\{([^}]*)\}/g)) {
      expect(block[1]).not.toMatch(/max-width/);
    }
  });
});
