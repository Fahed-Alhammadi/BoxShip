import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  AGENT_IMAGE,
  AGENT_SERVER_PLACEHOLDER,
  AGENT_TOKEN_PLACEHOLDER,
  AgentSnippet,
  agentCompose,
  agentEnv,
  serverUrlError,
} from "./AgentSnippet";

afterEach(() => vi.unstubAllGlobals());

// The repository's agent files, read with Node (Vite refuses to import
// .env files). The web tsconfig has no Node types, hence the declaration.
declare const process: {
  getBuiltinModule(id: "node:fs"): { readFileSync(path: string, encoding: "utf8"): string };
};
// Tests run in web/ (the Vite root).
const fs = process.getBuiltinModule("node:fs");
const composeFile = fs.readFileSync("../agent/docker-compose.yaml", "utf8");
const envFile = fs.readFileSync("../agent/.env.example", "utf8");

const token = "bsj_" + "A".repeat(43);

describe("agent snippet text", () => {
  it("is the repository's agent files with the values filled in", () => {
    expect(agentCompose(AGENT_IMAGE)).toBe(composeFile);
    expect(agentEnv(AGENT_SERVER_PLACEHOLDER, AGENT_TOKEN_PLACEHOLDER)).toBe(envFile);
  });

  it("mounts the stacks folder at the same path and offers BOXSHIP_STACKS_DIR", () => {
    expect(agentCompose(AGENT_IMAGE)).toContain(
      "      - /opt/boxship/stacks:/opt/boxship/stacks   # stacks; must be the same path on both sides\n",
    );
    expect(agentEnv("https://boxship.lan", token)).toMatch(/^# BOXSHIP_STACKS_DIR=\/srv\/stacks +# stacks folder/m);
    expect(agentEnv("http://10.0.0.2:8080", token)).toMatch(/^# BOXSHIP_STACKS_DIR=/m);
  });

  it("mounts the host's /proc read-only for the dashboards", () => {
    expect(agentCompose(AGENT_IMAGE)).toContain(
      "      - /proc:/host/proc:ro         # host CPU, memory and network for the dashboards\n",
    );
    expect(agentCompose(AGENT_IMAGE)).not.toMatch(/\/proc:\/host\/proc(?!:ro)/);
  });

  it("fills in the token and address", () => {
    const env = agentEnv("https://boxship.lan:8443", token);
    expect(env).toContain("BOXSHIP_SERVER_URL=https://boxship.lan:8443\n");
    expect(env).toContain(`BOXSHIP_JOIN_TOKEN=${token}\n`);
    expect(env).toMatch(/^# BOXSHIP_ALLOW_INSECURE_AGENT=true/m);
  });

  it("turns on the insecure option for an http address", () => {
    const env = agentEnv("http://192.168.1.5:8080", token);
    expect(env).toMatch(/^BOXSHIP_ALLOW_INSECURE_AGENT=true/m);
    expect(env).not.toMatch(/^# BOXSHIP_ALLOW_INSECURE_AGENT/m);
    expect(env).toMatch(/^# BOXSHIP_SERVER_CA=/m);
  });

  it("checks the server address like the agent does", () => {
    expect(serverUrlError("https://boxship.example.com")).toBeNull();
    expect(serverUrlError("http://10.0.0.2:8080/")).toBeNull();
    expect(serverUrlError("boxship.example.com")).not.toBeNull();
    expect(serverUrlError("ftp://pilot")).not.toBeNull();
    expect(serverUrlError("https://u:p@pilot")).not.toBeNull();
    expect(serverUrlError("https://pilot/sub")).not.toBeNull();
    expect(serverUrlError("https://pilot/?x=1")).not.toBeNull();
  });
});

describe("AgentSnippet", () => {
  it("shows both files and copies them", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    render(<AgentSnippet image={AGENT_IMAGE} joinToken={token} expiresAt="2026-12-01T12:00:00Z" defaultServerUrl="https://boxship.example.com" />);
    await userEvent.click(screen.getByRole("button", { name: "Copy .env" }));
    expect(writeText).toHaveBeenCalledWith(agentEnv("https://boxship.example.com", token));
    expect(await screen.findByText("Copied")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Copy docker-compose.yaml" }));
    expect(writeText).toHaveBeenLastCalledWith(agentCompose(AGENT_IMAGE));
  });

  it("warns about http and follows the edited address", async () => {
    render(<AgentSnippet image={AGENT_IMAGE} joinToken={token} expiresAt="2026-12-01T12:00:00Z" defaultServerUrl="https://boxship.example.com" />);
    expect(screen.queryByRole("note")).not.toBeInTheDocument();
    const input = screen.getByRole("textbox", { name: /Server address/ });
    await userEvent.clear(input);
    await userEvent.type(input, "http://10.0.0.2:8080/");
    expect(screen.getByRole("note")).toHaveTextContent("not encrypted");
    expect(screen.getByLabelText(".env").textContent).toBe(agentEnv("http://10.0.0.2:8080", token));
    await userEvent.clear(input);
    await userEvent.type(input, "nonsense");
    expect(screen.getByRole("alert")).toHaveTextContent("Enter the address");
  });

  it("defaults to this page's address", () => {
    render(<AgentSnippet image={AGENT_IMAGE} joinToken={token} expiresAt="2026-12-01T12:00:00Z" />);
    expect(screen.getByRole("textbox", { name: /Server address/ })).toHaveValue(window.location.origin);
  });
});
