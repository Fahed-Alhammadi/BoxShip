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
  useHostAccess,
  type JoinToken,
} from "../../api/hostsAdmin";
import { useStacks } from "../../api/stacks";
import type { Host } from "../../api/types";
import { useAuth } from "../../auth/context";
import { AgentSnippet } from "../../components/AgentSnippet";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostStatusBadge, timeAgo } from "../../components/HostStatusBadge";
import { Button, ErrorBanner, inputClass } from "../../components/ui";
import { formatDate } from "../../format";
import { Modal, WaitForAgent } from "./AddHostDialog";

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3 rounded-lg border border-line bg-surface p-4">
      <h3 className="text-base font-semibold">{title}</h3>
      {children}
    </section>
  );
}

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
        <span className="text-muted">Name</span>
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
      <Button type="submit" variant="primary" disabled={busy || name.trim() === host.name} className="py-1.5">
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

function Detail({ label, value, mono }: { label: string; value?: ReactNode; mono?: boolean }) {
  return (
    <div className="grid gap-0.5 sm:grid-cols-[12rem_1fr] sm:gap-3">
      <dt className="text-muted">{label}</dt>
      <dd className={`break-all ${mono ? "font-mono text-xs leading-5" : ""}`}>{value || "—"}</dd>
    </div>
  );
}

function AgentDetails({ host }: { host: Host }) {
  const a = host.agent ?? {};
  const live = host.status === "online" || host.status === "unreachable";
  return (
    <dl className="space-y-2 text-sm">
      <Detail label="Status" value={<HostStatusBadge status={host.status} />} />
      {host.status !== "online" && host.error && <Detail label="Detail" value={host.error} />}
      <Detail label="Agent version" value={a.version} />
      {a.warning && <Detail label="Warning" value={<span className="text-warn">{a.warning}</span>} />}
      <Detail label="Agent hostname" value={a.hostname} />
      <Detail label="Key fingerprint" value={a.fingerprint} mono />
      <Detail label="First address" value={a.firstAddr} mono />
      <Detail label={live ? "Address" : "Last address"} value={a.remoteAddr} mono />
      {live && <Detail label="Connected since" value={a.connectedAt && formatDate(a.connectedAt)} />}
      {!live && <Detail label="Last seen" value={a.lastSeenAt && `${formatDate(a.lastSeenAt)} (${timeAgo(a.lastSeenAt)})`} />}
      {a.joinTokenExpiresAt && <Detail label="Join token valid until" value={formatDate(a.joinTokenExpiresAt)} />}
      {host.engine?.version && <Detail label="Docker engine" value={`${host.engine.version} · ${host.engine.os}/${host.engine.arch}`} />}
    </dl>
  );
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
      <Button onClick={() => setConfirming(true)}>Re-pair</Button>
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

/** Removing a host deletes its stack records (Milestone 4); the containers stay. */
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
      <p className="text-muted">Removes the host and everyone's access to it, and disconnects its agent.</p>
      <Button variant="danger" onClick={() => setOpen(true)}>
        Remove host
      </Button>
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
        <p role="note" className="rounded-md border border-warn bg-warn-bg px-3 py-2 text-warn">
          This is the host BoxShip runs on: anyone with access to it can take over BoxShip itself.
        </p>
      )}
      {error && <ErrorBanner>{error.message}</ErrorBanner>}
      {isPending && !error && <p className="text-muted">Loading…</p>}
      {data && users.length === 0 && teams.length === 0 && <p>No users or teams besides admins.</p>}
      {users.length > 0 && (
        <div>
          <h4 className="font-medium">Users</h4>
          <ul className="list-disc pl-5">
            {users.map((u) => (
              <li key={u.id}>{u.username}</li>
            ))}
          </ul>
        </div>
      )}
      {teams.length > 0 && (
        <div>
          <h4 className="font-medium">Teams</h4>
          <ul className="list-disc pl-5">
            {teams.map((t) => (
              <li key={t.id}>
                {t.name}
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

/** /hosts/:hostId/settings (admin): rename, agent details, re-pair, remove, who has access. */
export function HostSettingsPage() {
  const { hostId = "" } = useParams();
  const { host, isPending } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;

  if (!isAdmin) return <p className="text-sm text-muted">Only admins can change host settings.</p>;
  if (!host) return isPending ? <p className="text-muted">Loading…</p> : <ErrorBanner>Unknown host.</ErrorBanner>;

  const agent = host.kind === "agent";
  return (
    <div className="space-y-4">
      <h2 className="text-base font-semibold">Host settings</h2>
      <Section title="Name">
        <RenameForm host={host} />
      </Section>
      {agent && (
        <Section title="Agent">
          <AgentDetails host={host} />
        </Section>
      )}
      {agent && (
        <Section title="Re-pair">
          <Repair host={host} />
        </Section>
      )}
      <Section title="Who has access">
        <WhoHasAccess host={host} />
      </Section>
      {agent && (
        <Section title="Remove host">
          <Remove host={host} />
        </Section>
      )}
    </div>
  );
}
