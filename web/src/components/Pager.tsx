import { useId, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button, inputClass } from "./ui";

/** Rows on one page of a list; 0 is all of them. */
export const PAGE_SIZES = [10, 25, 50, 0] as const;
const PER_KEY = "boxship-rows-per-page";

function readPer(): number {
  try {
    const n = Number(localStorage.getItem(PER_KEY) ?? PAGE_SIZES[0]);
    return (PAGE_SIZES as readonly number[]).includes(n) ? n : PAGE_SIZES[0];
  } catch {
    return PAGE_SIZES[0];
  }
}

export interface PagerState {
  total: number;
  /** The rows in view are from (included) to `to` (not included). */
  from: number;
  to: number;
  per: number;
  page: number;
  pages: number;
  setPage: (page: number) => void;
  setPer: (per: number) => void;
}

/**
 * Splits a list of `total` rows into pages. How many rows a page has is
 * remembered on this device, for every list. A change of `reset` (the search,
 * a filter, the sorting) goes back to the first page. When rows go away and
 * the page is past the end, the last page shows.
 */
export function usePager(total: number, reset = ""): PagerState {
  const [per, setPerState] = useState(readPer);
  const [at, setAt] = useState({ page: 0, reset });
  if (at.reset !== reset) setAt({ page: 0, reset });
  const size = per === 0 ? Math.max(total, 1) : per;
  const pages = Math.max(1, Math.ceil(total / size));
  const page = Math.min(at.reset === reset ? at.page : 0, pages - 1);
  return {
    total,
    from: page * size,
    to: Math.min(total, (page + 1) * size),
    per,
    page,
    pages,
    setPage: (p) => setAt({ page: Math.max(0, Math.min(p, pages - 1)), reset }),
    setPer: (n) => {
      setPerState(n);
      setAt({ page: 0, reset });
      try {
        localStorage.setItem(PER_KEY, String(n));
      } catch {
        // storage blocked: the choice lasts until the page is left
      }
    },
  };
}

/** The foot of a list: rows per page, which ones show, back and on. Nothing while the list fits on the shortest page. */
export function Pager({ pager, noun }: { pager: PagerState; noun: string }) {
  const id = useId();
  if (pager.total <= PAGE_SIZES[0]) return null;
  return (
    <nav aria-label={`Pages of ${noun}`} className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2 border-t border-line px-4 py-2 text-sm text-muted">
      <label htmlFor={id}>Rows per page</label>
      <select id={id} className={inputClass} value={pager.per} onChange={(e) => pager.setPer(Number(e.target.value))}>
        {PAGE_SIZES.map((n) => (
          <option key={n} value={n}>
            {n === 0 ? "All" : n}
          </option>
        ))}
      </select>
      <span role="status" className="figures">
        {pager.from + 1} to {pager.to} of {pager.total}
      </span>
      <span className="flex gap-1.5">
        <Button aria-label="Previous page" title="Previous page" disabled={pager.page === 0} onClick={() => pager.setPage(pager.page - 1)}>
          <ChevronLeft aria-hidden="true" />
        </Button>
        <Button aria-label="Next page" title="Next page" disabled={pager.page >= pager.pages - 1} onClick={() => pager.setPage(pager.page + 1)}>
          <ChevronRight aria-hidden="true" />
        </Button>
      </span>
    </nav>
  );
}
