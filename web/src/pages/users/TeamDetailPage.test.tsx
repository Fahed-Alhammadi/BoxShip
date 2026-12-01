import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { SELF_HOST_WARNING } from "../../components/HostPicker";
import { jsonResponse } from "../../test-utils";
import { b3Render, b3Team, b3User, b3Writes } from "./b3Fixtures";
import { STALE_LIST_MESSAGE } from "./shared";

afterEach(() => vi.unstubAllGlobals());

const admin = b3User({ id: 1, username: "admin", isAdmin: true });
const bob = b3User({ id: 2, username: "bob" });
const team = b3Team({ id: 7, name: "ops", memberIds: [2] });

/** A fake teams endpoint that checks versions like the server. */
function versionedWorld() {
  const world = {
    me: admin,
    users: [admin, bob],
    teams: [team],
    extra: (path: string, init: RequestInit) => {
      if (init.method !== "PUT") return undefined;
      const body = JSON.parse(String(init.body)) as { userIds?: number[]; hostIds?: string[]; version: string };
      const cur = world.teams[0];
      if (path === "/api/teams/7/members") {
        if (body.version !== cur.membersVersion) return jsonResponse(409, { error: "changed by someone else; reload" });
        world.teams[0] = b3Team({ ...cur, memberIds: [...body.userIds!].sort(), membersVersion: undefined });
        return jsonResponse(200, world.teams[0]);
      }
      if (path === "/api/teams/7/hosts") {
        if (body.version !== cur.hostsVersion) return jsonResponse(409, { error: "changed by someone else; reload" });
        world.teams[0] = b3Team({ ...cur, hostIds: body.hostIds!, hostsVersion: undefined });
        return jsonResponse(200, world.teams[0]);
      }
      return undefined;
    },
  };
  return world;
}

describe("TeamDetailPage", () => {
  it("saves members and hosts with the versions it read", async () => {
    const fetchFn = b3Render(versionedWorld(), "/settings/teams/7");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { name: "ops" })).toBeInTheDocument();
    const members = await screen.findByRole("group", { name: "Members of ops" });
    expect(within(members).getByRole("checkbox", { name: /bob/ })).toBeChecked();
    expect(within(members).getByText("Administrator: every host already")).toBeInTheDocument();
    await user.click(within(members).getByRole("checkbox", { name: /admin/ }));
    await user.click(screen.getByRole("button", { name: "Save members" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Members saved.");

    const hosts = await screen.findByRole("group", { name: "Hosts of ops" });
    expect(within(hosts).getAllByText(SELF_HOST_WARNING)).toHaveLength(2);
    await user.click(await within(hosts).findByRole("checkbox", { name: "nas" }));
    await user.click(screen.getByRole("button", { name: "Save hosts" }));
    expect(await screen.findByText("Hosts saved.")).toBeInTheDocument();

    expect(b3Writes(fetchFn)).toEqual([
      ["PUT", "/api/teams/7/members?expectName=ops", { userIds: [2, 1], version: "mv-2" }],
      ["PUT", "/api/teams/7/hosts?expectName=ops", { hostIds: ["aaaaaaaaaaaa"], version: "hv-" }],
    ]);
  });

  it("never puts back a member someone else removed", async () => {
    const world = versionedWorld();
    const fetchFn = b3Render(world, "/settings/teams/7");
    const user = userEvent.setup();
    const members = await screen.findByRole("group", { name: "Members of ops" });
    // This admin adds herself; meanwhile another admin removes bob.
    await user.click(within(members).getByRole("checkbox", { name: /admin/ }));
    world.teams[0] = b3Team({ id: 7, name: "ops", memberIds: [] });
    await user.click(screen.getByRole("button", { name: "Save members" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(STALE_LIST_MESSAGE);
    // Reloaded: bob is gone, the pending "admin" is still ticked.
    await vi.waitFor(() => expect(within(members).getByRole("checkbox", { name: /bob/ })).not.toBeChecked());
    expect(within(members).getByRole("checkbox", { name: /admin/ })).toBeChecked();
    await user.click(screen.getByRole("button", { name: "Save members" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Members saved.");
    expect(b3Writes(fetchFn).map(([, , body]) => body)).toEqual([
      { userIds: [2, 1], version: "mv-2" },
      { userIds: [1], version: "mv-" },
    ]);
    expect(world.teams[0].memberIds).toEqual([1]);
  });

  it("follows a refetch instead of keeping a stale copy", async () => {
    const world = versionedWorld();
    const fetchFn = b3Render(world, "/settings/teams/7");
    const user = userEvent.setup();
    const hosts = await screen.findByRole("group", { name: "Hosts of ops" });
    await user.click(await within(hosts).findByRole("checkbox", { name: "nas" }));
    // Another admin's change arrives through a refetch (members save reloads the team).
    world.teams[0] = b3Team({ id: 7, name: "ops", memberIds: [2], hostIds: ["local"] });
    const members = screen.getByRole("group", { name: "Members of ops" });
    await user.click(within(members).getByRole("checkbox", { name: /admin/ }));
    await user.click(screen.getByRole("button", { name: "Save members" }));
    await vi.waitFor(() => expect(within(hosts).getByRole("checkbox", { name: /local/ })).toBeChecked());
    expect(within(hosts).getByRole("checkbox", { name: "nas" })).toBeChecked(); // still pending
    await user.click(screen.getByRole("button", { name: "Save hosts" }));
    expect(await screen.findByText("Hosts saved.")).toBeInTheDocument();
    expect(b3Writes(fetchFn).at(-1)![2]).toEqual({ hostIds: ["local", "aaaaaaaaaaaa"], version: "hv-local" });
  });

  it("renames with validation and shows a conflict", async () => {
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin],
        teams: [team],
        extra: (path, init) =>
          path === "/api/teams/7" && init.method === "PATCH" ? jsonResponse(409, { error: "a team with that name already exists" }) : undefined,
      },
      "/settings/teams/7",
    );
    const user = userEvent.setup();
    const input = await screen.findByLabelText("Team name");
    await user.clear(input);
    await user.type(input, "no/slash");
    await user.click(screen.getByRole("button", { name: "Rename" }));
    expect(screen.getByText(/Use 1–64 letters/)).toBeInTheDocument();
    await user.clear(input);
    await user.type(input, "dev");
    await user.click(screen.getByRole("button", { name: "Rename" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("a team with that name already exists");
    expect(b3Writes(fetchFn)).toEqual([["PATCH", "/api/teams/7?expectName=ops", { name: "dev" }]]);
  });

  it("deletes after confirming", async () => {
    const fetchFn = b3Render(
      {
        me: admin,
        users: [admin],
        teams: [team],
        extra: (path, init) => (path === "/api/teams/7" && init.method === "DELETE" ? new Response(null, { status: 204 }) : undefined),
      },
      "/settings/teams/7",
    );
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Delete team" }));
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete team" }));
    expect(await screen.findByRole("heading", { name: "Users and teams" })).toBeInTheDocument();
    expect(b3Writes(fetchFn)).toEqual([["DELETE", "/api/teams/7?expectName=ops", undefined]]);
  });

  it("is for administrators only", async () => {
    b3Render({ me: bob, users: [], teams: [] }, "/settings/teams/7");
    expect(await screen.findByText("Only administrators can manage users and teams.")).toBeInTheDocument();
  });
});
