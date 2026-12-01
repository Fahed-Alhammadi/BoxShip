import { useState } from "react";
import { ApiError } from "../../api/client";
import { createTeam, teamNameError, type Team } from "../../api/teams";
import { errorMessage, Field, FormDialog } from "./shared";

/** Add team: a name; members and hosts are chosen on the team's page. */
export function CreateTeamDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (t: Team) => void }) {
  const [name, setName] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit() {
    const trimmed = name.trim();
    const bad = teamNameError(trimmed);
    if (bad) return setError(bad);
    setBusy(true);
    setError(null);
    try {
      onCreated(await createTeam(trimmed));
    } catch (err) {
      setBusy(false);
      if (err instanceof ApiError && err.status === 409) setError(`A team named "${trimmed}" already exists.`);
      else setError(errorMessage(err, "Could not add the team."));
    }
  }

  return (
    <FormDialog title="Add team" submitLabel="Add team" busy={busy} onSubmit={() => void submit()} onClose={onClose}>
      <Field
        label="Team name"
        value={name}
        onChange={(v) => {
          setName(v);
          setError(null);
        }}
        error={error}
        hint="Members of a team may use the hosts granted to the team."
      />
    </FormDialog>
  );
}
