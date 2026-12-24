/** Wait before trying a cut stream again: 1, 2, 4 … up to 30 seconds. `attempt` starts at 0. */
export function retryDelay(attempt: number): number {
  return Math.min(30_000, 1000 * 2 ** Math.min(attempt, 10));
}

/** The close code of a stream that ended by itself (the container stopped). */
export const WS_NORMAL = 1000;

/** The close code the server uses when the session or the access to the host ended: trying again cannot help. */
export const WS_ACCESS_ENDED = 1008;
