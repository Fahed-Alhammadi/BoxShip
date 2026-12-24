import { CircleAlert, Unplug } from "lucide-react";
import { ApiError } from "../api/client";
import { sentenceCase } from "../format";
import { useHostAway } from "./hostAway";
import { Button, ButtonLink, DetailHeader, EmptyState, panelClass } from "./ui";

/** The parts of a query that these states read. */
interface Answer {
  data: unknown;
  error: Error | null;
  isFetching: boolean;
  refetch: () => unknown;
}

/** Whether a list has nothing to show because it never came: the request failed, or its host is away. */
export function useLoadFailed(q: Pick<Answer, "data" | "error">): boolean {
  const away = useHostAway();
  return q.data === undefined && (q.error !== null || away !== "");
}

/**
 * In the place of a list or a card that never came: what failed, why, and
 * "Try again". While the host is away the banner above the page says why, so
 * this is one quiet line. `what` is the plural or the name ("containers").
 */
export function LoadFailed({ q, what }: { q: Answer; what: string }) {
  const away = useHostAway();
  if (away !== "")
    return <EmptyState icon={<Unplug />}>{away === "new" ? "Shows up once the agent connects." : "Shows up once the host is back."}</EmptyState>;
  return (
    <div role="alert">
      <EmptyState
        icon={<CircleAlert />}
        title={`Could not load the ${what}`}
        action={
          <Button disabled={q.isFetching} onClick={() => void q.refetch()}>
            Try again
          </Button>
        }
      >
        {sentence(q.error?.message ?? "")}
      </EmptyState>
    </div>
  );
}

/** A server message as a sentence: "engine unavailable" → "Engine unavailable." */
function sentence(s: string): string {
  return s && sentenceCase(s) + (/[.!?…]$/.test(s) ? "" : ".");
}

/** The engine or the server says that there is no such thing; an address that cannot be one (400) counts too. */
function isMissing(e: Error | null): boolean {
  return e instanceof ApiError && (e.status === 404 || e.status === 400);
}

/**
 * A detail page whose thing never came: the way back and one sentence. No
 * actions and no tabs. `kind` is the noun ("container"), `all` the link back.
 * Without `q` the list was read and does not have it.
 */
export function NotFound({ q, kind, back, all, as }: { q?: Answer; kind: string; back: { to: string; label: string }; all: string; as?: "h1" | "h2" }) {
  const missing = !q || isMissing(q.error);
  return (
    <section className="space-y-4">
      <DetailHeader as={as} back={back} title={sentenceCase(kind)} />
      <div className={panelClass}>
        {missing ? (
          <EmptyState action={<ButtonLink to={back.to}>{all}</ButtonLink>}>This {kind} does not exist any more.</EmptyState>
        ) : (
          <LoadFailed q={q} what={kind} />
        )}
      </div>
    </section>
  );
}
