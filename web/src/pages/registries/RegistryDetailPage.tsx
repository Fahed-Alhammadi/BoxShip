import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { ApiError, changedMeanwhile } from "../../api/client";
import { useHosts } from "../../api/hosts";
import {
  createRegistry,
  deleteRegistry,
  kindLabel,
  REGISTRY_KINDS,
  registriesKey,
  testRegistry,
  updateRegistry,
  useRegistries,
  type RegistryPatch,
  type RegistryTestRequest,
} from "../../api/registries";
import type {
  Registry,
  RegistryKind,
  RegistryTestResult,
} from "../../api/types";
import { FieldsChanged } from "../../components/ChangedMeanwhile";
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { NotFound } from "../../components/LoadFailed";
import { ActionPanel, FormSection, PanelFoot, SettingsHeader, settingsPage, SettingsState } from "../../components/SettingsList";
import { Badge, Button, ErrorBanner, inputClass, LineSkeleton } from "../../components/ui";
import { useFormDraft } from "../../components/useFormDraft";
import { useUnsavedGuard } from "../../components/useUnsavedGuard";
import { toast } from "../../toast";
import {
  errorMessage,
  Field,
  Switch,
  useAdminId,
} from "../users/shared";

const PARENT = { to: "/settings/registries", label: "Registries" };
const REAUTH = "Enter the password again to change the address or username.";
const SHARED_HINT =
  "All users can pull with this login. They never see the password.";

/** Same address normalisation as the server, for "did the address change?". */
function normAddress(kind: RegistryKind, s: string): string {
  const fixed = REGISTRY_KINDS.find((k) => k.kind === kind)?.address;
  if (fixed) return fixed;
  return s
    .trim()
    .replace(/^https:\/\//i, "")
    .replace(/\/+$/, "")
    .toLowerCase();
}

/** The fields the server knows; the password is only ever sent. */
type FormState = {
  name: string;
  kind: RegistryKind;
  address: string;
  username: string;
  shared: boolean;
};

const LABELS: Record<keyof FormState, string> = {
  name: "Name",
  kind: "Kind",
  address: "Address",
  username: "Username",
  shared: "Shared",
};

function fromRegistry(r: Registry): FormState {
  return {
    name: r.name,
    kind: r.kind,
    address: r.address,
    username: r.username,
    shared: r.shared,
  };
}

const EMPTY: FormState = {
  name: "Docker Hub",
  kind: "dockerhub",
  address: "",
  username: "",
  shared: false,
};

/**
 * Settings → Registries → Add registry (no :registryId) or one registry:
 * edit, test on a host, delete. Administrators only.
 */
export function RegistryDetailPage() {
  const { registryId } = useParams();
  const adminId = useAdminId();
  const registries = useRegistries(adminId !== null && !!registryId);
  const list = Array.isArray(registries.data) ? registries.data : [];
  const reg = registryId
    ? list.find((r) => String(r.id) === registryId)
    : undefined;

  let body;
  if (adminId === null) {
    body = (
      <p className="text-sm text-muted">
        Only administrators can manage registries.
      </p>
    );
  } else if (!registryId) {
    body = <RegistryForm />;
  } else if (!reg) {
    if (registries.data || registries.error)
      return <NotFound q={registries.data ? undefined : registries} kind="registry" as="h1" back={PARENT} all="All registries" />;
    body = null; // on its way
  } else {
    body = <RegistryForm key={reg.id} registry={reg} />;
  }

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        title={
          !registryId ? "Add registry" : reg ? reg.name : adminId !== null && registries.isPending ? <LineSkeleton className="w-40" /> : "Registry"
        }
        parent={PARENT}
        description={
          reg && (
            <>
              {kindLabel(reg.kind)} · <span className="font-mono text-code">{reg.address}</span>
            </>
          )
        }
        badges={reg?.shared && <Badge tone="ok">Shared</Badge>}
      />
      {/* A failed refresh never takes a half-filled form away. */}
      {adminId !== null && registryId && <SettingsState query={registries} rows={8} />}
      {body}
    </section>
  );
}

function RegistryForm({ registry }: { registry?: Registry }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  // Only what this admin changes, over the server's current values.
  const draft = useFormDraft<FormState>(
    registry ? fromRegistry(registry) : EMPTY,
  );
  const [password, setPasswordText] = useState("");
  const form = { ...draft.value, password };
  // The saved login the typed password was meant for: it must not end up at
  // another registry because someone else changed the address meanwhile.
  const login = registry ? `${registry.address}\n${registry.username}` : "";
  const [passwordFor, setPasswordFor] = useState(login);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{
    message: string;
    field?: string;
  } | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const fixed = REGISTRY_KINDS.find((k) => k.kind === form.kind)?.address ?? "";
  const set = (patch: Partial<FormState>) => {
    draft.set(patch);
  };
  const setPassword = (v: string) => {
    if (password === "") setPasswordFor(login);
    setPasswordText(v);
  };
  const guard = useUnsavedGuard(
    draft.dirty || password !== "",
    registry ? "this registry" : "the new registry",
  );
  const loginMoved = password !== "" && passwordFor !== login;
  // While the own save runs, its values may arrive through a refetch first.
  const conflicts = busy ? [] : draft.conflicts.map((k) => LABELS[k]);
  if (!busy && loginMoved)
    conflicts.push("The login the typed password belongs to");

  const moved =
    !!registry &&
    (normAddress(registry.kind, form.address) !== registry.address ||
      form.username !== registry.username);
  const needsPassword = !registry || moved;
  const clientError = !form.name.trim()
    ? { field: "name", message: "Enter a name." }
    : form.kind === "v2" && !form.address.trim()
      ? {
          field: "address",
          message: "Enter the registry address (host or host:port).",
        }
      : !form.username
        ? { field: "username", message: "Enter the username." }
        : needsPassword && !form.password
          ? {
              field: "password",
              message: registry
                ? REAUTH
                : "Enter the password or access token.",
            }
          : null;

  function changeKind(kind: RegistryKind) {
    const wasDefault =
      REGISTRY_KINDS.some((k) => k.label === form.name) || !form.name.trim();
    set({
      kind,
      address: "",
      name: wasDefault ? (kind === "v2" ? "" : kindLabel(kind)) : form.name,
    });
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || clientError || conflicts.length > 0) return;
    setBusy(true);
    setError(null);
    try {
      if (!registry) {
        const created = await createRegistry({
          name: form.name.trim(),
          kind: form.kind,
          address: form.kind === "v2" ? form.address.trim() : undefined,
          username: form.username,
          password: form.password,
          shared: form.shared,
        });
        await queryClient.invalidateQueries({ queryKey: registriesKey });
        guard.release();
        void navigate(`/settings/registries/${created.id}`, { replace: true });
        return;
      }
      const patch: RegistryPatch = {};
      if (form.name.trim() !== registry.name) patch.name = form.name.trim();
      if (form.shared !== registry.shared) patch.shared = form.shared;
      if (
        form.kind === "v2" &&
        normAddress(registry.kind, form.address) !== registry.address
      )
        patch.address = form.address.trim();
      if (form.username !== registry.username) patch.username = form.username;
      if (form.password) patch.password = form.password;
      if (Object.keys(patch).length > 0) {
        const now = await updateRegistry(registry, patch);
        draft.saved(draft.value, fromRegistry(now));
        // A password typed while saving stays for the next save.
        setPasswordText((p) => (p === password ? "" : p));
        setPasswordFor(`${now.address}\n${now.username}`);
        queryClient.setQueryData<Registry[]>(registriesKey, (old) =>
          old?.map((r) => (r.id === now.id ? now : r)),
        );
        void queryClient.invalidateQueries({ queryKey: registriesKey });
      }
      toast("Registry saved.");
    } catch (err) {
      setError({
        message: errorMessage(err),
        field: err instanceof ApiError ? err.field : undefined,
      });
      if (changedMeanwhile(err)) await queryClient.invalidateQueries({ queryKey: registriesKey });
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!registry) return;
    setConfirmDelete(false);
    setBusy(true);
    try {
      await deleteRegistry(registry.id);
      guard.release();
      await queryClient.invalidateQueries({ queryKey: registriesKey });
      void navigate("/settings/registries");
    } catch (err) {
      setError({ message: errorMessage(err) });
      setBusy(false);
    }
  }

  // Test the saved login, or the form's values once credentials were edited.
  const testRequest = (hostId: string): RegistryTestRequest | null => {
    if (registry && !moved && !form.password)
      return { hostId, id: registry.id };
    if (
      !form.username ||
      !form.password ||
      (form.kind === "v2" && !form.address.trim())
    )
      return null;
    return {
      hostId,
      kind: form.kind,
      address: form.kind === "v2" ? form.address.trim() : undefined,
      username: form.username,
      password: form.password,
    };
  };

  const fieldError = (f: string) => (error?.field === f ? error.message : null);
  // Field errors for these show at the field; any other error in a banner.
  const shownFields = [
    "name",
    "username",
    "password",
    ...(form.kind === "v2" ? ["address"] : []),
  ];
  // Why Save is disabled, once the admin started typing.
  const touched = registry
    ? draft.dirty || password !== ""
    : form.username !== "";

  return (
    <div className="space-y-6">
      {guard.dialog}
      <form noValidate onSubmit={submit}>
        <FormSection
          title={registry ? "Login" : "New login"}
          description="The address, the account and who may use it."
          foot={
            <PanelFoot show={!registry || touched || busy} note={clientError && touched && clientError.message !== REAUTH ? clientError.message : registry ? undefined : null}>
              {registry && (
                <Button
                  disabled={busy}
                  onClick={() => {
                    draft.reset();
                    setPasswordText("");
                    setError(null);
                  }}
                >
                  Discard
                </Button>
              )}
              <Button type="submit" variant="primary" disabled={busy || !!clientError || conflicts.length > 0}>
                {busy ? "Saving…" : registry ? "Save" : "Add registry"}
              </Button>
            </PanelFoot>
          }
        >
          <div className="grid items-start gap-4 sm:grid-cols-2">
            {!registry && (
              <label className="block space-y-1 sm:col-span-2 sm:w-[calc(50%-0.5rem)]">
                <span className="block text-sm font-medium">Kind</span>
                <select
                  className={`${inputClass} w-full`}
                  value={form.kind}
                  onChange={(e) => changeKind(e.target.value as RegistryKind)}
                >
                  {REGISTRY_KINDS.map((k) => (
                    <option key={k.kind} value={k.kind}>
                      {k.label}
                    </option>
                  ))}
                </select>
              </label>
            )}
            {form.kind === "v2" ? (
              <Field
                label="Address"
                value={form.address}
                onChange={(v) => set({ address: v })}
                mono
                hint="host or host:port, e.g. registry.example.com:5000 (https:// is optional)."
                error={fieldError("address")}
              />
            ) : (
              <div className="space-y-1">
                <p className="text-sm font-medium">Address</p>
                <p className="control flex items-center rounded-md border border-line bg-surface-2">
                  <code className="font-mono text-code">{fixed}</code>
                </p>
              </div>
            )}
            <Field
              label="Name"
              value={form.name}
              onChange={(v) => set({ name: v })}
              error={fieldError("name")}
            />
            <Field
              label="Username"
              value={form.username}
              onChange={(v) => set({ username: v })}
              autoComplete="off"
              error={fieldError("username")}
            />
            <Field
              label="Password"
              type="password"
              autoComplete="new-password"
              value={form.password}
              onChange={setPassword}
              hint={
                registry
                  ? moved
                    ? undefined
                    : "Leave empty to keep the saved password."
                  : form.kind === "ghcr"
                    ? "A personal access token with the read:packages scope."
                    : "The password or an access token."
              }
              error={
                error?.field === "password"
                  ? error.message
                  : registry && moved && !form.password
                    ? REAUTH
                    : null
              }
            />
          </div>
          <Switch
            label="Shared"
            checked={form.shared}
            onChange={(v) => set({ shared: v })}
            hint={SHARED_HINT}
          />
          {error && !shownFields.includes(error.field ?? "") && (
            <ErrorBanner>{error.message}</ErrorBanner>
          )}
          <FieldsChanged
            fields={conflicts}
            onTheirs={() => {
              draft.takeTheirs();
              if (loginMoved) setPasswordText("");
            }}
            onMine={() => {
              draft.keepMine();
              setPasswordFor(login);
            }}
          />
        </FormSection>
      </form>

      <TestSection request={testRequest} />

      {registry && (
        <ActionPanel title="Delete registry" description={`Pulls, builds and stack deploys from ${registry.address} become anonymous.`}>
          <Button variant="danger" disabled={busy} onClick={() => setConfirmDelete(true)}>
            Delete registry
          </Button>
        </ActionPanel>
      )}
      {confirmDelete && registry && (
        <ConfirmDialog
          title={`Delete ${registry.name}?`}
          confirmLabel="Delete registry"
          danger
          onConfirm={() => void remove()}
          onCancel={() => setConfirmDelete(false)}
        >
          <p>
            The saved login for {registry.address} is removed. This cannot be
            undone.
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}

/**
 * Test: the chosen host's Docker engine signs in to the registry; the
 * server never contacts the registry itself.
 */
function TestSection({
  request,
}: {
  request: (hostId: string) => RegistryTestRequest | null;
}) {
  const hosts = useHosts();
  const online = (Array.isArray(hosts.data) ? hosts.data : []).filter(
    (h) => h.status === "online",
  );
  const [hostId, setHostId] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<RegistryTestResult | null>(null);
  // The local host when it is online; any other host only when picked.
  const fallback = online.some((h) => h.id === "local") ? "local" : "";
  const chosen = online.some((h) => h.id === hostId) ? hostId : fallback;
  const req = chosen ? request(chosen) : null;

  async function run() {
    if (!req || busy) return;
    setBusy(true);
    setResult(null);
    try {
      setResult(await testRegistry(req));
    } catch (err) {
      setResult({ ok: false, message: errorMessage(err) });
    } finally {
      setBusy(false);
    }
  }

  return (
    <FormSection
      title="Test"
      description="The Docker engine of the chosen host signs in with this login."
    >
      {online.length === 0 ? (
        <p className="text-sm text-muted">
          {hosts.isPending ? "Loading hosts…" : "No host is online."}
        </p>
      ) : (
        <div className="flex items-end gap-2 sm:max-w-md">
          <label className="flex min-w-0 flex-1 flex-col gap-1">
            <span className="text-sm font-medium">Host</span>
            <select
              className={inputClass}
              value={chosen}
              onChange={(e) => setHostId(e.target.value)}
            >
              {chosen === "" && (
                <option value="" disabled>
                  Choose a host
                </option>
              )}
              {online.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </select>
          </label>
          <Button onClick={() => void run()} disabled={busy || !req}>
            {busy ? "Testing…" : "Test"}
          </Button>
        </div>
      )}
      {result && (
        <p
          role="status"
          className={`rounded-md px-3 py-2 text-sm break-words ${result.ok ? "bg-ok-bg text-ok" : "bg-bad-bg text-bad"}`}
        >
          {result.ok ? "Signed in: " : "Sign-in failed: "}
          {result.message}
        </p>
      )}
    </FormSection>
  );
}
