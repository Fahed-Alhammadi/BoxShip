import { useId, useState, type ReactNode } from "react";
import { shortGpuUuid, useGpuInfo, type GpuInfoNormalized } from "../api/gpu";
import {
  DEFAULT_GPU_CAPABILITIES,
  GPU_CAPABILITIES,
  MAX_GPU_COUNT,
  type FieldError,
  type GpuMode,
  type GpuSpec,
} from "../api/spec";
import { inputClass } from "./ui";

export interface GpuSectionProps {
  hostId: string;
  /** The form's GPU request; null = none. */
  value: GpuSpec | null;
  onChange: (v: GpuSpec | null) => void;
  /** The form's current field error when it is a GPU field ("gpu", "gpu.count", "gpu.deviceIds[1]"…). */
  error?: FieldError | null;
}

/** The section's one-line summary when it is collapsed. */
export function gpuSummary(v: GpuSpec | null): string | undefined {
  if (!v || v.mode === "") return undefined;
  switch (v.mode) {
    case "all":
      return "all GPUs";
    case "count":
      return `${v.count ?? 0} GPU${v.count === 1 ? "" : "s"}`;
    case "devices":
      return `${v.deviceIds?.length ?? 0} selected`;
    default:
      return "set outside BoxShip";
  }
}

const capabilityHints: Record<string, string> = {
  gpu: "always on",
  utility: "nvidia-smi and monitoring",
  compute: "CUDA and OpenCL",
  graphics: "OpenGL and Vulkan",
  video: "video encode and decode",
  display: "X11 display",
  compat32: "32-bit applications",
};

const modes: { mode: GpuMode; label: string; hint: string }[] = [
  { mode: "", label: "None", hint: "No GPU access" },
  { mode: "all", label: "All GPUs", hint: "Every GPU of the host" },
  { mode: "count", label: "Number of GPUs", hint: "Any free GPUs, by number" },
  { mode: "devices", label: "Specific GPUs", hint: "Chosen GPUs only" },
];

/** Which control a server field error belongs to. */
function errorPlace(field: string | undefined): "mode" | "count" | "devices" | "capabilities" {
  if (field?.startsWith("gpu.count")) return "count";
  if (field?.startsWith("gpu.deviceIds")) return "devices";
  if (field?.startsWith("gpu.capabilities")) return "capabilities";
  return "mode";
}

/** Canonical order of the capability names. */
function sortCaps(caps: string[]): string[] {
  const known = GPU_CAPABILITIES as readonly string[];
  return [...caps].sort((a, b) => known.indexOf(a) - known.indexOf(b));
}

/** Container form, GPU section: none · all · number · specific GPUs, capabilities, availability. */
export function GpuSection({ hostId, value, onChange, error }: GpuSectionProps) {
  const id = useId();
  const info = useGpuInfo(hostId);
  // A request set outside BoxShip stays selectable after the user
  // tries another mode, so it can be kept after all.
  const [custom] = useState<GpuSpec | null>(value?.mode === "custom" ? value : null);
  const mode: GpuMode = value?.mode ?? "";
  const caps = value?.capabilities?.length ? value.capabilities : DEFAULT_GPU_CAPABILITIES;
  // An error whose control is not shown (e.g. for another mode) goes under the modes.
  const shown = { mode: true, count: mode === "count", devices: mode === "devices", capabilities: ["all", "count", "devices"].includes(mode) };
  const place = shown[errorPlace(error?.field)] ? errorPlace(error?.field) : "mode";
  const errId = `${id}-error`;
  const errorText = (where: typeof place) =>
    error && place === where ? (
      <p id={errId} className="text-xs text-bad">
        {error.message}
      </p>
    ) : null;
  const invalid = (where: typeof place) =>
    error && place === where ? { "aria-invalid": true as const, "aria-describedby": errId } : {};

  const choose = (m: GpuMode) => {
    if (m === mode) return;
    if (m === "") return onChange(null);
    if (m === "custom") return onChange(custom);
    const capabilities = value?.mode === "custom" ? DEFAULT_GPU_CAPABILITIES : caps;
    if (m === "all") onChange({ mode: "all", capabilities });
    else if (m === "count") onChange({ mode: "count", count: value?.count && value.count > 0 ? value.count : 1, capabilities });
    else onChange({ mode: "devices", deviceIds: value?.mode === "devices" ? (value.deviceIds ?? []) : [], capabilities });
  };

  const options = custom ? [...modes, { mode: "custom" as GpuMode, label: "Keep as is", hint: "Set outside BoxShip" }] : modes;

  return (
    <div className="space-y-4">
      <Availability q={info} wanted={mode !== ""} />

      <fieldset className="space-y-2" {...invalid("mode")}>
        <legend className="mb-2 text-sm font-medium">GPU access</legend>
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
          {options.map((o) => (
            <label
              key={o.mode || "none"}
              className="flex cursor-pointer items-start gap-2 rounded-lg border border-line p-3 text-sm has-[:checked]:border-accent has-[:checked]:bg-accent/5 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-accent"
            >
              <input
                type="radio"
                name={`${id}-mode`}
                className="mt-0.5 accent-[var(--accent)]"
                checked={mode === o.mode}
                onChange={() => choose(o.mode)}
              />
              <span>
                <span className="block font-medium">{o.label}</span>
                <span className="block text-xs text-muted">{o.hint}</span>
              </span>
            </label>
          ))}
        </div>
        {errorText("mode")}
      </fieldset>

      {mode === "custom" && <CustomRequest />}

      {mode === "count" && value && (
        <CountField
          value={value.count ?? 1}
          onChange={(count) => onChange({ ...value, count })}
          invalid={invalid("count")}
          error={errorText("count")}
        />
      )}

      {mode === "devices" && value && (
        <DevicesField
          info={info.data}
          ids={value.deviceIds ?? []}
          onChange={(deviceIds) => onChange({ ...value, deviceIds })}
          invalid={invalid("devices")}
          error={errorText("devices")}
        />
      )}

      {(mode === "all" || mode === "count" || mode === "devices") && value && (
        <fieldset className="space-y-2" {...invalid("capabilities")}>
          <legend className="mb-1 text-sm font-medium">Capabilities</legend>
          <p className="text-xs text-muted">What the container may use. The defaults suit CUDA applications.</p>
          <div className="grid gap-x-4 gap-y-1 sm:grid-cols-2">
            {GPU_CAPABILITIES.map((c) => (
              <label key={c} className="flex items-start gap-2 text-sm">
                <input
                  type="checkbox"
                  className="mt-0.5"
                  checked={c === "gpu" || caps.includes(c)}
                  disabled={c === "gpu"}
                  onChange={(e) => {
                    const next = e.target.checked ? [...caps, c] : caps.filter((x) => x !== c);
                    onChange({ ...value, capabilities: sortCaps([...new Set(["gpu", ...next])]) });
                  }}
                />
                <span>
                  <span className="font-mono">{c}</span>{" "}
                  <span className="text-xs text-muted">{capabilityHints[c]}</span>
                </span>
              </label>
            ))}
          </div>
          {errorText("capabilities")}
        </fieldset>
      )}

      {(mode === "all" || mode === "count" || mode === "devices") && value && (
        <>
          <p className="text-xs text-muted">
            Access does not set GPU memory aside and is not exclusive: other containers can use the same GPU.
          </p>
          <ComposePreview text={gpuComposeText({ ...value, capabilities: caps })} />
        </>
      )}
    </div>
  );
}

/** The same request as a Compose service's `deploy` block. */
export function gpuComposeText(v: GpuSpec): string {
  const which =
    v.mode === "devices"
      ? `device_ids: [${(v.deviceIds ?? []).map((d) => JSON.stringify(d)).join(", ")}]`
      : `count: ${v.mode === "count" ? (v.count ?? 0) : "all"}`;
  return [
    "deploy:",
    "  resources:",
    "    reservations:",
    "      devices:",
    "        - driver: nvidia",
    `          ${which}`,
    `          capabilities: [${(v.capabilities ?? []).join(", ")}]`,
  ].join("\n");
}

function ComposePreview({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <details className="rounded-md border border-line text-sm">
      <summary className="cursor-pointer px-3 py-2 font-medium">The same in a Compose file</summary>
      <div className="space-y-2 border-t border-line p-3">
        <p className="text-xs text-muted">Goes under the service. BoxShip sets this for you on a container; copy it for a stack.</p>
        <pre className="overflow-x-auto rounded-md bg-bg p-3 font-mono text-code">{text}</pre>
        <div className="flex items-center gap-2">
          <button
            type="button"
            className="cursor-pointer rounded-md border border-line-strong bg-surface px-3 py-1.5 text-sm hover:bg-surface-2"
            onClick={() => {
              void navigator.clipboard?.writeText(text).then(() => setCopied(true));
            }}
          >
            Copy
          </button>
          <span role="status" className="text-xs text-muted">
            {copied ? "Copied" : ""}
          </span>
        </div>
      </div>
    </details>
  );
}

function Availability({ q, wanted }: { q: ReturnType<typeof useGpuInfo>; wanted: boolean }) {
  if (q.isPending) {
    return (
      <p role="status" className="text-sm text-muted">
        Checking the host's GPU support…
      </p>
    );
  }
  if (q.error || !q.data) {
    return (
      <p role="status" className="text-sm text-muted">
        GPU support could not be checked{q.error ? `: ${q.error.message}` : ""}.
      </p>
    );
  }
  const g = q.data;
  if (g.available) {
    const n = g.devices.length;
    const via = g.runtime ? "NVIDIA runtime" : "CDI devices";
    return (
      <p role="status" className="text-sm text-muted">
        <span className="font-medium text-ok">GPU support available</span> ({via})
        {n > 0 ? `: ${n} GPU${n === 1 ? "" : "s"} found.` : "."}
      </p>
    );
  }
  if (!wanted) {
    return (
      <p role="status" className="text-sm text-muted">
        This host reports no NVIDIA GPU support.
      </p>
    );
  }
  return (
    <div role="alert" className="rounded-md border border-warn bg-warn-bg px-3 py-2 text-sm text-warn">
      <p className="font-medium">This host reports no NVIDIA GPU support.</p>
      {g.reason && <p>{g.reason}</p>}
      <p>You can still save; the container will not start until the host can run GPU containers.</p>
    </div>
  );
}

function CustomRequest() {
  return (
    <p className="rounded-md border border-line bg-idle-bg px-3 py-2 text-sm">
      Set outside BoxShip; kept as is. Choose another option to replace it.
    </p>
  );
}

type Invalid = { "aria-invalid"?: true; "aria-describedby"?: string };

function CountField({
  value,
  onChange,
  invalid,
  error,
}: {
  value: number;
  onChange: (n: number) => void;
  invalid: Invalid;
  error: ReactNode;
}) {
  const id = useId();
  const [text, setText] = useState(String(value));
  const set = (n: number) => {
    setText(String(n));
    onChange(n);
  };
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-sm font-medium">
        Number of GPUs
      </label>
      <div className="flex items-center gap-1">
        <button
          type="button"
          aria-label="One GPU less"
          className="h-8 w-8 cursor-pointer rounded-md border border-line-strong bg-surface shadow-xs hover:bg-surface-2 disabled:cursor-not-allowed disabled:opacity-50"
          disabled={value <= 1}
          onClick={() => set(Math.max(1, value - 1))}
        >
          −
        </button>
        <input
          id={id}
          className={`${inputClass} w-16 text-center tabular-nums`}
          inputMode="numeric"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            const n = Number(e.target.value);
            // Anything else is sent as is and refused with a message.
            onChange(e.target.value.trim() === "" ? 0 : Number.isFinite(n) ? n : 0);
          }}
          {...invalid}
        />
        <button
          type="button"
          aria-label="One GPU more"
          className="h-8 w-8 cursor-pointer rounded-md border border-line-strong bg-surface shadow-xs hover:bg-surface-2 disabled:cursor-not-allowed disabled:opacity-50"
          disabled={value >= MAX_GPU_COUNT}
          onClick={() => set(Math.min(MAX_GPU_COUNT, value + 1))}
        >
          +
        </button>
      </div>
      {error}
    </div>
  );
}

function DevicesField({
  info,
  ids,
  onChange,
  invalid,
  error,
}: {
  info: GpuInfoNormalized | undefined;
  ids: string[];
  onChange: (ids: string[]) => void;
  invalid: Invalid;
  error: ReactNode;
}) {
  const id = useId();
  const devices = info?.devices ?? [];
  const known = new Set(devices.map((d) => d.uuid));
  // Without a GPU list (old agent, not Linux), or when the container names
  // GPUs the list does not show (indexes, MIG devices), the IDs are typed.
  const [choice, setChoice] = useState<"list" | "text" | null>(null);
  const [text, setText] = useState(ids.join("\n"));
  const useText = devices.length === 0 || (choice ? choice === "text" : ids.some((x) => !known.has(x)));

  if (useText) {
    return (
      <div className="space-y-1">
        <label htmlFor={id} className="block text-sm font-medium">
          GPUs
        </label>
        <textarea
          id={id}
          className={`${inputClass} h-24 w-full font-mono`}
          value={text}
          placeholder={"0\nGPU-6c1f8e2a-3b4d-4e5f-9a0b-1c2d3e4f5a6b"}
          aria-describedby={invalid["aria-describedby"] ?? `${id}-hint`}
          aria-invalid={invalid["aria-invalid"]}
          onChange={(e) => {
            setText(e.target.value);
            onChange(
              e.target.value
                .split(/[\s,]+/)
                .map((s) => s.trim())
                .filter(Boolean),
            );
          }}
        />
        <p id={`${id}-hint`} className="text-xs text-muted">
          One per line: a GPU index (0, 1…), a GPU-… UUID or a MIG-… device.
          {devices.length === 0 && " This host did not list its GPUs."}
        </p>
        {devices.length > 0 && (
          <button
            type="button"
            className="cursor-pointer text-xs text-accent hover:underline"
            onClick={() => {
              onChange(ids.filter((x) => known.has(x)));
              setChoice("list");
            }}
          >
            Choose from the host's GPUs
          </button>
        )}
        {error}
      </div>
    );
  }

  return (
    <fieldset className="space-y-2" {...invalid}>
      <legend className="mb-1 text-sm font-medium">GPUs</legend>
      <ul className="space-y-1">
        {devices.map((d) => (
          <li key={d.uuid}>
            <label className="flex items-start gap-2 rounded-md border border-line px-3 py-2 text-sm has-[:checked]:border-accent">
              <input
                type="checkbox"
                className="mt-0.5"
                checked={ids.includes(d.uuid)}
                onChange={(e) =>
                  onChange(e.target.checked ? [...ids, d.uuid] : ids.filter((x) => x !== d.uuid))
                }
              />
              <span className="min-w-0">
                <span className="block font-medium">
                  GPU {d.index}: {d.model || "NVIDIA GPU"}
                </span>
                <span className="block font-mono text-code text-muted" title={d.uuid}>
                  {shortGpuUuid(d.uuid)} · bus {d.busId}
                </span>
              </span>
            </label>
          </li>
        ))}
      </ul>
      <button
        type="button"
        className="cursor-pointer text-xs text-accent hover:underline"
        onClick={() => {
          setText(ids.join("\n"));
          setChoice("text");
        }}
      >
        Type GPU IDs instead
      </button>
      {error}
    </fieldset>
  );
}
