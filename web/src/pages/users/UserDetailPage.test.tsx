import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { SELF_HOST_WARNING } from "../../components/HostPicker";
import { jsonResponse } from "../../test-utils";
import { b3Render, b3Team, b3User, b3Writes } from "./b3Fixtures";
import { STALE_LIST_MESSAGE } from "./shared";

afterEach(() => vi.unstubAllGlobals());

const admin = b3User({ id: 1, username: "admin", isAdmin: true });
const admin2 = b3User({ id: 3, username: "dana", isAdmin: true });
const bob = b3User({ id: 2, username: "bob", twoFactorEnabled: true, teamIds: [7], hostIds: ["aaaaaaaaaaaa"] });
const team = b3Team({ id: 7, name: "ops", memberIds: [2], hostIds: ["local"] });

describe("UserDetailPage", () => {
  it("disables the role switch and delete for yourself", async () => {
    b3Render({ me: admin, users: [admin, admin2, bob], teams: [] }, "/settings/users/1");
    const role = await screen.findByRole("switch", { name: "Administrator" });
    expect(role).toBeChecked();
    expect(role).toBeDisabled();
    expect(role).toHaveAccessibleDescription("You cannot change your own role. Ask another administrator.");
    expect(screen.getByRole("button", { name: "Delete user" })).toBeDisabled();
    expect(screen.getByText("Delete your own account from Account settings.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Set new password" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Account" })).toHaveAttribute("href", "/settings/account");
  });

  it("disables demoting and deleting the last administrator", async () => {
    const solo = b3User({ id: 3, username: "dana", isAdmin: true });
    // The signed-in admin is (oddly) not in the list: only dana is an admin there.
    b3Render({ me: admin, users: [solo, bob], teams: [] }, "/settings/users/3");
    const role = await screen.findByRole("switch", { name: "Administrator" });
    expect(role).toBeDisabled();
    expect(role).toHaveAccessibleDescription("BoxShip needs at least one administrator.");
    expect(screen.getByRole("button", { name: "Delete user" })).toBeDisabled();
  });

  it("changes the role, naming the user it means, and shows the server's 409 message", async () => {
    let answer = jsonResponse(200, { ...admin2, isAdmin: false });
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin, admin2],
        teams: [],
        extra: (path, init) => (path === "/api/users/3" && init.method === "PATCH" ? answer : undefined),
      },
      "/settings/users/3",
    );
    const user = userEvent.setup();
    const role = await screen.findByRole("switch", { name: "Administrator" });
    expect(role).toBeEnabled();
    await user.click(role);
    expect(await screen.findByRole("status")).toHaveTextContent("No longer an administrator.");
    expect(b3Writes(fetchFn)).toEqual([["PATCH", "/api/users/3?expectUsername=dana", { isAdmin: false }]]);

    answer = jsonResponse(409, { error: "BoxShip needs at least one administrator" });
    await user.click(role);
    expect(await screen.findByRole("alert")).toHaveTextContent("BoxShip needs at least one administrator");
  });

  it("edits the names and email, naming the user it means, with the server's field error", async () => {
    const dana = b3User({ id: 3, username: "dana", firstName: "Dana", email: "dana@example.com" });
    let answer = jsonResponse(400, { error: "this email address is already used", field: "email" });
    const world = {
      me: admin,
      users: [admin, dana],
      teams: [],
      extra: (path: string, init: RequestInit) => (path === "/api/users/3" && init.method === "PATCH" ? answer : undefined),
    };
    const fetchFn = b3Render(world, "/settings/users/3");
    const user = userEvent.setup();
    // The title is the full name, with the username under it.
    expect(await screen.findByRole("heading", { name: "Dana" })).toBeInTheDocument();
    const save = screen.getByRole("button", { name: "Save profile" });
    expect(save).toBeDisabled();
    expect(screen.getByLabelText("First name")).toHaveValue("Dana");
    await user.type(screen.getByLabelText("Last name"), "Reyes");
    const email = screen.getByLabelText("Email");
    await user.clear(email);
    await user.type(email, "d.reyes@example.com");
    await user.click(save);
    expect(await screen.findByText("this email address is already used")).toBeInTheDocument();
    expect(email).toHaveAttribute("aria-invalid", "true");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument(); // shown under the field only

    const saved = { ...dana, lastName: "Reyes", email: "d.reyes@example.com" };
    answer = jsonResponse(200, saved);
    world.users = [admin, saved];
    await user.click(save);
    expect(await screen.findByRole("status")).toHaveTextContent("Profile saved.");
    expect(await screen.findByRole("heading", { name: "Dana Reyes" })).toBeInTheDocument();
    const sent = { firstName: "Dana", lastName: "Reyes", email: "d.reyes@example.com" };
    expect(b3Writes(fetchFn)).toEqual([
      ["PATCH", "/api/users/3?expectUsername=dana", sent],
      ["PATCH", "/api/users/3?expectUsername=dana", sent],
    ]);
  });

  it("hides the host picker for administrators", async () => {
    b3Render({ me: admin, users: [admin, admin2], teams: [] }, "/settings/users/3");
    expect(await screen.findByText("Administrators can use every host.")).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: /Hosts dana may use/ })).not.toBeInTheDocument();
  });

  it("grants hosts with the version it read, the self-host warning and team access", async () => {
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin, bob],
        teams: [team],
        extra: (path, init) =>
          path === "/api/users/2/hosts" && init.method === "PUT" ? jsonResponse(200, { ...bob, hostIds: ["local", "aaaaaaaaaaaa"] }) : undefined,
      },
      "/settings/users/2",
    );
    const user = userEvent.setup();
    const picker = await screen.findByRole("group", { name: "Hosts bob may use" });
    const local = await within(picker).findByRole("checkbox", { name: /local/ });
    expect(within(picker).getByRole("checkbox", { name: "nas" })).toBeChecked();
    expect(within(picker).getAllByText(SELF_HOST_WARNING)).toHaveLength(2); // local and same-box
    expect(screen.getByText(/Also through teams: ops \(local\)/)).toBeInTheDocument();
    const save = screen.getByRole("button", { name: "Save hosts" });
    expect(save).toBeDisabled();
    await user.click(local);
    await user.click(save);
    expect(await screen.findByRole("status")).toHaveTextContent("Host access saved.");
    expect(b3Writes(fetchFn)).toEqual([
      ["PUT", "/api/users/2/hosts?expectUsername=bob", { hostIds: ["aaaaaaaaaaaa", "local"], version: "hv-aaaaaaaaaaaa" }],
    ]);
  });

  it("on a stale host list: reloads, keeps the pending edit and saves against the new version", async () => {
    const world = {
      me: admin,
      users: [admin, bob],
      teams: [] as ReturnType<typeof b3Team>[],
      extra: (path: string, init: RequestInit) => {
        if (path !== "/api/users/2/hosts" || init.method !== "PUT") return undefined;
        const body = JSON.parse(String(init.body)) as { hostIds: string[]; version: string };
        if (body.version !== world.users[1].hostsVersion) return jsonResponse(409, { error: "changed by someone else; reload" });
        return jsonResponse(200, { ...world.users[1], hostIds: body.hostIds });
      },
    };
    const fetchFn = b3Render(world, "/settings/users/2");
    const user = userEvent.setup();
    const picker = await screen.findByRole("group", { name: "Hosts bob may use" });
    await user.click(await within(picker).findByRole("checkbox", { name: /local/ }));
    // Meanwhile another admin revoked "nas".
    world.users[1] = b3User({ id: 2, username: "bob", teamIds: [7], hostIds: [] });
    await user.click(screen.getByRole("button", { name: "Save hosts" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(STALE_LIST_MESSAGE);
    // Reloaded: nas is gone, the pending "local" is still ticked.
    await vi.waitFor(() => expect(within(picker).getByRole("checkbox", { name: "nas" })).not.toBeChecked());
    expect(within(picker).getByRole("checkbox", { name: /local/ })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Save hosts" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Host access saved.");
    expect(b3Writes(fetchFn).map(([, , body]) => body)).toEqual([
      { hostIds: ["aaaaaaaaaaaa", "local"], version: "hv-aaaaaaaaaaaa" },
      { hostIds: ["local"], version: "hv-" },
    ]);
  });

  it("toggles team membership one member at a time", async () => {
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin, bob],
        teams: [team],
        extra: (path, init) =>
          path === "/api/teams/7/members/2" && init.method === "DELETE" ? jsonResponse(200, { ...team, memberIds: [] }) : undefined,
      },
      "/settings/users/2",
    );
    const user = userEvent.setup();
    const box = await screen.findByRole("checkbox", { name: /ops/ });
    expect(box).toBeChecked();
    await user.click(box);
    expect(await screen.findByRole("status")).toHaveTextContent("Removed from ops.");
    expect(b3Writes(fetchFn)).toEqual([["DELETE", "/api/teams/7/members/2?expectName=ops&expectUsername=bob", undefined]]);
  });

  it("sets a new password and turns off two-factor", async () => {
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin, bob],
        teams: [],
        extra: (path, init) => {
          if (path === "/api/users/2/password" && init.method === "POST") return new Response(null, { status: 204 });
          if (path === "/api/users/2/two-factor" && init.method === "DELETE") return new Response(null, { status: 204 });
          return undefined;
        },
      },
      "/settings/users/2",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Set new password" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("New password"), "short");
    await user.click(within(dialog).getByRole("button", { name: "Set password" }));
    expect(within(dialog).getByText("Use at least 12 characters.")).toBeInTheDocument();
    await user.clear(within(dialog).getByLabelText("New password"));
    await user.type(within(dialog).getByLabelText("New password"), "a fresh long password");
    await user.click(within(dialog).getByRole("button", { name: "Set password" }));
    expect(await screen.findByRole("status")).toHaveTextContent("bob must change it at the next sign-in");

    await user.click(screen.getByRole("button", { name: "Turn off two-factor" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Turn off" }));
    expect(await screen.findByText("Two-factor sign-in turned off.")).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([
      ["POST", "/api/users/2/password?expectUsername=bob", { password: "a fresh long password" }],
      ["DELETE", "/api/users/2/two-factor?expectUsername=bob", undefined],
    ]);
  });

  it("deletes only after the name is typed, and shows a refusal", async () => {
    let answer = jsonResponse(409, { error: "BoxShip needs at least one administrator" });
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin, bob],
        teams: [],
        extra: (path, init) => (path === "/api/users/2" && init.method === "DELETE" ? answer : undefined),
      },
      "/settings/users/2",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Delete user" }));
    const dialog = screen.getByRole("dialog", { name: "Delete bob?" });
    const confirm = within(dialog).getByRole("button", { name: "Delete user" });
    expect(confirm).toBeDisabled();
    await user.type(within(dialog).getByLabelText('Type "bob" to confirm'), "Bob");
    expect(confirm).toBeDisabled();
    await user.clear(within(dialog).getByLabelText('Type "bob" to confirm'));
    await user.type(within(dialog).getByLabelText('Type "bob" to confirm'), "bob");
    expect(confirm).toBeEnabled();
    await user.click(confirm);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("BoxShip needs at least one administrator");

    answer = new Response(null, { status: 204 });
    await user.click(confirm);
    expect(await screen.findByRole("heading", { name: "Users and teams" })).toBeInTheDocument();
    const deletes = b3Writes(fetchFn).filter(([m]) => m === "DELETE");
    expect(deletes).toHaveLength(2);
    expect(deletes[1][1]).toBe("/api/users/2?expectUsername=bob");
  });

  it("says when the user does not exist", async () => {
    b3Render({ me: admin, users: [admin], teams: [] }, "/settings/users/42");
    expect(await screen.findByText("This user does not exist (any more).")).toBeInTheDocument();
  });

  it("shows the passkey count and removes the passkeys after a confirmation", async () => {
    const eve = b3User({ id: 4, username: "eve", passkeys: 2 });
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin, eve],
        teams: [],
        extra: (path, init) =>
          path === "/api/users/4/passkeys" && init.method === "DELETE" ? new Response(null, { status: 204 }) : undefined,
      },
      "/settings/users/4",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Remove passkeys" }));
    expect(screen.getByText("2 passkeys")).toBeInTheDocument();
    const dialog = screen.getByRole("dialog", { name: "Remove the passkeys of eve?" });
    expect(dialog).toHaveTextContent("signs them out everywhere");
    expect(b3Writes(fetchFn)).toEqual([]);
    await user.click(within(dialog).getByRole("button", { name: "Remove passkeys" }));
    expect(await screen.findByText("Passkeys removed.")).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([["DELETE", "/api/users/4/passkeys?expectUsername=eve", undefined]]);
  });

  it("offers no passkey removal for a user without passkeys", async () => {
    b3Render({ me: admin, users: [admin, bob], teams: [] }, "/settings/users/2");
    expect(await screen.findByRole("button", { name: "Set new password" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove passkeys" })).not.toBeInTheDocument();
    expect(screen.getByText("None")).toBeInTheDocument();
  });

  it("offers no passkey removal on your own page", async () => {
    const me = b3User({ id: 1, username: "admin", isAdmin: true, passkeys: 3 });
    b3Render({ me, users: [me, admin2], teams: [] }, "/settings/users/1");
    expect(await screen.findByText("3 passkeys")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Remove passkeys" })).not.toBeInTheDocument();
  });
});
