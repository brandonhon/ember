import { describe, it, expect, vi, afterEach } from "vitest";
import { Action, errMessage } from "./action.svelte";
import { ApiError } from "./api";

afterEach(() => {
  vi.useRealTimers();
});

describe("errMessage", () => {
  it("uses the server message for an ApiError", () => {
    expect(errMessage(new ApiError(400, "bad", "nope"))).toBe("nope");
  });
  it("stringifies anything else, keeping the Error prefix", () => {
    expect(errMessage(new Error("boom"))).toBe("Error: boom");
    expect(errMessage("plain")).toBe("plain");
  });
});

describe("Action.run", () => {
  it("clears stale msg/err and holds busy while the action runs", async () => {
    const a = new Action();
    a.msg = "old";
    a.err = "old";
    let busyDuring: boolean | undefined;
    await a.run(async () => {
      busyDuring = a.busy;
      expect(a.msg).toBe("");
      expect(a.err).toBe("");
      a.msg = "Saved";
    });
    expect(busyDuring).toBe(true);
    expect(a.busy).toBe(false);
    expect(a.msg).toBe("Saved");
    expect(a.err).toBe("");
  });

  it("records a failure in err and still clears busy", async () => {
    const a = new Action();
    await a.run(async () => {
      throw new ApiError(500, "x", "server down");
    });
    expect(a.err).toBe("server down");
    expect(a.busy).toBe(false);
  });

  it("clears msg after clearMs, and never without it", async () => {
    vi.useFakeTimers();
    const a = new Action();
    await a.run(async () => { a.msg = "Saved"; }, { clearMs: 3000 });
    vi.advanceTimersByTime(2999);
    expect(a.msg).toBe("Saved");
    vi.advanceTimersByTime(1);
    expect(a.msg).toBe("");

    await a.run(async () => { a.msg = "Kept"; });
    vi.advanceTimersByTime(60_000);
    expect(a.msg).toBe("Kept");
  });

  it("drives a caller-supplied busy flag instead of its own", async () => {
    const a = new Action();
    const calls: boolean[] = [];
    await a.run(async () => {
      expect(a.busy).toBe(false);
    }, { busy: (on) => calls.push(on) });
    expect(calls).toEqual([true, false]);
  });
});

describe("Action.attempt", () => {
  it("clears err, leaves msg and busy alone, and records a failure", async () => {
    const a = new Action();
    a.err = "stale";
    a.msg = "keep";
    await a.attempt(async () => {
      expect(a.err).toBe("");
      expect(a.busy).toBe(false);
    });
    expect(a.msg).toBe("keep");
    await a.attempt(async () => {
      throw new ApiError(404, "nf", "missing");
    });
    expect(a.err).toBe("missing");
  });
});
