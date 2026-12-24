// New recovery codes, shown once: copy, download as .txt, then "I saved them".
import { useState } from "react";
import { APP_NAME } from "../../config";
import { PanelFoot } from "../../components/SettingsList";
import { Button, panelClass } from "../../components/ui";

export function RecoveryCodesPanel({ codes, username, onDone }: { codes: string[]; username: string; onDone: () => void }) {
  const [copied, setCopied] = useState(false);
  const text = `${APP_NAME} recovery codes for ${username} (${window.location.host})\nEach code works once.\n\n${codes.join("\n")}\n`;

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      setCopied(false);
    }
  }

  function download() {
    const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
    const a = document.createElement("a");
    a.href = url;
    a.download = `boxship-recovery-codes-${username}.txt`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  }

  return (
    <div className={`overflow-clip ${panelClass}`} aria-labelledby="recovery-codes-title" role="region">
      <div className="space-y-4 p-4">
      <div className="space-y-1">
        <h2 id="recovery-codes-title" className="text-base font-semibold">
          Save your recovery codes
        </h2>
        <p className="max-w-prose text-sm text-muted">
          If you lose your phone, each of these codes signs you in once instead of an authenticator code. They are shown
          only now: keep them somewhere safe, such as a password manager.
        </p>
      </div>
      <ul aria-label="Recovery codes" className="grid max-w-md grid-cols-2 gap-x-4 gap-y-1.5 rounded-md border border-line bg-bg p-4 font-mono text-code tabular-nums">
        {codes.map((c) => (
          <li key={c}>{c}</li>
        ))}
      </ul>
      </div>
      <PanelFoot note={null}>
        <Button onClick={() => void copy()}>{copied ? "Copied" : "Copy"}</Button>
        <Button onClick={download}>Download .txt</Button>
        <Button variant="primary" onClick={onDone}>
          I saved them
        </Button>
      </PanelFoot>
    </div>
  );
}
