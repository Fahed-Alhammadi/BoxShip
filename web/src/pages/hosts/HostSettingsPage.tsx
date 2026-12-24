import { useId, useState, type FormEvent, type ReactNode } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
import { useHost } from "../../api/hosts";
import { useActionsBlocked } from "../../api/live";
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
import { FieldsChanged } from "../../components/ChangedMeanwhile";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { HostStatusBadge, timeAgo } from "../../components/HostStatusBadge";
import { KeyRound, Trash2, User, UsersRound } from "lucide-react";
import { SettingRow } from "../../components/SettingsList";
import { Button, Card, ErrorBanner, Facts, FormRow, inputClass, NotRefreshed, PageHeader, panelClass, SkeletonLines, table } from "../../components/ui";
import { useFormDraft } from "../../components/useFormDraft";
import { useFormsGuard, useReportDirty, type ReportDirty } from "../../components/useUnsavedGuard";
import { formatDate, sentenceCase } from "../../format";
import { toast } from "../../toast";
import { Modal, WaitForAgent } from "./AddHostDialog";

function RenameForm({ host, report }: { host: Host; report: ReportDirty }) {
  const qc = useQueryClient();
  const draft = useFormDraft({ name: host.name });
  const { name } = draft.value;
  useReportDirty(report, "name", name.trim() !== host.name);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const conflict = !busy && draft.conflicts.length > 0;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || conflict) return;
    const err = hostNameError(name);
    if (err) return setError(err);
    setBusy(true);
    setError(null);
    try {
      const now = await renameHost(host.id, name);
      await qc.invalidateQueries({ queryKey: ["hosts"] });
      draft.saved(draft.value, { name: now?.name ?? name.trim() });
      toast("Host renamed.");
    } catch (ex) {
      if (ex instanceof ApiError && ex.status === 409) setError(`A host named "${name.trim()}" already exists.`);
      else setError(ex instanceof Error ? ex.message : "Rename failed.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} noValidate className="space-y-3">
      <FormRow label="Name" error={error && <span role="alert">{error}</span>}>
        {(f) => (
          <div className="flex gap-2">
            <input
              {...f}
              className={`${inputClass} min-w-0 flex-1`}
              value={name}
              onChange={(e) => {
                draft.set({ name: e.target.value });
                setError(null);
              }}
            />
            <Button type="submit" disabled={busy || conflict || name.trim() === host.name}>
              Rename
            </Button>
          </div>
        )}
      </FormRow>
      {conflict && (
        <FieldsChanged fields={[`The name is now ${host.name}`]} onTheirs={draft.takeTheirs} onMine={draft.keepMine} />
      )}
    </form>
  );
}

/** The IP or domain name published ports are opened at, e.g. 192.168.1.10 or nas.example.com. */
function AddressForm({ host, report }: { host: Host; report: ReportDirty }) {
  const qc = useQueryClient();
  const current = host.address ?? "";
  const draft = useFormDraft({ address: current });
  const { address } = draft.value;
  useReportDirty(report, "address", address.trim().toLowerCase() !== current);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const conflict = !busy && draft.conflicts.length > 0;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || conflict) return;
    setBusy(true);
    setError(null);
    try {
      const h = await setHostAddress(host.id, address);
      await qc.invalidateQueries({ queryKey: ["hosts"] });
      draft.saved(draft.value, { address: h.address ?? "" });
      toast("Address saved.");
    } catch (ex) {
      setError(ex instanceof Error ? ex.message : "Saving the address failed.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} noValidate className="space-y-3">
      <FormRow
        label="IP address or domain name"
        help={
          <>
            A published port of a running container becomes a link to this address and the port, such as
            http://192.168.1.10:8080. Without http://, a port or a path.{" "}
            {host.kind === "local"
              ? "Left empty, the address you opened BoxShip with is used."
              : "Left empty, ports on this host are not links."}
          </>
        }
      >
        {(f) => (
          <div className="flex gap-2">
            <input
              {...f}
              className={`${inputClass} min-w-0 flex-1 font-mono text-code`}
              placeholder="192.168.1.10"
              value={address}
              autoComplete="off"
              spellCheck={false}
              aria-invalid={error ? true : undefined}
              onChange={(e) => {
                draft.set({ address: e.target.value });
                setError(null);
              }}
            />
            <Button type="submit" disabled={busy || conflict || address.trim().toLowerCase() === current}>
              Save
            </Button>
          </div>
        )}
      </FormRow>
      {error && <ErrorBanner>{error}</ErrorBanner>}
      {conflict && (
        <FieldsChanged
          fields={[current ? `The address is now ${current}` : "The address was removed"]}
          onTheirs={draft.takeTheirs}
          onMine={draft.keepMine}
        />
      )}
    </form>
  );
}

const mono = (v: string | undefined) => (v ? <span className="font-mono text-code leading-5 break-all">{v}</span> : "");

function AgentDetails({ host }: { host: Host }) {
  const a = host.agent ?? {};
  const live = host.status === "online" || host.status === "unreachable";
  const rows: [string, ReactNode][] = [["Status", <HostStatusBadge status={host.status} />]];
  if (host.status !== "online" && host.error) rows.push(["Detail", sentenceCase(host.error)]);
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
  // What this agent never reported is left out.
  return <Facts known rows={rows} />;
}

function Repair({ host }: { host: Host }) {
  const qc = useQueryClient();
  const blocked = useActionsBlocked(undefined);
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
    <SettingRow
      label="Re-pair the agent"
      hint="Issues a new join token and revokes the agent's current key. Use it when the agent's data folder was lost, or when an agent you do not expect has connected."
      control={
        <Button onClick={() => setConfirming(true)} disabled={blocked !== ""} title={blocked || undefined}>
          <KeyRound aria-hidden="true" />
          Re-pair
        </Button>
      }
    >
      {error && (
        <div className="pt-3">
          <ErrorBanner onDismiss={() => setError(null)}>{error}</ErrorBanner>
        </div>
      )}
      {confirming && (
        <ConfirmDialog title={`Re-pair ${host.name}?`} confirmLabel="Re-pair" danger onConfirm={run} onCancel={() => setConfirming(false)}>
          <p>The current agent is disconnected until its .env has the new token.</p>
        </ConfirmDialog>
      )}
      {token && (
        <Modal title={`Pair ${host.name} again`} keepOpen onClose={() => setToken(null)}>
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
    </SettingRow>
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

function Remove({ host, onRemoved }: { host: Host; onRemoved: () => void }) {
  const qc = useQueryClient();
  const navigate = useNavigate();
  const blocked = useActionsBlocked(undefined);
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const inputId = useId();

  async function remove(e: FormEvent) {
    e.preventDefault();
    if (busy || typed !== host.name) return;
    setBusy(true);
    setError(null);
    try {
      await removeHost(host.id);
      await qc.invalidateQueries({ queryKey: ["hosts"] });
      onRemoved();
      navigate("/");
    } catch (ex) {
      setError(ex instanceof Error ? ex.message : "Removing the host failed.");
      setBusy(false);
    }
  }

  return (
    <SettingRow
      label="Remove this host"
      hint="Removes the host and everyone's access to it, and disconnects its agent."
      control={
        <Button variant="danger" onClick={() => setOpen(true)} disabled={blocked !== ""} title={blocked || undefined}>
          <Trash2 aria-hidden="true" />
          Remove host
        </Button>
      }
    >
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
              <Button type="submit" variant="destructive" disabled={busy || typed !== host.name}>
                Remove host
              </Button>
            </div>
          </form>
        </Modal>
      )}
    </SettingRow>
  );
}

function WhoHasAccess({ host }: { host: Host }) {
  const { data, error, isPending, dataUpdatedAt } = useHostAccess(host.id);
  // Tolerate a partial answer (older server, proxy error page parsed as JSON).
  const users = data?.users ?? [];
  const teams = data?.teams ?? [];
  return (
    <Card title="Who has access" flush>
      {host.kind === "local" && (
        <p role="note" className="border-b border-line bg-warn-bg px-4 py-2.5 text-sm text-warn">
          This is the host BoxShip runs on: anyone with access to it can take over BoxShip itself.
        </p>
      )}
      {error && (
        <div className="p-4">{data ? <NotRefreshed error={error} at={dataUpdatedAt} /> : <ErrorBanner>{error.message}</ErrorBanner>}</div>
      )}
      {isPending && !error && <SkeletonLines rows={2} />}
      {data && users.length === 0 && teams.length === 0 && (
        <p className="border-b border-line px-4 py-2.5 text-sm">No users or teams besides admins.</p>
      )}
      <ul className="divide-y divide-line border-line text-sm not-empty:border-b">
        {users.map((u) => (
          <li key={`u${u.id}`} className="flex min-h-10 items-center gap-3 px-4 py-1.5">
            <User aria-hidden="true" className="size-4 shrink-0 text-muted" />
            <Link to={`/settings/users/${u.id}`} className={`${table.name} [overflow-wrap:anywhere]`}>
              {u.username}
            </Link>
            <span className="ml-auto text-xs text-muted">User</span>
          </li>
        ))}
        {teams.map((t) => (
          <li key={`t${t.id}`} className="flex min-h-10 items-center gap-3 px-4 py-1.5">
            <UsersRound aria-hidden="true" className="size-4 shrink-0 text-muted" />
            <span className="min-w-0">
              <Link to={`/settings/teams/${t.id}`} className={`${table.name} [overflow-wrap:anywhere]`}>
                {t.name}
              </Link>
              <span className="block text-xs [overflow-wrap:anywhere] text-muted">
                {t.members?.length ? t.members.map((m) => m.username).join(", ") : "No members"}
              </span>
            </span>
            <span className="ml-auto text-xs text-muted">Team</span>
          </li>
        ))}
      </ul>
      <p className="px-4 py-2.5 text-xs text-muted">
        Admins can use every host. Access is granted under{" "}
        <Link to="/settings/users" className="text-accent hover:underline">
          Users & teams
        </Link>
        .
      </p>
    </Card>
  );
}

/** /hosts/:hostId/settings (admin): rename, address, agent details, re-pair, remove, who has access. */
export function HostSettingsPage() {
  const { hostId = "" } = useParams();
  const { host, isPending } = useHost(hostId);
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;

  if (!isAdmin) return <p className="text-sm text-muted">Only admins can change host settings.</p>;
  if (!host) return isPending ? <SkeletonLines rows={6} className={panelClass} /> : <ErrorBanner>Unknown host.</ErrorBanner>;

  return <HostSettings key={host.id} host={host} />;
}

function HostSettings({ host }: { host: Host }) {
  const guard = useFormsGuard("the host settings");
  const agent = host.kind === "agent";
  return (
    <div className="space-y-4">
      {guard.dialog}
      <PageHeader title="Host settings" description="The host's name and address, its agent connection and who can use it." />
      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <div className="grid min-w-0 grid-cols-1 gap-4">
          <Card title="Name and address">
            <div className="grid grid-cols-1 items-start gap-x-6 gap-y-4 md:grid-cols-2">
              <RenameForm host={host} report={guard.report} />
              <AddressForm host={host} report={guard.report} />
            </div>
          </Card>
          {agent && (
            <Card title="Agent">
              <AgentDetails host={host} />
            </Card>
          )}
          {agent && (
            <section aria-label="Agent connection" className={`divide-y divide-line ${panelClass}`}>
              <Repair host={host} />
              <Remove host={host} onRemoved={guard.release} />
            </section>
          )}
        </div>
        <WhoHasAccess host={host} />
      </div>
    </div>
  );
}
