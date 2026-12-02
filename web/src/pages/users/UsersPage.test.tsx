import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { generatePassword, passwordError, usernameError } from "../../api/users";
import { jsonResponse } from "../../test-utils";
import { b3Render, b3Team, b3User, b3Writes } from "./b3Fixtures";

afterEach(() => vi.unstubAllGlobals());

const admin = b3User({ id: 1, username: "admin", isAdmin: true, twoFactorEnabled: true });
const bob = b3User({ id: 2, username: "bob", teamIds: [7], hostIds: ["aaaaaaaaaaaa"] });
const team = b3Team({ id: 7, name: "ops", memberIds: [2], hostIds: ["local"] });

describe("account rules", () => {
  it("checks usernames and passwords like the server", () => {
    expect(usernameError("bob.smith@x")).toBeNull();
    expect(usernameError("")).toMatch(/Enter/);
    expect(usernameError("-bob")).toMatch(/letters/);
    expect(usernameError("a b")).toMatch(/letters/);
    expect(usernameError("a".repeat(65))).toMatch(/letters/);
    expect(passwordError("elevenchars")).toMatch(/12/);
    expect(passwordError("twelve chars")).toBeNull();
    expect(passwordError("change-me-to-a-long-password")).toMatch(/example/);
  });

  it("generates long random passwords", () => {
    const a = generatePassword();
    expect(a).toHaveLength(20);
    expect(a).toMatch(/^[a-zA-Z2-9]+$/);
    expect(a).not.toMatch(/[lIO01]/);
    expect(generatePassword()).not.toBe(a);
  });
});

describe("UsersPage", () => {
  it("lists users with role, 2FA, teams and hosts; search filters", async () => {
    b3Render({ me: admin, users: [admin, bob], teams: [team] }, "/settings/users");
    const user = userEvent.setup();
    // Rows are table rows: the name links to the user, the badges sit in the same row.
    const adminRow = (await screen.findByText("admin")).closest("tr")!;
    expect(within(adminRow).getByText("Administrator")).toBeInTheDocument();
    expect(within(adminRow).getByText("2FA")).toBeInTheDocument();
    expect(within(adminRow).getByText("(you)")).toBeInTheDocument();
    expect(within(adminRow).getByText("Every host")).toBeInTheDocument();
    const bobRow = screen.getByText("bob").closest("tr")!;
    expect(within(bobRow).getByRole("link", { name: "bob" })).toHaveAttribute("href", "/settings/users/2");
    expect(await within(bobRow).findByText(/1 host directly · ops/)).toBeInTheDocument();

    await user.type(screen.getByRole("searchbox", { name: "Search users" }), "ops");
    expect(screen.queryByText("admin")).not.toBeInTheDocument();
    expect(screen.getByText("bob")).toBeInTheDocument();
  });

  it("shows the full name with the username and email under it; search matches them", async () => {
    const dana = b3User({ id: 3, username: "dana", firstName: "Dana", lastName: "Reyes", email: "dana@example.com" });
    const eve = b3User({ id: 4, username: "eve", email: "eve@harbor.example" });
    b3Render({ me: admin, users: [admin, bob, dana, eve], teams: [team] }, "/settings/users");
    const user = userEvent.setup();
    const danaRow = (await screen.findByRole("link", { name: "Dana Reyes" })).closest("tr")!;
    expect(within(danaRow).getByRole("link", { name: "Dana Reyes" })).toHaveAttribute("href", "/settings/users/3");
    expect(within(danaRow).getByText("dana · dana@example.com")).toBeInTheDocument();
    // Without a name the username stays the title; only the email is under it.
    const eveRow = screen.getByRole("link", { name: "eve" }).closest("tr")!;
    expect(within(eveRow).getByText("eve@harbor.example")).toBeInTheDocument();

    const search = screen.getByRole("searchbox", { name: "Search users" });
    await user.type(search, "reyes");
    expect(screen.getByRole("link", { name: "Dana Reyes" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "eve" })).not.toBeInTheDocument();
    await user.clear(search);
    await user.type(search, "harbor");
    expect(screen.getByRole("link", { name: "eve" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Dana Reyes" })).not.toBeInTheDocument();
    await user.clear(search);
    await user.type(search, "dana");
    expect(screen.getByRole("link", { name: "Dana Reyes" })).toBeInTheDocument();
  });

  it("is for administrators only", async () => {
    b3Render({ me: bob, users: [], teams: [] }, "/settings/users");
    expect(await screen.findByText("Only administrators can manage users and teams.")).toBeInTheDocument();
  });

  it("validates a new user before sending it", async () => {
    const fetchFn = b3Render({ me: admin, users: [admin], teams: [] }, "/settings/users");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add user" }));
    const dialog = screen.getByRole("dialog", { name: "Add user" });
    await user.type(within(dialog).getByLabelText("Username"), "a b");
    await user.type(within(dialog).getByLabelText("Temporary password"), "short");
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));
    expect(within(dialog).getByText(/Use 1–64 letters/)).toBeInTheDocument();
    expect(within(dialog).getByText("Use at least 12 characters.")).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([]);
  });

  it("generates a password, creates the user and opens it", async () => {
    const carol = b3User({ id: 3, username: "carol", isAdmin: true, mustChangePassword: true });
    const world = {
      me: admin,
      users: [admin],
      teams: [],
      extra: (url: string, init: RequestInit) => {
        if (url !== "/api/users" || init.method !== "POST") return undefined;
        world.users.push(carol);
        return jsonResponse(201, carol);
      },
    };
    const fetchFn = b3Render(
      world,
      "/settings/users",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add user" }));
    const dialog = screen.getByRole("dialog", { name: "Add user" });
    await user.type(within(dialog).getByLabelText("Username"), " carol ");
    await user.click(within(dialog).getByRole("button", { name: "Generate" }));
    const pw = within(dialog).getByLabelText("Temporary password") as HTMLInputElement;
    expect(pw.type).toBe("text"); // shown once, so the admin can pass it on
    expect(pw.value).toHaveLength(20);
    await user.click(within(dialog).getByRole("switch", { name: "Administrator" }));
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));

    expect(await screen.findByRole("heading", { name: "carol" })).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([["POST", "/api/users", { username: "carol", password: pw.value, isAdmin: true }]]);
  });

  it("sends the names and email of a new user, and shows the server's error on the email", async () => {
    const dana = b3User({ id: 3, username: "dana", firstName: "Dana", lastName: "Reyes", email: "dana@example.com" });
    let refused = false;
    const world = {
      me: admin,
      users: [admin],
      teams: [],
      extra: (url: string, init: RequestInit) => {
        if (url !== "/api/users" || init.method !== "POST") return undefined;
        if (!refused) {
          refused = true;
          return jsonResponse(400, { error: "this email address is already used", field: "email" });
        }
        world.users.push(dana);
        return jsonResponse(201, dana);
      },
    };
    const fetchFn = b3Render(world, "/settings/users");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add user" }));
    const dialog = screen.getByRole("dialog", { name: "Add user" });
    await user.type(within(dialog).getByLabelText("Username"), "dana");
    await user.type(within(dialog).getByLabelText("First name (optional)"), " Dana");
    await user.type(within(dialog).getByLabelText("Last name (optional)"), "Reyes ");
    await user.type(within(dialog).getByLabelText("Temporary password"), "a long password 1");

    // A malformed address is caught before anything is sent.
    await user.type(within(dialog).getByLabelText("Email (optional)"), "dana");
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));
    expect(within(dialog).getByText(/Enter an email address/)).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([]);

    await user.type(within(dialog).getByLabelText("Email (optional)"), "@example.com");
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));
    expect(await within(dialog).findByText("this email address is already used")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Email (optional)")).toHaveAttribute("aria-invalid", "true");

    await user.click(within(dialog).getByRole("button", { name: "Add user" }));
    expect(await screen.findByRole("heading", { name: "Dana Reyes" })).toBeInTheDocument();
    const sent = { username: "dana", password: "a long password 1", isAdmin: false, firstName: "Dana", lastName: "Reyes", email: "dana@example.com" };
    expect(b3Writes(fetchFn)).toEqual([
      ["POST", "/api/users", sent],
      ["POST", "/api/users", sent],
    ]);
  });

  it("shows the server's conflict on the username", async () => {
    b3Render(
      {
        me: admin,
        users: [admin],
        teams: [],
        extra: (url, init) =>
          url === "/api/users" && init.method === "POST" ? jsonResponse(409, { error: "a user with that name already exists" }) : undefined,
      },
      "/settings/users",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Add user" }));
    const dialog = screen.getByRole("dialog", { name: "Add user" });
    await user.type(within(dialog).getByLabelText("Username"), "Admin");
    await user.type(within(dialog).getByLabelText("Temporary password"), "a long enough password");
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));
    expect(await within(dialog).findByText('The username "Admin" is already taken.')).toBeInTheDocument();
  });

  it("lists teams and adds one", async () => {
    const created = b3Team({ id: 9, name: "dev team" });
    const world = {
      me: admin,
      users: [admin, bob],
      teams: [team],
      extra: (url: string, init: RequestInit) => {
        if (url !== "/api/teams" || init.method !== "POST") return undefined;
        world.teams.push(created);
        return jsonResponse(201, created);
      },
    };
    const fetchFn = b3Render(
      world,
      "/settings/users?tab=teams",
    );
    const user = userEvent.setup();
    const row = (await screen.findByText("ops")).closest("tr")!;
    expect(within(row).getByText("1 member · 1 host")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Add team" }));
    const dialog = screen.getByRole("dialog", { name: "Add team" });
    await user.type(within(dialog).getByLabelText("Team name"), "bad!");
    await user.click(within(dialog).getByRole("button", { name: "Add team" }));
    expect(within(dialog).getByText(/Use 1–64 letters/)).toBeInTheDocument();
    await user.clear(within(dialog).getByLabelText("Team name"));
    await user.type(within(dialog).getByLabelText("Team name"), "dev team");
    await user.click(within(dialog).getByRole("button", { name: "Add team" }));
    expect(await screen.findByRole("heading", { name: "dev team" })).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([["POST", "/api/teams", { name: "dev team" }]]);
  });
});
