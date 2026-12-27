import { useEffect, useRef } from "react";
import { Terminal as XTerm, type ITheme } from "@xterm/xterm";
import { FitAddon } from "@xterm/addon-fit";
import "@xterm/xterm/css/xterm.css";
import { getCsrfToken } from "../api/client";
import { apiWebSocketUrl } from "../api/containers";

export type ConsolePhase = "connecting" | "open" | "exited" | "error" | "closed";

export interface ConsoleState {
  phase: ConsolePhase;
  /** Exit code (phase "exited"). */
  code?: number;
  /** Server message (phase "error"). */
  message?: string;
}

interface Props {
  /** The console WebSocket path (under /api) for the fitted size. */
  path: (cols: number, rows: number) => string;
  onState?: (s: ConsoleState) => void;
}

/** xterm colours from the app's CSS variables, so the console follows light and dark mode. */
function themeFromCss(): ITheme {
  const css = getComputedStyle(document.documentElement);
  const v = (name: string, fallback: string) => css.getPropertyValue(name).trim() || fallback;
  return {
    background: v("--term", "#0c1322"),
    foreground: v("--fg", "#e6e9ee"),
    cursor: v("--accent", "#3ba1fd"),
    cursorAccent: v("--term", "#0c1322"),
    selectionBackground: v("--term-mark", "#2b3a58"),
  };
}

/**
 * A terminal attached to a container console over a WebSocket. The first
 * frame is the CSRF auth frame; keystrokes go out as binary frames, size
 * changes as resize frames. Mounted once per connection: the parent changes
 * its `key` to reconnect. Loaded with React.lazy, so xterm is only
 * downloaded when a console opens.
 */
export default function Terminal({ path, onState }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const stateRef = useRef(onState);
  useEffect(() => {
    stateRef.current = onState;
  }, [onState]);
  const pathRef = useRef(path);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const report = (s: ConsoleState) => stateRef.current?.(s);
    const term = new XTerm({
      cursorBlink: true,
      fontSize: 13,
      fontFamily: '"JetBrains Mono Variable", ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
      theme: themeFromCss(),
      scrollback: 5000,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    const refit = () => {
      try {
        fit.fit();
      } catch {
        // not laid out yet
      }
    };
    refit();

    report({ phase: "connecting" });
    const ws = new WebSocket(apiWebSocketUrl(pathRef.current(term.cols, term.rows)));
    ws.binaryType = "arraybuffer";
    let finished = false;
    const enc = new TextEncoder();
    const send = (data: string | Uint8Array<ArrayBuffer>) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(data);
    };
    const sendResize = () => send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));

    ws.onopen = () => {
      send(JSON.stringify({ type: "auth", csrf: getCsrfToken() }));
      sendResize();
      report({ phase: "open" });
      term.focus();
    };
    ws.onmessage = (ev: MessageEvent) => {
      if (typeof ev.data !== "string") {
        term.write(new Uint8Array(ev.data as ArrayBuffer));
        return;
      }
      let msg: { type?: string; code?: number; message?: string };
      try {
        msg = JSON.parse(ev.data) as typeof msg;
      } catch {
        return;
      }
      if (msg.type === "exit") {
        finished = true;
        term.write(`\r\n\x1b[2m[process exited with code ${msg.code ?? "?"}]\x1b[0m\r\n`);
        report({ phase: "exited", code: msg.code });
      } else if (msg.type === "error") {
        finished = true;
        term.write(`\r\n\x1b[31m${msg.message ?? "console error"}\x1b[0m\r\n`);
        report({ phase: "error", message: msg.message });
      }
    };
    ws.onclose = () => {
      if (finished) return;
      finished = true;
      term.write("\r\n\x1b[2m[disconnected]\x1b[0m\r\n");
      report({ phase: "closed" });
    };

    const subs = [
      term.onData((s) => send(enc.encode(s))),
      // Some mouse reports are binary strings (one byte per char).
      term.onBinary((s) => send(Uint8Array.from(s, (c) => c.charCodeAt(0) & 0xff))),
      term.onResize(() => sendResize()),
    ];
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(refit);
      ro.observe(el);
    } else {
      window.addEventListener("resize", refit);
    }
    const mo = new MutationObserver(() => {
      term.options.theme = themeFromCss();
    });
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });

    return () => {
      finished = true;
      ro?.disconnect();
      window.removeEventListener("resize", refit);
      mo.disconnect();
      subs.forEach((d) => d.dispose());
      ws.close();
      term.dispose();
    };
  }, []);

  return (
    <div
      ref={box}
      role="application"
      aria-label="Container console"
      className="min-h-0 w-full flex-1 overflow-hidden bg-term py-2 pl-4 [&_.xterm-viewport]:!bg-bg"
    />
  );
}
