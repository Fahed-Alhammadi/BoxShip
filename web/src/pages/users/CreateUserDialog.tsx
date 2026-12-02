import { useState } from "react";
import { ApiError } from "../../api/client";
import { emailError, nameError } from "../../api/types";
import { createUser, generatePassword, passwordError, usernameError, type AdminUser } from "../../api/users";
import { Button } from "../../components/ui";
import { errorMessage, Field, FormDialog, Switch } from "./shared";

/**
 * Add user: username, optional names and email address, a temporary
 * password (typed or generated and shown here once) and the administrator
 * switch. The new user must change the
 * password at first sign-in.
 */
const FIELD_KEYS = ["username", "password", "firstName", "lastName", "email"] as const;
type FieldKey = (typeof FIELD_KEYS)[number];
type ErrorKey = FieldKey | "form";

function isFieldKey(field: string | undefined): field is FieldKey {
  return (FIELD_KEYS as readonly string[]).includes(field ?? "");
}

export function CreateUserDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (u: AdminUser) => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [shown, setShown] = useState(false);
  const [isAdmin, setIsAdmin] = useState(false);
  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const [email, setEmail] = useState("");
  const [errors, setErrors] = useState<Partial<Record<ErrorKey, string | null>>>({});
  const [busy, setBusy] = useState(false);
  const clear = (k: ErrorKey) => setErrors((e) => ({ ...e, [k]: null }));

  async function submit() {
    const name = username.trim();
    const next = {
      username: usernameError(name),
      password: passwordError(password),
      firstName: nameError(firstName),
      lastName: nameError(lastName),
      email: emailError(email),
    };
    if (Object.values(next).some(Boolean)) return setErrors(next);
    setErrors({});
    setBusy(true);
    try {
      // The optional details are sent only when filled in.
      const details = Object.fromEntries(
        Object.entries({ firstName: firstName.trim(), lastName: lastName.trim(), email: email.trim() }).filter(([, v]) => v),
      );
      const u = await createUser({ username: name, password, isAdmin, ...details });
      onCreated(u);
    } catch (err) {
      setBusy(false);
      if (err instanceof ApiError && isFieldKey(err.field)) setErrors({ [err.field]: err.message });
      else if (err instanceof ApiError && err.status === 409) setErrors({ username: `The username "${name}" is already taken.` });
      else setErrors({ form: errorMessage(err, "Could not add the user.") });
    }
  }

  return (
    <FormDialog title="Add user" submitLabel="Add user" busy={busy} onSubmit={() => void submit()} onClose={onClose}>
      <Field
        label="Username"
        value={username}
        onChange={(v) => {
          setUsername(v);
          setErrors((e) => ({ ...e, username: null }));
        }}
        error={errors.username}
        autoComplete="off"
      />
      <div className="grid gap-3 sm:grid-cols-2">
        <Field
          label="First name (optional)"
          value={firstName}
          onChange={(v) => {
            setFirstName(v);
            clear("firstName");
          }}
          error={errors.firstName}
        />
        <Field
          label="Last name (optional)"
          value={lastName}
          onChange={(v) => {
            setLastName(v);
            clear("lastName");
          }}
          error={errors.lastName}
        />
      </div>
      <Field
        label="Email (optional)"
        type="email"
        value={email}
        onChange={(v) => {
          setEmail(v);
          clear("email");
        }}
        error={errors.email}
        hint="For the welcome email, reset links and, for administrators, notifications."
      />
      <Field
        label="Temporary password"
        type={shown ? "text" : "password"}
        autoComplete="new-password"
        mono={shown}
        value={password}
        onChange={(v) => {
          setPassword(v);
          setErrors((e) => ({ ...e, password: null }));
        }}
        error={errors.password}
        hint="At least 12 characters. Give it to the user yourself: they must choose their own at first sign-in. It is not shown again."
        trailing={
          <Button
            onClick={() => {
              setPassword(generatePassword());
              setShown(true);
              setErrors((e) => ({ ...e, password: null }));
            }}
          >
            Generate
          </Button>
        }
      />
      <Switch
        label="Administrator"
        checked={isAdmin}
        onChange={setIsAdmin}
        hint="Administrators can use every host and manage users, teams and server settings."
      />
      {errors.form && (
        <p role="alert" className="text-sm text-bad">
          {errors.form}
        </p>
      )}
    </FormDialog>
  );
}
