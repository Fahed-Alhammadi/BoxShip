import { useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate, useParams } from "react-router";
import { ApiError } from "../../api/client";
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
import { ConfirmDialog } from "../../components/ConfirmDialog";
import { SettingsHeader } from "../../components/SettingsList";
import { Badge, Button, ErrorBanner, inputClass } from "../../components/ui";
import {
  errorMessage,
  Field,
  Section,
  Switch,
  useAdminId,
} from "../users/shared";
import { KindTile } from "./RegistriesPage";

const PARENT = { to: "/settings/registries", label: "Registries" };
const REAUTH = "Enter the password again to change the address or user name.";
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

interface FormState {
  name: string;
  kind: RegistryKind;
  address: string;
  username: string;
  password: string;
  shared: boolean;
}

function fromRegistry(r: Registry): FormState {
  return {
    name: r.name,
    kind: r.kind,
    address: r.address,
    username: r.username,
    password: "",
    shared: r.shared,
  };
}

const EMPTY: FormState = {
  name: "Docker Hub",
  kind: "dockerhub",
  address: "",
  username: "",
  password: "",
  shared: false,
};

/**
 * Settings → Registries → Add registry (no :registryId) or one registry:
 * edit, test on a host, delete. Administrators only.
 */
export function RegistryDetailPage() {
  const { registryId } = useParams();
  const adminId = useAdminId();
  const title = registryId ? "Registry" : "Add registry";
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
  } else if (registries.error) {
    body = <ErrorBanner>{registries.error.message}</ErrorBanner>;
  } else if (registries.isPending) {
    body = <p className="text-muted">Loading…</p>;
  } else if (!reg) {
    body = (
      <p className="text-sm text-muted">
        This registry does not exist (any more).
      </p>
    );
  } else {
    body = <RegistryForm key={`${reg.id}-${reg.updatedAt}`} registry={reg} />;
  }

  return (
    <section className="mx-auto max-w-3xl space-y-4">
      <SettingsHeader
        title={title}
        parent={PARENT}
        description={reg ? `${reg.name} · ${reg.address}` : undefined}
        badges={reg?.shared && <Badge tone="ok">Shared</Badge>}
      />
      {body}
    </section>
  );
}

function RegistryForm({ registry }: { registry?: Registry }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [form, setForm] = useState<FormState>(
    registry ? fromRegistry(registry) : EMPTY,
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{
    message: string;
    field?: string;
  } | null>(null);
  const [saved, setSaved] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const fixed = REGISTRY_KINDS.find((k) => k.kind === form.kind)?.address ?? "";
  const set = (patch: Partial<FormState>) => {
    setForm((f) => ({ ...f, ...patch }));
    setSaved(false);
  };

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
        ? { field: "username", message: "Enter the user name." }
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
    if (busy || clientError) return;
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
        await updateRegistry(registry.id, patch);
        await queryClient.invalidateQueries({ queryKey: registriesKey });
      }
      setForm((f) => ({ ...f, password: "" }));
      setSaved(true);
    } catch (err) {
      setError({
        message: errorMessage(err),
        field: err instanceof ApiError ? err.field : undefined,
      });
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
    ? JSON.stringify(form) !== JSON.stringify(fromRegistry(registry))
    : form.username !== "";

  return (
    <div className="space-y-4">
      <form noValidate onSubmit={submit} className="space-y-4">
        <Section
          title={registry ? "Login" : "New login"}
          description="The address, the account and who may use it."
        >
          {registry ? (
            <div className="flex items-center gap-3">
              <KindTile kind={registry.kind} />
              <span className="text-sm">{kindLabel(registry.kind)}</span>
            </div>
          ) : (
            <label className="block space-y-1">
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
              <p className="flex h-8 items-center rounded-md border border-line bg-surface-2 px-2.5 text-sm">
                <code className="font-mono">{fixed}</code>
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
            label="User name"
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
            onChange={(v) => set({ password: v })}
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
          <Switch
            label="Shared"
            checked={form.shared}
            onChange={(v) => set({ shared: v })}
            hint={SHARED_HINT}
          />
          {error && !shownFields.includes(error.field ?? "") && (
            <ErrorBanner>{error.message}</ErrorBanner>
          )}
          <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line pt-3">
            {saved && (
              <p role="status" className="mr-auto text-sm text-ok">
                Saved.
              </p>
            )}
            {clientError && touched && clientError.message !== REAUTH && (
              <span className="text-xs text-muted">{clientError.message}</span>
            )}
            <Button
              type="submit"
              variant="primary"
              disabled={busy || !!clientError}
            >
              {busy ? "Saving…" : registry ? "Save" : "Add registry"}
            </Button>
          </div>
        </Section>
      </form>

      <TestSection request={testRequest} />

      {registry && (
        <Section
          title="Delete"
          tone="danger"
          description={`Pulls, builds and stack deploys from ${registry.address} become anonymous.`}
        >
          <div className="flex justify-end">
            <Button
              variant="danger"
              disabled={busy}
              onClick={() => setConfirmDelete(true)}
            >
              Delete registry
            </Button>
          </div>
        </Section>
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
    <Section
      title="Test"
      description="The Docker engine of the chosen host signs in with this login."
    >
      {online.length === 0 ? (
        <p className="text-sm text-muted">
          {hosts.isPending ? "Loading hosts…" : "No host is online."}
        </p>
      ) : (
        <div className="flex flex-wrap items-end gap-2">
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
    </Section>
  );
}
