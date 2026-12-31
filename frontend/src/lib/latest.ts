// Sends one value at a time and skips the ones that were overtaken while waiting. A slider
// produces values faster than the backend takes them, and calls made side by side may
// arrive in any order, so the last value sent would not always be the last one applied.

export function latest<T>(send: (value: T) => Promise<unknown>): (value: T) => Promise<void> {
  let busy = false;
  let waiting: { value: T } | undefined;
  return async (value) => {
    waiting = { value };
    if (busy) return;
    busy = true;
    try {
      while (waiting) {
        const next: { value: T } = waiting;
        waiting = undefined;
        try {
          await send(next.value);
        } catch (error) {
          // A newer value is still worth sending; only the last failure is told.
          if (!waiting) throw error;
        }
      }
    } finally {
      busy = false;
    }
  };
}
