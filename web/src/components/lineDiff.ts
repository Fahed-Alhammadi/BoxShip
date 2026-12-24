export interface DiffLine {
  kind: "same" | "add" | "del";
  text: string;
}

/** Above this many compared pairs the middle is shown as replaced as a whole. */
const MAX_CELLS = 4_000_000;

/** The lines to remove from and add to `a` to get `b` (longest common subsequence). */
export function lineDiff(a: string, b: string): DiffLine[] {
  const x = a.split("\n");
  const y = b.split("\n");
  let start = 0;
  while (start < x.length && start < y.length && x[start] === y[start]) start++;
  let end = 0;
  while (end < x.length - start && end < y.length - start && x[x.length - 1 - end] === y[y.length - 1 - end]) end++;
  const same = (text: string): DiffLine => ({ kind: "same", text });
  const mx = x.slice(start, x.length - end);
  const my = y.slice(start, y.length - end);
  return [...x.slice(0, start).map(same), ...middle(mx, my), ...x.slice(x.length - end).map(same)];
}

function middle(x: string[], y: string[]): DiffLine[] {
  const del = (text: string): DiffLine => ({ kind: "del", text });
  const add = (text: string): DiffLine => ({ kind: "add", text });
  if (x.length * y.length > MAX_CELLS) return [...x.map(del), ...y.map(add)];
  const w = y.length + 1;
  const len = new Uint32Array((x.length + 1) * w);
  for (let i = x.length - 1; i >= 0; i--)
    for (let j = y.length - 1; j >= 0; j--)
      len[i * w + j] = x[i] === y[j] ? len[(i + 1) * w + j + 1] + 1 : Math.max(len[(i + 1) * w + j], len[i * w + j + 1]);
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < x.length && j < y.length) {
    if (x[i] === y[j]) {
      out.push({ kind: "same", text: x[i] });
      i++;
      j++;
    } else if (len[(i + 1) * w + j] >= len[i * w + j + 1]) out.push(del(x[i++]));
    else out.push(add(y[j++]));
  }
  return [...out, ...x.slice(i).map(del), ...y.slice(j).map(add)];
}

/** Only the changes with `context` lines around them; null marks lines left out. */
export function hunks(lines: readonly DiffLine[], context = 2): (DiffLine | null)[] {
  const keep = lines.map(() => false);
  lines.forEach((l, i) => {
    if (l.kind === "same") return;
    for (let k = Math.max(0, i - context); k <= Math.min(lines.length - 1, i + context); k++) keep[k] = true;
  });
  const out: (DiffLine | null)[] = [];
  lines.forEach((l, i) => {
    if (keep[i]) out.push(l);
    else if (out.length > 0 && out[out.length - 1] !== null) out.push(null);
  });
  if (out[out.length - 1] === null) out.pop();
  return out;
}
