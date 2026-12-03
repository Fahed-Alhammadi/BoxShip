import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import { useHost } from "../../api/hosts";
import {
  hostNameError,
  removeHost,
  renameHost,
  repairHost,
  setHostAddress,
  useHostAccess,
  type JoinToken,
} from "../../api/hostsAdmin";
import { useStacks } from "../../api/stacks";
import type { Host } from "../../api/types";
import { useAuth } from "../../auth/context";
import { AgentSnippet } from "../../components/AgentSnippet";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostStatusBadge, timeAgo } from "../../components/HostStatusBadge";
import { KeyRound, Trash2 } from "lucide-react";
import { Button, Card, ErrorBanner, Facts, inputClass, PageHeader } from "../../components/ui";
import { formatDate } from "../../format";
import { Modal, WaitForAgent } from "./AddHostDialog";

function RenameForm({ host }: { host: Host }) {
  const qc = useQueryClient();
  const [name, setName] = useState(host.name);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const id = useId();
  const errId = useId();

  async function submit(e: FormEvent) {
    e.preventDefault();
    const err = hostNameError(name);
    if (err) return setError(err);
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      await renameHost(host.id, name);
      await qc.invalidateQueries({ queryKey: ["hosts"] });
      setSaved(true);
    } catch (ex) {
      if (ex instanceof ApiError && ex.status === 409) setError(`A host named "${name.trim()}" already exists.`);
      else setError(ex instanceof Error ? ex.message : "Rename failed.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-2 sm:flex-row sm:items-end">
      <label htmlFor={id} className="flex flex-1 flex-col gap-1 text-sm">
        <span className="text-xs font-medium">Name</span>
        <input
          id={id}
          className={inputClass}
          value={name}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? errId : undefined}
          onChange={(e) => {
            setName(e.target.value);
            setSaved(false);
          }}
        />
      </label>
      <Button type="submit" variant="primary" disabled={busy || name.trim() === host.name}>
        Rename
      </Button>
      {error && (
        <p id={errId} role="alert" className="text-sm text-bad sm:basis-full">
          {error}
        </p>
      )}
      {saved && (
        <p role="status" className="text-sm text-ok sm:basis-full">
          Saved.
        </p>
      )}
    </form>
  );
}

/** The IP or domain name published ports are opened at, e.g. 192.168.1.10 or nas.example.com. */
function AddressForm({ host }: { host: Host }) {
  const qc = useQueryClient();
  const current = host.address ?? "";
  const [address, setAddress] = useState(current);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const id = useId();
  const hintId = useId();

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      const h = await setHostAddress(host.id, address);
      setAddress(h.address ?? "");
      await qc.invalidateQueries({ queryKey: ["hosts"] });
      setSaved(true);
    } catch (ex) {
      setError(ex instanceof Error ? ex.message : "Saving the address failed.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-2">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        <label htmlFor={id} className="flex flex-1 flex-col gap-1 text-sm">
          <span className="text-xs font-medium">IP address or domain name</span>
          <input
            id={id}
            className={`${inputClass} font-mono text-code`}
            placeholder="192.168.1.10"
            value={address}
            autoComplete="off"
            spellCheck={false}
            aria-invalid={error ? true : undefined}
            aria-describedby={hintId}
            onChange={(e) => {
              setAddress(e.target.value);
              setSaved(false);
            }}
          />
        </label>
        <Button type="submit" variant="primary" disabled={busy || address.trim().toLowerCase() === current}>
          Save
        </Button>
      </div>
      <p id={hintId} className="text-xs text-muted">
        A published port of a running container becomes a link to this address and the port, such as
        http://192.168.1.10:8080. Without http://, a port or a path.{" "}
        {host.kind === "local"
          ? "Left empty, the address you opened BoxShip with is used."
          : "Left empty, ports on this host are not links."}
      </p>
      {error && (
        <p role="alert" className="text-sm text-bad">
          {error}
        </p>
      )}
      {saved && (
        <p role="status" className="text-sm text-ok">
          Saved.
        </p>
      )}
    </form>
  );
}

const mono = (v: string | undefined) => (v ? <span className="font-mono text-code leading-5 break-all">{v}</span> : "");

function AgentDetails({ host }: { host: Host }) {
  const a = host.agent ?? {};
  const live = host.status === "online" || host.status === "unreachable";
  const rows: [string, ReactNode][] = [["Status", <HostStatusBadge status={host.status} />]];
  if (host.status !== "online" && host.error) rows.push(["Detail", host.error]);
  rows.push(["Agent version", a.version]);
  if (a.warning) rows.push(["Warning", <span className="text-warn">{a.warning}</span>]);
  rows.push(
    ["Agent hostname", a.hostname],
    ["Key fingerprint", mono(a.fingerprint)],
    ["First address", mono(a.firstAddr)],
    [live ? "Address" : "Last address", mono(a.remoteAddr)],
  );
  if (live) rows.push(["Connected since", a.connectedAt && formatDate(a.connectedAt)]);
  else rows.push(["Last seen", a.lastSeenAt && `${formatDate(a.lastSeenAt)} (${timeAgo(a.lastSeenAt)})`]);
  if (a.joinTokenExpiresAt) rows.push(["Join token valid until", formatDate(a.joinTokenExpiresAt)]);
  if (host.engine?.version) rows.push(["Docker engine", `${host.engine.version} · ${host.engine.os}/${host.engine.arch}`]);
  return <Facts rows={rows} />;
}

function Repair({ host }: { host: Host }) {
  const qc = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [token, setToken] = useState<JoinToken | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function run() {
    setConfirming(false);
    setError(null);
    try {
      setToken(await repairHost(host.id));
      await qc.invalidateQueries({ queryKey: ["hosts"] });
    } catch (ex) {
      setError(ex instanceof Error ? ex.message : "Re-pairing failed.");
    }
  }

  return (
    <div className="space-y-2 text-sm">
      <p className="text-muted">
        Issues a new join token and revokes the agent's current key. Use it when the agent's data folder was lost, or
        when an agent you do not expect has connected.
      </p>
      <div>
        <Button onClick={() => setConfirming(true)}>
          <KeyRound aria-hidden="true" />
          Re-pair
        </Button>
      </div>
      {error && <ErrorBanner>{error}</ErrorBanner>}
      {confirming && (
        <ConfirmDialog title={`Re-pair ${host.name}?`} confirmLabel="Re-pair" danger onConfirm={run} onCancel={() => setConfirming(false)}>
          <p>The current agent is disconnected until its .env has the new token.</p>
        </ConfirmDialog>
      )}
      {token && (
        <Modal title={`Pair ${host.name} again`} onClose={() => setToken(null)}>
          <p className="text-sm text-muted">
            Put the new token in the agent's .env (or use these files) and restart the agent. If its data folder still
            holds the old key, the new token makes it create a new one.
          </p>
          <AgentSnippet image={token.image} joinToken={token.joinToken} expiresAt={token.expiresAt} />
          <WaitForAgent hostId={host.id} />
          <div className="flex justify-end">
            <Button onClick={() => setToken(null)}>Close</Button>
          </div>
        </Modal>
      )}
    </div>
  );
}

/** Removing a host deletes its stack records; the containers stay. */
function StackRecordsNote({ hostId }: { hostId: string }) {
  const n = useStacks(hostId).data?.stacks?.length;
  return (
    <p className="text-muted">
      {n === undefined || n === 0
        ? "Stack records of this host are removed too; their containers keep running."
        : `${n} stack record${n === 1 ? "" : "s"} on this host ${n === 1 ? "is" : "are"} removed; their containers keep running.`}
    </p>
  );
}

function Remove({ host }: { host: Host }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inputId = useId();

  async function remove(e: FormEvent) {
    e.preventDefault();
    if (typed !== host.name) return;
    setBusy(true);
    setError(null);
    try {
      await removeHost(host.id);
      await qc.invalidateQueries({ queryKey: ["hosts"] });
      navigate("/");
    } catch (ex) {
      setError(ex instanceof Error ? ex.message : "Removing the host failed.");
      setBusy(false);
    }
  }

  return (
    <div className="space-y-2 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p className="text-muted">Removes the host and everyone's access to it, and disconnects its agent.</p>
        <Button variant="danger" onClick={() => setOpen(true)}>
          <Trash2 aria-hidden="true" />
          Remove host
        </Button>
      </div>
      {open && (
        <Modal title={`Remove ${host.name}?`} onClose={() => setOpen(false)}>
          <form onSubmit={remove} className="space-y-3 text-sm">
            <p className="text-muted">
              BoxShip forgets this host and disconnects its agent. Nothing on the host itself changes: stop the
              agent container on that host too.
            </p>
            <StackRecordsNote hostId={host.id} />
            <label htmlFor={inputId} className="flex flex-col gap-1">
              <span className="text-muted">
                Type <span className="font-mono text-fg">{host.name}</span> to confirm
              </span>
              <input id={inputId} className={inputClass} value={typed} autoFocus onChange={(e) => setTyped(e.target.value)} />
            </label>
            {error && <ErrorBanner>{error}</ErrorBanner>}
            <div className="flex justify-end gap-2">
              <Button onClick={() => setOpen(false)}>Cancel</Button>
              <Button type="submit" variant="danger" disabled={busy || typed !== host.name}>
                Remove host
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </div>
  );
}

function WhoHasAccess({ host }: { host: Host }) {
  const { data, error, isPending } = useHostAccess(host.id);
  // Tolerate a partial answer (older server, proxy error page parsed as JSON).
  const users = data?.users ?? [];
  const teams = data?.teams ?? [];
  return (
    <div className="space-y-2 text-sm">
      <p className="text-muted">Admins can use every host. Grants are managed under Settings → Users and teams.</p>
      {host.kind === "local" && (
        <p role="note" className="rounded-md border border-warn/40 bg-warn-bg px-3 py-2 text-warn">
          This is the host BoxShip runs on: anyone with access to it can take over BoxShip itself.
        </p>
      )}
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <p className="text-muted">Loading…</p>}
      {data && users.length === 0 && teams.length === 0 && <p>No users or teams besides admins.</p>}
      {users.length > 0 && (
        <div className="space-y-1.5">
          <h4 className="text-xs font-medium text-muted">Users</h4>
          <ul className="flex flex-wrap gap-1.5">
            {users.map((u) => (
              <li key={u.id} className="rounded-md border border-line bg-surface-2 px-2 py-0.5">
                {u.username}
              </li>
            ))}
          </ul>
        </div>
      )}
      {teams.length > 0 && (
        <div className="space-y-1.5">
          <h4 className="text-xs font-medium text-muted">Teams</h4>
          <ul className="divide-y divide-line rounded-md border border-line">
            {teams.map((t) => (
              <li key={t.id} className="px-3 py-1.5">
                <span className="font-medium">{t.name}</span>
                <span className="text-muted">
                  {" "}
                  ({t.members?.length ? t.members.map((m) => m.username).join(", ") : "no members"})
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}

/** /hosts/:hostId/settings (admin): rename, address, agent details, re-pair, remove, who has access. */
export function HostSettingsPage() {
  const { hostId = "" } = useParams();
  const { host, isPending } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;

  if (!isAdmin) return <p className="text-sm text-muted">Only admins can change host settings.</p>;
  if (!host) return isPending ? <p className="text-muted">Loading…</p> : <ErrorBanner>Unknown host.</ErrorBanner>;

  const agent = host.kind === "agent";
  return (
    <div className="space-y-5">
      <PageHeader title="Host settings" description="The host's name and address, its agent connection and who can use it." />
      <div className="grid items-start gap-5 xl:grid-cols-2">
        <div className="grid min-w-0 gap-5">
          <Card title="Name">
            <RenameForm host={host} />
          </Card>
          <Card title="Address">
            <AddressForm host={host} />
          </Card>
          {agent && (
            <Card title="Agent">
              <AgentDetails host={host} />
            </Card>
          )}
        </div>
        <div className="grid min-w-0 gap-5">
          <Card title="Who has access">
            <WhoHasAccess host={host} />
          </Card>
          {agent && (
            <Card title="Re-pair">
              <Repair host={host} />
            </Card>
          )}
        </div>
      </div>
      {agent && (
        <Card title="Remove host">
          <Remove host={host} />
        </Card>
      )}
    </div>
  );
}
