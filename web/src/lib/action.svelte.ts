import { ApiError } from "./api";

// The user-facing text for a failed request: the server's message for an
// ApiError, the stringified value for anything else.
export function errMessage(e: unknown): string {
  return e instanceof ApiError ? e.message : String(e);
}

type RunOpts = {
  // Clear `msg` this many ms after the action settles (success or failure).
  clearMs?: number;
  // Drive a busy flag other than this.busy — for sections where several
  // buttons share one msg/err line but each shows its own spinner.
  busy?: (on: boolean) => void;
};

// Busy/msg/err state for one settings card, plus the try/catch/finally that
// every save button wraps around its request.
export class Action {
  busy = $state(false);
  msg = $state("");
  err = $state("");

  async run(fn: () => Promise<unknown>, opts: RunOpts = {}): Promise<void> {
    const setBusy = opts.busy ?? ((on: boolean) => (this.busy = on));
    setBusy(true);
    this.msg = "";
    this.err = "";
    try {
      await fn();
    } catch (e) {
      this.err = errMessage(e);
    } finally {
      setBusy(false);
      if (opts.clearMs) setTimeout(() => (this.msg = ""), opts.clearMs);
    }
  }

  // For loaders: clear the error, run, and report a failure. Never busy.
  async attempt(fn: () => Promise<unknown>): Promise<void> {
    this.err = "";
    try {
      await fn();
    } catch (e) {
      this.err = errMessage(e);
    }
  }
}
