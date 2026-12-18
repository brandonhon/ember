import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach } from "vitest";

const { api, getPasskey } = vi.hoisted(() => ({
  api: {
    login: vi.fn(),
    me: vi.fn(),
    passkeyAnyRegistered: vi.fn(),
    passkeyLoginBegin: vi.fn(),
    passkeyLoginFinish: vi.fn(),
  },
  getPasskey: vi.fn(),
}));

vi.mock("../lib/api", async () => {
  const actual = await vi.importActual<typeof import("../lib/api")>("../lib/api");
  return { ...actual, api };
});
vi.mock("../lib/passkey", () => ({
  getPasskey,
  passkeySupported: () => true,
}));

import Login from "./Login.svelte";
import { ApiError } from "../lib/api";
import { user } from "../lib/stores";

const alice = { id: 1, username: "alice", is_admin: false, settings_json: "{}", created_at: 0 };

beforeEach(() => {
  vi.clearAllMocks();
  user.set(null);
  api.login.mockResolvedValue({ data: alice });
  api.me.mockResolvedValue({ data: { user: alice, fever_api_key: "k", version: "v1" } });
  api.passkeyAnyRegistered.mockResolvedValue({ data: { any_registered: false } });
});

async function fill(r: { getByTestId: (id: string) => HTMLElement }, username: string, password: string) {
  await fireEvent.input(r.getByTestId("username"), { target: { value: username } });
  await fireEvent.input(r.getByTestId("password"), { target: { value: password } });
}

describe("Login error message", () => {
  it("shows the throttle message verbatim, without an 'ApiError:' prefix", async () => {
    api.login.mockRejectedValue(
      new ApiError(429, "too_many_attempts", "too many failed attempts, try again shortly"),
    );
    const r = render(Login);
    await fill(r, "alice", "wrong");
    await fireEvent.click(r.getByTestId("login-submit"));
    const err = await r.findByTestId("login-error");
    expect(err.textContent).toBe("too many failed attempts, try again shortly");
  });
});
