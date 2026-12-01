import { useEffect, useRef, useState } from "react";

/** One marker in the editor (1-based line and column; 0 = unknown). */
export interface EditorDiagnostic {
  line: number;
  column: number;
  message: string;
  severity: "error" | "warning";
}

interface Props {
  value: string;
  onChange: (value: string) => void;
  /** yaml: compose.yaml with YAML highlighting; env: plain text. */
  language: "yaml" | "env";
  /** Accessible name of the editor. */
  label: string;
  diagnostics?: EditorDiagnostic[];
  readOnly?: boolean;
  /** Minimum height in rem. */
  minRows?: number;
}

const NO_DIAGNOSTICS: EditorDiagnostic[] = [];

// The CodeMirror modules, loaded on first use so they stay out of the main
// bundle (only the stack pages render this component).
type CM = Awaited<ReturnType<typeof loadCodeMirror>>;

let loading: Promise<CM> | null = null;

async function loadCodeMirror() {
  const [state, view, commands, language, yaml, lint, highlight] = await Promise.all([
    import("@codemirror/state"),
    import("@codemirror/view"),
    import("@codemirror/commands"),
    import("@codemirror/language"),
    import("@codemirror/lang-yaml"),
    import("@codemirror/lint"),
    import("@lezer/highlight"),
  ]);
  return { state, view, commands, language, yaml, lint, highlight };
}

function codeMirror(): Promise<CM> {
  loading ??= loadCodeMirror().catch((e: unknown) => {
    loading = null;
    throw e;
  });
  return loading;
}

/** Converts diagnostics to CodeMirror's, clamped to the document. */
function toCM(doc: import("@codemirror/state").Text, ds: EditorDiagnostic[]) {
  return ds.map((d) => {
    const lineNo = Math.min(Math.max(d.line || 1, 1), doc.lines);
    const line = doc.line(lineNo);
    const from = d.column > 0 ? Math.min(line.from + d.column - 1, line.to) : line.from;
    return {
      from,
      to: line.to > from ? line.to : from,
      severity: d.severity,
      message: d.message,
    } satisfies import("@codemirror/lint").Diagnostic;
  });
}

function buildTheme(cm: CM) {
  const { EditorView } = cm.view;
  const { HighlightStyle, syntaxHighlighting } = cm.language;
  const { tags: t } = cm.highlight;
  // Colours follow the app's tokens, so light and dark mode both work.
  const theme = EditorView.theme({
    "&": { backgroundColor: "var(--surface)", color: "var(--fg)", fontSize: "13px" },
    "&.cm-focused": { outline: "2px solid var(--accent)", outlineOffset: "-1px" },
    ".cm-content": { fontFamily: "var(--font-mono)", caretColor: "var(--fg)" },
    ".cm-scroller": { fontFamily: "var(--font-mono)", lineHeight: "1.5" },
    ".cm-gutters": { backgroundColor: "var(--surface-2)", color: "var(--muted)", borderRight: "1px solid var(--line)" },
    ".cm-activeLine": { backgroundColor: "color-mix(in srgb, var(--accent) 6%, transparent)" },
    ".cm-activeLineGutter": { backgroundColor: "color-mix(in srgb, var(--accent) 10%, transparent)" },
    ".cm-cursor": { borderLeftColor: "var(--fg)" },
    "&.cm-focused .cm-selectionBackground, .cm-selectionBackground, ::selection": {
      backgroundColor: "color-mix(in srgb, var(--accent) 25%, transparent) !important",
    },
    ".cm-tooltip": { backgroundColor: "var(--surface)", color: "var(--fg)", border: "1px solid var(--line)" },
    ".cm-diagnostic-error": { borderLeft: "4px solid var(--bad)" },
    ".cm-diagnostic-warning": { borderLeft: "4px solid var(--warn)" },
  });
  const highlight = HighlightStyle.define([
    { tag: [t.propertyName, t.definition(t.propertyName)], color: "var(--accent)" },
    { tag: [t.string, t.special(t.string)], color: "var(--ok)" },
    { tag: [t.number, t.bool, t.null, t.atom], color: "var(--warn)" },
    { tag: [t.comment, t.lineComment, t.meta], color: "var(--muted)", fontStyle: "italic" },
    { tag: [t.labelName, t.typeName, t.keyword], color: "var(--bad)" },
  ]);
  return [theme, syntaxHighlighting(highlight)];
}

/**
 * Code editor for compose.yaml and .env: CodeMirror 6 with line numbers,
 * YAML highlighting, markers from the server's validation and two-space
 * indentation (Tab indents). CodeMirror is its own chunk; a plain textarea
 * stands in while it loads (or if it cannot load).
 */
export function ComposeEditor({ value, onChange, language, label, diagnostics = NO_DIAGNOSTICS, readOnly, minRows = 16 }: Props) {
  const [cm, setCM] = useState<CM | null>(null);
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<import("@codemirror/view").EditorView | null>(null);
  const onChangeRef = useRef(onChange);
  useEffect(() => {
    onChangeRef.current = onChange;
  });

  useEffect(() => {
    let live = true;
    codeMirror().then(
      (m) => live && setCM(m),
      () => {}, // keep the textarea
    );
    return () => {
      live = false;
    };
  }, []);

  // Create the editor once CodeMirror is here.
  useEffect(() => {
    if (!cm || !host.current) return;
    const { EditorState } = cm.state;
    const { EditorView, keymap, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection } = cm.view;
    const { defaultKeymap, history, historyKeymap, indentWithTab } = cm.commands;
    const { indentUnit } = cm.language;
    const extensions = [
      lineNumbers(),
      highlightActiveLineGutter(),
      highlightActiveLine(),
      drawSelection(),
      history(),
      keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
      EditorState.tabSize.of(2),
      indentUnit.of("  "),
      cm.lint.lintGutter(),
      buildTheme(cm),
      EditorView.contentAttributes.of({ "aria-label": label }),
      EditorView.editable.of(!readOnly),
      EditorState.readOnly.of(!!readOnly),
      EditorView.updateListener.of((u) => {
        if (u.docChanged) onChangeRef.current(u.state.doc.toString());
      }),
    ];
    if (language === "yaml") extensions.push(cm.yaml.yaml());
    const v = new EditorView({ parent: host.current, state: EditorState.create({ doc: value, extensions }) });
    view.current = v;
    return () => {
      v.destroy();
      view.current = null;
    };
    // The editor is built once per load; value and diagnostics sync below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cm, language, readOnly, label]);

  // Outside changes of the value (reload, adopt preview) replace the text.
  useEffect(() => {
    const v = view.current;
    if (!v) return;
    const cur = v.state.doc.toString();
    if (cur !== value) v.dispatch({ changes: { from: 0, to: cur.length, insert: value } });
  }, [value, cm]);

  useEffect(() => {
    const v = view.current;
    if (!v || !cm) return;
    v.dispatch(cm.lint.setDiagnostics(v.state, toCM(v.state.doc, diagnostics)));
  }, [diagnostics, cm]);

  const minHeight = `${minRows * 1.5}rem`;
  if (!cm) {
    return (
      <textarea
        aria-label={label}
        value={value}
        readOnly={readOnly}
        spellCheck={false}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Tab" || readOnly) return;
          e.preventDefault();
          const el = e.currentTarget;
          const { selectionStart: s, selectionEnd: end } = el;
          const next = value.slice(0, s) + "  " + value.slice(end);
          onChange(next);
          requestAnimationFrame(() => el.setSelectionRange(s + 2, s + 2));
        }}
        style={{ minHeight }}
        className="block w-full resize-y rounded-md border border-line-strong bg-surface p-3 font-mono text-[13px] leading-6 text-fg focus:border-accent focus:outline-none focus-visible:ring-2 focus-visible:ring-accent/25"
      />
    );
  }
  return (
    <div
      ref={host}
      data-testid="code-editor"
      style={{ minHeight }}
      className="overflow-hidden rounded-md border border-line-strong [&_.cm-editor]:min-h-[inherit] [&_.cm-scroller]:min-h-[inherit]"
    />
  );
}
