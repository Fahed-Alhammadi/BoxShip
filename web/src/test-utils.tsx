import type { ReactElement } from "react";
import { act, render } from "@testing-library/react";
import { focusManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { vi } from "vitest";

export function renderWithProviders(ui: ReactElement, route = "/") {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[route]}>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

/** Fetches every query on screen again, like coming back to the browser tab. */
export async function refetchAll() {
  await act(async () => {
    focusManager.setFocused(false);
    focusManager.setFocused(true);
    await new Promise((r) => setTimeout(r, 20));
  });
  focusManager.setFocused(undefined);
}

export type Handler = (url: string, init: RequestInit) => Response | Promise<Response>;

export function jsonResponse(status: number, body?: unknown): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), { status });
}

/** Stubs global fetch with a handler; returns the mock for call inspection. */
export function mockFetch(handler: Handler) {
  const fn = vi.fn((input: RequestInfo | URL, init?: RequestInit) =>
    Promise.resolve(handler(String(input), init ?? {})),
  );
  vi.stubGlobal("fetch", fn);
  return fn;
}

type CredentialCall = (options?: CredentialRequestOptions | CredentialCreationOptions) => Promise<unknown>;

/**
 * Makes the test browser one that can use passkeys: a secure context, a
 * PublicKeyCredential whose JSON helpers pass the options through, and
 * navigator.credentials with the given get/create. Undo with
 * vi.unstubAllGlobals() and unstubPasskeys().
 */
export function stubPasskeys(impl: { get?: CredentialCall; create?: CredentialCall } = {}) {
  vi.stubGlobal("isSecureContext", true);
  vi.stubGlobal("PublicKeyCredential", {
    parseRequestOptionsFromJSON: (o: unknown) => o,
    parseCreationOptionsFromJSON: (o: unknown) => o,
  });
  const none: CredentialCall = () => Promise.resolve(null);
  const credentials = { get: vi.fn(impl.get ?? none), create: vi.fn(impl.create ?? none) };
  Object.defineProperty(navigator, "credentials", { configurable: true, value: credentials });
  return credentials;
}

export function unstubPasskeys() {
  Reflect.deleteProperty(navigator, "credentials");
}

/** An EventSource stand-in: records what was opened and lets tests push messages and breaks. */
export class FakeEventSource {
  static instances: FakeEventSource[] = [];
  closed = false;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onerror: (() => void) | null = null;
  constructor(public url: string) {
    FakeEventSource.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  receive(v: unknown) {
    this.onmessage?.({ data: JSON.stringify(v) });
  }
  fail() {
    this.onerror?.();
  }
  static last(): FakeEventSource {
    return FakeEventSource.instances[FakeEventSource.instances.length - 1];
  }
}

/** Shows or hides the test's browser tab. */
export function setVisibility(state: "visible" | "hidden") {
  Object.defineProperty(document, "visibilityState", { configurable: true, value: state });
  Object.defineProperty(document, "hidden", { configurable: true, value: state === "hidden" });
  document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
}

/** What a save sent, without the values its form started from (`base`), which must come along (see saveServerSettings). */
export function sentOf(body: BodyInit | null | undefined): Record<string, unknown> {
  const { base, ...sent } = JSON.parse(String(body)) as Record<string, unknown>;
  if (typeof base !== "object" || base === null) throw new Error("the save has no base");
  return sent;
}
