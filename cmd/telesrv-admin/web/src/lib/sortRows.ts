// sortRows orders a whole client-side list by one DataTable column before it
// is cut into pages. DataTable's own sorting only sees the rows it is handed,
// so a paged list that let DataTable sort would reorder one page and look
// like a global sort; such pages own the sort and pass it in controlled.
// Same comparison DataTable uses: empty values last, strings case-insensitive
// with numeric runs compared as numbers.

export type RowSort = { key: string; dir: "asc" | "desc" };

type SortableColumn<T> = {
  key: string;
  sortValue?: (row: T) => string | number | bigint | null | undefined;
};

export function compareSortValues(a: unknown, b: unknown): number {
  if (a === b) return 0;
  if (a === null || a === undefined || a === "") return 1;
  if (b === null || b === undefined || b === "") return -1;
  if (typeof a === "string" && typeof b === "string") {
    return a.localeCompare(b, "en", { sensitivity: "base", numeric: true });
  }
  return (a as number) < (b as number) ? -1 : 1;
}

export function sortRows<T>(rows: T[], columns: SortableColumn<T>[], sort: RowSort | undefined): T[] {
  if (!sort) return rows;
  const column = columns.find((c) => c.key === sort.key);
  if (!column?.sortValue) return rows;
  const value = column.sortValue;
  const out = [...rows].sort((a, b) => compareSortValues(value(a), value(b)));
  if (sort.dir === "desc") {
    // Reverse the non-empty part only: empty values stay at the end.
    const filled = out.filter((row) => {
      const v = value(row);
      return v !== null && v !== undefined && v !== "";
    });
    const empty = out.slice(filled.length);
    return [...filled.reverse(), ...empty];
  }
  return out;
}

// pageOf returns the rows of one page (1-based) and the page actually shown,
// clamped to the last page when the list shrank under it.
export function pageOf<T>(rows: T[], page: number, size: number): { rows: T[]; page: number; pages: number; start: number } {
  const pages = Math.max(1, Math.ceil(rows.length / size));
  const current = Math.min(Math.max(1, page), pages);
  const start = (current - 1) * size;
  return { rows: rows.slice(start, start + size), page: current, pages, start };
}
