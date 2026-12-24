import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { mockFetch } from "../test-utils";
import { RecentLogs } from "./RecentLogs";

afterEach(() => vi.unstubAllGlobals());

it("reads the last lines once more when the container stops", async () => {
  let text = "listening\n";
  const fetchFn = mockFetch(() => new Response(text));
  const client = new QueryClient();
  const card = (running: boolean) => (
    <QueryClientProvider client={client}>
      <RecentLogs hostId="local" id="abc" running={running} onOpen={() => {}} />
    </QueryClientProvider>
  );
  const { rerender } = render(card(true));
  expect(await screen.findByText("listening")).toBeInTheDocument();
  text = "listening\nFATAL: last words\n";
  rerender(card(false));
  expect(await screen.findByText(/last words/)).toBeInTheDocument();
  expect(fetchFn).toHaveBeenCalledTimes(2);
});
