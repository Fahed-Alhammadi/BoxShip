export const MAX_LOG_LINES = 10000;

export interface Line {
  id: number; // stable, increasing: used as the React key
  text: string;
  /** Written by the viewer ("Reconnected"), not by the container. */
  note?: boolean;
}

/** The single log buffer, mutated in place; a version counter tells React when it changed. */
export interface LogBuffer {
  lines: Line[];
  nextId: number;
  /** How many lines were dropped from the front since the start, to keep the scroll position. */
  trimmed: number;
}

export function resetBuffer(buf: LogBuffer): void {
  buf.lines.length = 0;
}

export function addLines(buf: LogBuffer, texts: readonly string[], note = false): void {
  for (const text of texts) buf.lines.push(note ? { id: buf.nextId++, text, note } : { id: buf.nextId++, text });
  const over = buf.lines.length - MAX_LOG_LINES;
  if (over > 0) {
    buf.lines.splice(0, over);
    buf.trimmed += over;
  }
}

/** Splits received text into whole lines and the unfinished rest. */
export function splitLines(partial: string, text: string): { lines: string[]; rest: string } {
  const lines = (partial + text).split("\n");
  const rest = lines.pop() ?? "";
  return { lines: lines.map((l) => (l.endsWith("\r") ? l.slice(0, -1) : l)), rest };
}

/**
 * After a reconnect the server sends the last lines again. Returns the ones
 * after what the buffer (`have`) ends with, or null when the two do not
 * overlap: then more was logged in between than was sent again.
 */
export function linesAfter(have: readonly string[], got: readonly string[]): string[] | null {
  if (have.length === 0) return [...got];
  // The overlap reaches back to the first line sent again, or to the first
  // one kept. The longest candidate first: repeated lines are not doubled.
  for (let end = got.length; end > 0; end--) {
    const n = Math.min(end, have.length);
    let k = 0;
    while (k < n && got[end - 1 - k] === have[have.length - 1 - k]) k++;
    if (k === n) return got.slice(end);
  }
  return null;
}
