import type { ReactElement } from "react";
import { render } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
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
