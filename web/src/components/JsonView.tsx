import { useMemo, useState, type ReactNode } from "react";
import { Button, inputClass } from "./ui";

interface Props {
  /** Parsed JSON value, or a JSON string (pretty-printed when it parses). */
  value: unknown;
  /** Accessible label and copy file context, e.g. "Container inspect". */
  label?: string;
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
export function JsonView({ value, label = "JSON" }: Props) {
  const text = useMemo(() => pretty(value), [value]);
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
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <input
          type="search"
          aria-label={`Search ${label}`}
          placeholder="Search…"
          className={`${inputClass} w-64 max-w-full`}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        {search.trim() && (
          <span className="text-xs text-muted" aria-live="polite">
            {count === 1 ? "1 match" : `${count} matches`}
          </span>
        )}
        <Button className="ml-auto" onClick={copy}>
          {copied === "ok" ? "Copied" : copied === "failed" ? "Copy failed" : "Copy"}
        </Button>
      </div>
      <pre
        aria-label={label}
        tabIndex={0}
        className="max-h-[70vh] overflow-auto rounded-lg border border-line bg-bg p-3 font-mono text-xs leading-relaxed"
      >
        {nodes}
      </pre>
    </div>
  );
}
