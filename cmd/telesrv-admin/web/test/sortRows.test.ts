import { describe, expect, it } from "vitest";
import { compareSortValues, pageOf, sortRows } from "../src/lib/sortRows";

type Row = { id: number; title: string; count?: number };

const columns = [
  { key: "title", sortValue: (row: Row) => row.title },
  { key: "count", sortValue: (row: Row) => row.count },
  { key: "actions" }
];

const rows: Row[] = [
  { id: 1, title: "pack 10", count: 3 },
  { id: 2, title: "", count: undefined },
  { id: 3, title: "Pack 2", count: 12 },
  { id: 4, title: "animals", count: 7 }
];

describe("compareSortValues", () => {
  it("compares strings case-insensitively with numbers as numbers", () => {
    expect(compareSortValues("Pack 2", "pack 10")).toBeLessThan(0);
    expect(compareSortValues("abc", "ABC")).toBe(0);
  });

  it("puts empty values last", () => {
    expect(compareSortValues("", "a")).toBeGreaterThan(0);
    expect(compareSortValues(null, 1)).toBeGreaterThan(0);
    expect(compareSortValues(1, undefined)).toBeLessThan(0);
  });
});

describe("sortRows", () => {
  it("sorts the whole list ascending with empty values last", () => {
    expect(sortRows(rows, columns, { key: "title", dir: "asc" }).map((r) => r.id)).toEqual([4, 3, 1, 2]);
  });

  it("keeps empty values last when descending", () => {
    expect(sortRows(rows, columns, { key: "title", dir: "desc" }).map((r) => r.id)).toEqual([1, 3, 4, 2]);
    expect(sortRows(rows, columns, { key: "count", dir: "desc" }).map((r) => r.id)).toEqual([3, 4, 1, 2]);
  });

  it("leaves the order alone without a sort or for a column that cannot sort", () => {
    expect(sortRows(rows, columns, undefined)).toBe(rows);
    expect(sortRows(rows, columns, { key: "actions", dir: "asc" })).toBe(rows);
    expect(sortRows(rows, columns, { key: "missing", dir: "asc" })).toBe(rows);
  });

  it("does not change the input array", () => {
    const before = rows.map((r) => r.id);
    sortRows(rows, columns, { key: "count", dir: "asc" });
    expect(rows.map((r) => r.id)).toEqual(before);
  });
});

describe("pageOf", () => {
  const list = Array.from({ length: 45 }, (_, i) => i);

  it("cuts one page and reports where it starts", () => {
    const page = pageOf(list, 2, 20);
    expect(page.rows).toEqual(list.slice(20, 40));
    expect(page).toMatchObject({ page: 2, pages: 3, start: 20 });
  });

  it("clamps to the last page when the list shrank", () => {
    const page = pageOf(list.slice(0, 10), 3, 20);
    expect(page).toMatchObject({ page: 1, pages: 1, start: 0 });
    expect(page.rows).toHaveLength(10);
  });

  it("clamps page numbers below one and handles an empty list", () => {
    expect(pageOf(list, 0, 20).page).toBe(1);
    expect(pageOf([], 4, 20)).toMatchObject({ rows: [], page: 1, pages: 1, start: 0 });
  });
});
