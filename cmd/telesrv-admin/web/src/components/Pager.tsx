import { ChevronLeft, ChevronRight } from "@gravity-ui/icons";
import type { ReactNode } from "react";

// The page sizes every paged list offers, so "Rows" means the same everywhere.
export const PAGE_SIZES = [20, 50, 100] as const;
export type PageSize = (typeof PAGE_SIZES)[number];

// Pager is the one footer under a paged table: what is shown ("1–50"), the
// order the list is in, rows per page and previous/next. It wraps on a narrow
// screen instead of pushing the page sideways.
export function Pager({
  start,
  count,
  total,
  note,
  limit,
  onLimit,
  hasPrev,
  hasNext,
  onPrev,
  onNext,
  busy = false
}: {
  // Zero-based index of the first row on this page.
  start: number;
  // Rows on this page.
  count: number;
  // Total rows, when the server knows it.
  total?: number;
  // The order of the list, e.g. "Most recently active first".
  note?: ReactNode;
  limit?: number;
  onLimit?: (size: PageSize) => void;
  hasPrev: boolean;
  hasNext: boolean;
  onPrev: () => void;
  onNext: () => void;
  busy?: boolean;
}) {
  const range = count > 0 ? `${(start + 1).toLocaleString("en-US")}–${(start + count).toLocaleString("en-US")}` : "";
  return (
    <div className="table-footer">
      <span className="table-footer-text">
        {range}
        {range && total !== undefined ? ` of ${total.toLocaleString("en-US")}` : ""}
        {range && note ? " · " : ""}
        {note}
      </span>
      <div className="pager">
        {onLimit && limit !== undefined && (
          <label className="pager-size">
            <span>{"Rows"}</span>
            <select value={String(limit)} onChange={(event) => onLimit(Number(event.target.value) as PageSize)} aria-label={"Rows per page"}>
              {PAGE_SIZES.map((size) => (
                <option key={size} value={size}>{size}</option>
              ))}
            </select>
          </label>
        )}
        {(hasPrev || hasNext) && (
          <>
            <button className="icon-btn" type="button" aria-label={"Previous page"} title={"Previous page"} onClick={onPrev} disabled={!hasPrev || busy}>
              <ChevronLeft />
            </button>
            <button className="icon-btn" type="button" aria-label={"Next page"} title={"Next page"} onClick={onNext} disabled={!hasNext || busy}>
              <ChevronRight />
            </button>
          </>
        )}
      </div>
    </div>
  );
}
