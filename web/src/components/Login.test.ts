import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { get } from "svelte/store";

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

describe("Login — password", () => {
  it("signs in with the typed credentials and loads /api/me", async () => {
    const r = render(Login);
    await fill(r, "alice", "hunter2");
    await fireEvent.click(r.getByTestId("login-submit"));

    await vi.waitFor(() => expect(get(user)).toEqual(alice));
    expect(api.login).toHaveBeenCalledWith("alice", "hunter2");
    expect(api.me).toHaveBeenCalledTimes(1);
    expect(r.queryByTestId("login-error")).toBeNull();
  });

  it("does not call the API when a field is empty", async () => {
    const r = render(Login);
    await fill(r, "alice", "");
    await fireEvent.click(r.getByTestId("login-submit"));
    expect(api.login).not.toHaveBeenCalled();
  });

  it("shows a generic message on 401", async () => {
    api.login.mockRejectedValue(new ApiError(401, "unauthorized", "bad credentials"));
    const r = render(Login);
    await fill(r, "alice", "wrong");
    await fireEvent.click(r.getByTestId("login-submit"));

    const err = await r.findByTestId("login-error");
    expect(err).toHaveTextContent("Invalid username or password");
    expect(api.me).not.toHaveBeenCalled();
    expect(r.getByTestId("login-submit")).not.toBeDisabled();
  });

  it("surfaces the server's throttle message on 429, not the bad-password one", async () => {
    api.login.mockRejectedValue(
      new ApiError(429, "too_many_attempts", "too many failed attempts, try again shortly"),
    );
    const r = render(Login);
    await fill(r, "alice", "wrong");
    await fireEvent.click(r.getByTestId("login-submit"));

    const err = await r.findByTestId("login-error");
    expect(err).toHaveTextContent("too many failed attempts, try again shortly");
    expect(err).not.toHaveTextContent("Invalid username or password");
  });
});

describe("Login — passkey", () => {
  it("hides the passkey button when no passkey is registered on the server", async () => {
    const r = render(Login);
    await vi.waitFor(() => expect(api.passkeyAnyRegistered).toHaveBeenCalled());
    expect(r.queryByTestId("login-passkey")).toBeNull();
  });

  it("hides the passkey button when the existence probe fails", async () => {
    api.passkeyAnyRegistered.mockRejectedValue(new Error("network"));
    const r = render(Login);
    await vi.waitFor(() => expect(api.passkeyAnyRegistered).toHaveBeenCalled());
    expect(r.queryByTestId("login-passkey")).toBeNull();
  });

  it("is disabled until a username is typed", async () => {
    api.passkeyAnyRegistered.mockResolvedValue({ data: { any_registered: true } });
    const r = render(Login);
    const btn = await r.findByTestId("login-passkey");
    expect(btn).toBeDisabled();
    await fireEvent.input(r.getByTestId("username"), { target: { value: "alice" } });
    expect(btn).not.toBeDisabled();
  });

  it("runs begin → navigator get → finish, then loads /api/me", async () => {
    api.passkeyAnyRegistered.mockResolvedValue({ data: { any_registered: true } });
    const options = { publicKey: { challenge: "Y2hhbA" } };
    api.passkeyLoginBegin.mockResolvedValue({ data: { session_id: "sess-1", options } });
    getPasskey.mockResolvedValue({ id: "cred" });
    api.passkeyLoginFinish.mockResolvedValue({ data: alice });

    const r = render(Login);
    const btn = await r.findByTestId("login-passkey");
    await fireEvent.input(r.getByTestId("username"), { target: { value: "alice" } });
    await fireEvent.click(btn);

    await vi.waitFor(() => expect(get(user)).toEqual(alice));
    expect(api.passkeyLoginBegin).toHaveBeenCalledWith("alice");
    expect(getPasskey).toHaveBeenCalledWith(options);
    expect(api.passkeyLoginFinish).toHaveBeenCalledWith("sess-1", { id: "cred" });
    expect(api.login).not.toHaveBeenCalled();
  });

  it("reports a cancelled browser prompt without calling finish", async () => {
    api.passkeyAnyRegistered.mockResolvedValue({ data: { any_registered: true } });
    api.passkeyLoginBegin.mockResolvedValue({ data: { session_id: "s", options: { publicKey: {} } } });
    getPasskey.mockRejectedValue(new DOMException("aborted", "NotAllowedError"));

    const r = render(Login);
    const btn = await r.findByTestId("login-passkey");
    await fireEvent.input(r.getByTestId("username"), { target: { value: "alice" } });
    await fireEvent.click(btn);

    expect(await r.findByTestId("login-error")).toHaveTextContent("Passkey sign-in cancelled");
    expect(api.passkeyLoginFinish).not.toHaveBeenCalled();
    expect(btn).toHaveTextContent("Sign in with passkey");
  });

  it("shows the server message when finish is rejected", async () => {
    api.passkeyAnyRegistered.mockResolvedValue({ data: { any_registered: true } });
    api.passkeyLoginBegin.mockResolvedValue({ data: { session_id: "s", options: { publicKey: {} } } });
    getPasskey.mockResolvedValue({ id: "cred" });
    api.passkeyLoginFinish.mockRejectedValue(new ApiError(401, "unauthorized", "passkey not recognized"));

    const r = render(Login);
    const btn = await r.findByTestId("login-passkey");
    await fireEvent.input(r.getByTestId("username"), { target: { value: "alice" } });
    await fireEvent.click(btn);

    expect(await r.findByTestId("login-error")).toHaveTextContent("passkey not recognized");
    expect(get(user)).toBeNull();
  });
});
