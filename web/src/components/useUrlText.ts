import { useEffect, useRef, useState } from "react";

/**
 * Text of a search field that also lives in the address. The field keeps its
 * own text, because the router updates the address in a transition: an input
 * controlled by it loses fast keystrokes and the cursor position. The address
 * follows after a short pause; a change from outside (back button, a link)
 * replaces the text.
 */
export function useUrlText(inUrl: string, write: (text: string) => void, delayMs = 250): [string, (text: string) => void] {
  const [text, setText] = useState(inUrl);
  const [seen, setSeen] = useState(inUrl);
  // Texts written to the address that have not come back yet.
  const [written, setWritten] = useState<readonly string[]>([]);
  if (inUrl !== seen) {
    setSeen(inUrl);
    const own = written.indexOf(inUrl);
    setWritten(own < 0 ? [] : written.slice(own + 1));
    if (own < 0) setText(inUrl);
  }

  const writeRef = useRef(write);
  useEffect(() => {
    writeRef.current = write;
  });
  useEffect(() => {
    if (text === inUrl) return;
    const timer = setTimeout(() => {
      setWritten((w) => [...w, text]);
      writeRef.current(text);
    }, delayMs);
    return () => clearTimeout(timer);
  }, [text, inUrl, delayMs]);

  return [text, setText];
}
