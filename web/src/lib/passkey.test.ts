import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { createPasskey, getPasskey, passkeySupported } from "./passkey";

// base64url of the bytes [1, 2, 3] / [250, 251, 252] ("+/" in plain base64,
// "-_" in base64url) — exercises the alphabet swap and padding removal.
const B123 = "AQID";
const BFA = "-vv8";

const bytes = (...b: number[]) => new Uint8Array(b).buffer;

const get = vi.fn();
const create = vi.fn();

beforeEach(() => {
  get.mockReset();
  create.mockReset();
  vi.stubGlobal("navigator", { credentials: { get, create } });
});
afterEach(() => {
  vi.unstubAllGlobals();
});

describe("getPasskey", () => {
  it("decodes the request options into bytes for navigator.credentials.get", async () => {
    get.mockResolvedValue({
      id: "cred-id",
      rawId: bytes(250, 251, 252),
      type: "public-key",
      getClientExtensionResults: () => ({ appid: false }),
      response: {
        clientDataJSON: bytes(1, 2, 3),
        authenticatorData: bytes(4),
        signature: bytes(5, 6),
        userHandle: bytes(7),
      },
    });

    await getPasskey({
      publicKey: {
        challenge: B123,
        rpId: "ember.test",
        allowCredentials: [{ id: BFA, type: "public-key", transports: ["usb"] }],
      },
    });

    const opts = get.mock.calls[0][0].publicKey;
    expect([...opts.challenge]).toEqual([1, 2, 3]);
    expect(opts.rpId).toBe("ember.test");
    expect([...opts.allowCredentials[0].id]).toEqual([250, 251, 252]);
    expect(opts.allowCredentials[0].transports).toEqual(["usb"]);
  });

  it("encodes the assertion as base64url JSON for the server", async () => {
    get.mockResolvedValue({
      id: "cred-id",
      rawId: bytes(250, 251, 252),
      type: "public-key",
      getClientExtensionResults: () => ({ appid: false }),
      response: {
        clientDataJSON: bytes(1, 2, 3),
        authenticatorData: bytes(1, 2, 3),
        signature: bytes(250, 251, 252),
        userHandle: bytes(1, 2, 3),
      },
    });

    expect(await getPasskey({ publicKey: { challenge: B123 } })).toEqual({
      id: "cred-id",
      rawId: BFA,
      type: "public-key",
      clientExtensionResults: { appid: false },
      response: {
        clientDataJSON: B123,
        authenticatorData: B123,
        signature: BFA,
        userHandle: B123,
      },
    });
  });

  it("omits a null userHandle", async () => {
    get.mockResolvedValue({
      id: "c",
      rawId: bytes(1),
      type: "public-key",
      response: { clientDataJSON: bytes(1), authenticatorData: bytes(1), signature: bytes(1), userHandle: null },
    });
    const out = (await getPasskey({ publicKey: { challenge: B123 } })) as { response: object; clientExtensionResults: object };
    expect(out.response).not.toHaveProperty("userHandle");
    expect(out.clientExtensionResults).toEqual({});
  });

  it("rejects when the browser returns no credential", async () => {
    get.mockResolvedValue(null);
    await expect(getPasskey({ publicKey: { challenge: B123 } })).rejects.toThrow("authentication cancelled");
  });
});

describe("createPasskey", () => {
  it("decodes the user id and excluded credentials, and encodes the attestation", async () => {
    create.mockResolvedValue({
      id: "new-cred",
      rawId: bytes(1, 2, 3),
      type: "public-key",
      getClientExtensionResults: () => ({}),
      response: {
        clientDataJSON: bytes(1, 2, 3),
        attestationObject: bytes(250, 251, 252),
        getTransports: () => ["internal", "hybrid"],
      },
    });

    const out = await createPasskey({
      publicKey: {
        challenge: B123,
        user: { id: BFA, name: "alice", displayName: "Alice" },
        excludeCredentials: [{ id: B123, type: "public-key" }],
      },
    });

    const opts = create.mock.calls[0][0].publicKey;
    expect([...opts.challenge]).toEqual([1, 2, 3]);
    expect([...opts.user.id]).toEqual([250, 251, 252]);
    expect(opts.user.name).toBe("alice");
    expect([...opts.excludeCredentials[0].id]).toEqual([1, 2, 3]);
    expect(out).toEqual({
      id: "new-cred",
      rawId: B123,
      type: "public-key",
      clientExtensionResults: {},
      response: { clientDataJSON: B123, attestationObject: BFA, transports: ["internal", "hybrid"] },
    });
  });

  it("rejects when registration is cancelled", async () => {
    create.mockResolvedValue(null);
    await expect(
      createPasskey({ publicKey: { challenge: B123, user: { id: B123, name: "a", displayName: "a" } } }),
    ).rejects.toThrow("registration cancelled");
  });
});

describe("passkeySupported", () => {
  it("tracks whether the browser exposes PublicKeyCredential", () => {
    expect(passkeySupported()).toBe(false);
    vi.stubGlobal("PublicKeyCredential", function PublicKeyCredential() {});
    expect(passkeySupported()).toBe(true);
  });
});
