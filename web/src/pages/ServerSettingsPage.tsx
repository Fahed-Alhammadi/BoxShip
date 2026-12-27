import { useId, useState, type FormEvent } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ApiError, changedMeanwhile } from "../api/client";
import {
  deleteMetricsHistory,
  saveServerSettings,
  serverSettingsKey,
  useServerSettings,
  type ServerSettingsResponse,
} from "../api/settings";
import { useAuth } from "../auth/context";
import { FieldsChanged } from "../components/ChangedMeanwhile";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { SettingRow, SettingsGroup, SettingsHeader, settingsPage, SettingsState } from "../components/SettingsList";
import { Button, ErrorBanner, inputClass, SaveBar } from "../components/ui";
import { pick, useFormDraft } from "../components/useFormDraft";
import { useUnsavedGuard } from "../components/useUnsavedGuard";
import { toast } from "../toast";
import { type Form, type FieldDef, groups, templateCacheField, metricsFields, imageUpdateFields, keepRollbackField, KEEP_ROLLBACK_DEFAULT_DAYS, selfUpdateFields, HUB_ENGINE_COST, sizeEstimate, toForm, toSettings, fieldLabel, check } from "./serverSettingsForm";
import { NumberField, SwitchField } from "./ServerSettingsFields";

function SettingsForm({ data }: { data: ServerSettingsResponse }) {
  const queryClient = useQueryClient();
  // Only what this admin changes, over the server's current values: a refetch
  // shows through, and a save never puts back what someone else changed.
  const draft = useFormDraft<Form>(toForm(data.values));
  const form = draft.value;
  const guard = useUnsavedGuard(draft.dirty, "the server settings");
  const [fieldError, setFieldError] = useState<{ field: string; message: string } | null>(null);
  const levelId = useId();
  const urlId = useId();
  const keepPrevious = form.updatesKeepRollbackDays.trim() !== "0";
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleted, setDeleted] = useState(false);

  const mutation = useMutation({
    mutationFn: (sent: { form: Form; changed: (keyof Form)[] }) => saveServerSettings(pick(toSettings(sent.form), sent.changed), data.values),
    onSuccess: (res, sent) => {
      queryClient.setQueryData(serverSettingsKey, res);
      draft.saved(sent.form, toForm(res.values));
      toast("Settings saved.");
    },
    onError: (err) => {
      if (err instanceof ApiError && err.field) setFieldError({ field: err.field, message: err.message });
      // The new values then show with a choice (FieldsChanged).
      if (changedMeanwhile(err)) void queryClient.invalidateQueries({ queryKey: serverSettingsKey });
    },
  });

  const deleteHistory = useMutation({
    mutationFn: deleteMetricsHistory,
    onSuccess: () => {
      setDeleted(true);
      void queryClient.invalidateQueries({ queryKey: ["metrics"] });
    },
  });

  const set = (k: keyof Form, v: string | boolean) => {
    draft.set({ [k]: v });
    setFieldError(null);
  };

  function submit(e: FormEvent) {
    e.preventDefault();
    if (!draft.dirty || draft.conflicts.length > 0 || mutation.isPending) return;
    const bad = check(form, data);
    if (bad) {
      setFieldError({ field: bad[0], message: bad[1] });
      return;
    }
    mutation.mutate({ form, changed: draft.changed });
  }

  // While the own save runs, its values may arrive through a refetch first.
  const conflicts = mutation.isPending ? [] : draft.conflicts;
  const errorFor = (k: string) => (fieldError?.field === k ? fieldError.message : undefined);
  const generalError = mutation.error && !(mutation.error instanceof ApiError && mutation.error.field) ? mutation.error.message : null;

  const num = (f: FieldDef, nested = false) => (
    <NumberField
      key={f.name}
      def={f}
      value={form[f.name]}
      bounds={f.name === "updatesKeepRollbackDays" ? [1, data.bounds[f.name][1]] : data.bounds[f.name]}
      error={errorFor(f.name)}
      nested={nested}
      onChange={(v) => set(f.name, v)}
    />
  );

  return (
    <form onSubmit={submit} className="space-y-8" noValidate>
      {generalError && <ErrorBanner>{generalError}</ErrorBanner>}
      {guard.dialog}
      {groups.map((g) => (
        <SettingsGroup key={g.title} title={g.title} description={g.description}>
          {g.fields.map((f) => num(f))}
        </SettingsGroup>
      ))}
      <SettingsGroup title="App templates" description="An extra template list and how long it is kept.">
        <SettingRow
          wide
          label="Template list address"
          htmlFor={urlId}
          hintId={`${urlId}-hint`}
          hint="A v2/v3 app-template JSON list, added to the built-in templates. Leave empty for the built-in list only."
          error={errorFor("templatesUrl")}
          control={
            <input
              id={urlId}
              type="url"
              inputMode="url"
              placeholder="https://example.com/templates.json"
              className={`${inputClass} w-full font-mono text-code`}
              value={form.templatesUrl}
              aria-invalid={errorFor("templatesUrl") ? true : undefined}
              aria-describedby={`${urlId}-hint`}
              onChange={(e) => set("templatesUrl", e.target.value)}
            />
          }
        />
        {num(templateCacheField)}
        <SwitchField
          label="Allow template and Git addresses on private networks"
          hint="For a template list or Git server on your own network (10.x, 172.16–31.x, 192.168.x). Local and link-local addresses stay blocked."
          checked={form.fetchPrivateNetworks}
          onChange={(on) => set("fetchPrivateNetworks", on)}
        />
      </SettingsGroup>
      <SettingsGroup title="Metrics" description="History for the host and container dashboards.">
        <SwitchField
          label="Keep metrics history"
          hint="Stores host and container CPU, memory, network and disk use for the dashboards. Live views work either way."
          checked={form.metricsEnabled}
          onChange={(on) => set("metricsEnabled", on)}
        />
        {metricsFields.map((f) => num(f))}
        <SettingRow
          label="Stored history"
          hint={sizeEstimate(form) ?? "Stored metrics of every host and container."}
          control={
            <div className="flex flex-wrap items-center gap-2">
              {deleted && (
                <span role="status" className="text-sm text-ok">
                  History deleted.
                </span>
              )}
              <Button
                variant="danger"
                disabled={deleteHistory.isPending}
                onClick={() => {
                  setDeleted(false);
                  setConfirmDelete(true);
                }}
              >
                Delete history
              </Button>
            </div>
          }
        >
          {deleteHistory.error && <ErrorBanner>{deleteHistory.error.message}</ErrorBanner>}
        </SettingRow>
        {confirmDelete && (
          <ConfirmDialog
            title="Delete all metrics history?"
            confirmLabel="Delete history"
            danger
            onCancel={() => setConfirmDelete(false)}
            onConfirm={() => {
              setConfirmDelete(false);
              deleteHistory.mutate();
            }}
          >
            Stored metrics of every host and container are removed. New samples start with the next interval.
          </ConfirmDialog>
        )}
      </SettingsGroup>
      <SettingsGroup title="Image updates" description="How container images are checked for newer versions and updated.">
        <SwitchField
          label="Check for newer images"
          hint="Compares each running container's image with its registry. Containers and stacks set to Automatic on a host's Updates page are updated right after a check; everything else waits for a click."
          checked={form.updatesCheckEnabled}
          onChange={(on) => set("updatesCheckEnabled", on)}
        />
        {imageUpdateFields.map((f) => num(f))}
        <SwitchField
          label="Keep the previous version after an update"
          hint={
            keepPrevious
              ? "The old image stays on the host so you can roll back with one click."
              : "The old image is deleted right after a successful update. Rolling back later is not possible."
          }
          checked={keepPrevious}
          onChange={(on) => set("updatesKeepRollbackDays", on ? KEEP_ROLLBACK_DEFAULT_DAYS : "0")}
        />
        {keepPrevious && num(keepRollbackField, true)}
        <SwitchField
          label="Ask Docker Hub through each host's engine"
          hint="By default the server asks Docker Hub itself with requests that do not count as pulls."
          checked={form.updatesHubThroughEngine}
          onChange={(on) => set("updatesHubThroughEngine", on)}
        >
          {form.updatesHubThroughEngine && (
            <p role="note" className="mt-2 rounded-md bg-warn-bg px-3 py-2 text-xs text-warn">
              {HUB_ENGINE_COST}
            </p>
          )}
        </SwitchField>
      </SettingsGroup>
      <SettingsGroup title="BoxShip updates" description="New versions of this server and its agents.">
        <SwitchField
          label="Download new versions in the background"
          hint="Nothing changes until you choose Update in Settings → Maintenance."
          checked={form.selfUpdateDownload}
          onChange={(on) => set("selfUpdateDownload", on)}
        />
        {selfUpdateFields.map((f) => num(f))}
      </SettingsGroup>
      <SettingsGroup title="Logging" description="How much the server writes to its log.">
        <SettingRow
          label="Log level"
          htmlFor={levelId}
          hint="Changes the server log output immediately."
          error={errorFor("logLevel")}
          control={
            <select
              id={levelId}
              className={`${inputClass} w-40 cursor-pointer`}
              value={form.logLevel}
              onChange={(e) => set("logLevel", e.target.value)}
            >
              {data.logLevels.map((l) => (
                <option key={l} value={l}>
                  {l}
                </option>
              ))}
            </select>
          }
        />
      </SettingsGroup>
      <Button
        onClick={() => {
          draft.set(toForm(data.defaults));
          setFieldError(null);
        }}
      >
        Reset to defaults
      </Button>
      <SaveBar show={draft.dirty || mutation.isPending} note={conflicts.length > 0 ? "" : undefined}>
        {conflicts.length > 0 && (
          <div className="order-first w-full">
            <FieldsChanged fields={conflicts.map(fieldLabel)} onTheirs={draft.takeTheirs} onMine={draft.keepMine} />
          </div>
        )}
        <Button
          disabled={mutation.isPending}
          onClick={() => {
            draft.reset();
            setFieldError(null);
          }}
        >
          Discard
        </Button>
        <Button type="submit" variant="primary" disabled={!draft.dirty || conflicts.length > 0 || mutation.isPending}>
          {mutation.isPending ? "Saving…" : "Save"}
        </Button>
      </SaveBar>
    </form>
  );
}

export function ServerSettingsPage() {
  const { state } = useAuth();
  const isAdmin = state.status === "authenticated" && state.user.isAdmin;
  const q = useServerSettings(isAdmin);

  return (
    <section className={settingsPage.wide}>
      <SettingsHeader
        title="Server"
        description="Applied right away, without a restart."
      />
      {!isAdmin ? (
        <p className="text-sm text-muted">Only administrators can change server settings.</p>
      ) : (
        <div className="space-y-4">
          <SettingsState query={q} rows={10} />
          {q.data && <SettingsForm data={q.data} />}
        </div>
      )}
    </section>
  );
}
