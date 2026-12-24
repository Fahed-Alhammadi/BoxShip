import { useMemo, useState, type ReactNode } from "react";
import { Check, Copy } from "lucide-react";
import { Button, SearchField, panelClass } from "./ui";
import { useFillHeight } from "./useFillHeight";

interface Props {
  /** Parsed JSON value, or a JSON string (pretty-printed when it parses). */
  value: unknown;
  /** Accessible label and copy file context, e.g. "Container inspect". */
  label?: string;
  /** Drawn as a panel of its own that fills the window; else it sits in the caller's Card. */
  panel?: boolean;
  /** More buttons, before Copy. */
  actions?: ReactNode;
  /** A line of small text above the document (with `panel`). */
  note?: ReactNode;
}

function pretty(value: unknown): string {
  if (typeof value === "string") {
    try {
      return JSON.stringify(JSON.parse(value), null, 2);
    } catch {
      return value;
    }
  }
  return JSON.stringify(value, null, 2) ?? "";
}

/** Splits text around case-insensitive matches of needle, marking them. */
function highlight(text: string, needle: string): { nodes: ReactNode[]; count: number } {
  if (!needle) return { nodes: [text], count: 0 };
  const lower = text.toLowerCase();
  const n = needle.toLowerCase();
  const nodes: ReactNode[] = [];
  let from = 0;
  let count = 0;
  for (let i = lower.indexOf(n); i >= 0; i = lower.indexOf(n, i + n.length)) {
    if (i > from) nodes.push(text.slice(from, i));
    nodes.push(
      <mark key={i} className="rounded-sm bg-warn-bg text-warn">
        {text.slice(i, i + n.length)}
      </mark>,
    );
    from = i + n.length;
    count++;
  }
  nodes.push(text.slice(from));
  return { nodes, count };
}

/** Pretty-printed JSON with search highlighting and a Copy button. Text only, never HTML. */
export function JsonView({ value, label = "JSON", panel = false, actions, note }: Props) {
  const text = useMemo(() => pretty(value), [value]);
  const fill = useFillHeight<HTMLDivElement>();
  const [search, setSearch] = useState("");
  const [copied, setCopied] = useState<"" | "ok" | "failed">("");
  const { nodes, count } = useMemo(() => highlight(text, search.trim()), [text, search]);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied("ok");
    } catch {
      setCopied("failed");
    }
    setTimeout(() => setCopied(""), 2000);
  }

  return (
    <div ref={panel ? fill : undefined} className={panel ? `flex min-h-96 flex-col overflow-hidden ${panelClass}` : "space-y-2"}>
      <div className={`flex flex-wrap items-center gap-2 ${panel ? "border-b border-line px-3 py-2 sm:px-4" : ""}`}>
        <SearchField label={`Search ${label}`} placeholder="Search…" value={search} onChange={setSearch} className="w-full sm:w-64" />
        {search.trim() && (
          <span className="figures text-xs text-muted" aria-live="polite">
            {count === 1 ? "1 match" : `${count} matches`}
          </span>
        )}
        <div className="ml-auto flex flex-wrap items-center gap-2">
          {actions}
          <Button onClick={copy}>
            {copied === "ok" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
            {copied === "ok" ? "Copied" : copied === "failed" ? "Copy failed" : "Copy"}
          </Button>
        </div>
      </div>
      {note && <p className="border-b border-line px-4 py-1.5 text-xs text-muted">{note}</p>}
      <pre
        aria-label={label}
        tabIndex={0}
        className={`overflow-auto bg-bg font-mono text-code focus-visible:-outline-offset-2 ${
          panel ? "min-h-0 flex-1 px-4 py-3" : "max-h-[70vh] rounded-md border border-line p-3"
        }`}
      >
        {nodes}
      </pre>
    </div>
  );
}
