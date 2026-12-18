import { describe, it, expect, beforeEach, vi } from "vitest";
import { api, ApiError } from "./api";

type FetchInit = RequestInit;

const fetchMock = vi.fn();

beforeEach(() => {
  fetchMock.mockReset();
  globalThis.fetch = fetchMock;
});

function ok<T>(data: T, meta?: Record<string, unknown>) {
  return new Response(JSON.stringify({ data, meta }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

function err(status: number, code: string, message: string) {
  return new Response(JSON.stringify({ error: { code, message } }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("api client", () => {
  it("builds GET URLs with query params", async () => {
    fetchMock.mockResolvedValueOnce(ok([], { next_cursor_id: 0 }));
    await api.listArticles({ view: "fresh", feed_id: 5, limit: 25 });
    const [url, init] = fetchMock.mock.calls[0] as [string, FetchInit];
    expect(url).toContain("/api/articles?");
    expect(url).toContain("view=fresh");
    expect(url).toContain("feed_id=5");
    expect(url).toContain("limit=25");
    expect(init.method).toBe("GET");
    expect(init.credentials).toBe("include");
  });

  it("omits falsy / undefined params from query string", async () => {
    fetchMock.mockResolvedValueOnce(ok([]));
    await api.listArticles({
      view: "",
      feed_id: undefined,
      unread: false,
      limit: 30,
    });
    const [url] = fetchMock.mock.calls[0] as [string, unknown];
    expect(url).not.toContain("view=");
    expect(url).not.toContain("feed_id=");
    expect(url).not.toContain("unread=");
    expect(url).toContain("limit=30");
  });

  it("POSTs JSON bodies", async () => {
    fetchMock.mockResolvedValueOnce(ok({ id: 1 }));
    await api.createCategory({ name: "Tech" });
    const [url, init] = fetchMock.mock.calls[0] as [string, FetchInit];
    expect(url).toBe("/api/categories");
    expect(init.method).toBe("POST");
    expect((init.headers as Record<string, string>)["Content-Type"]).toBe(
      "application/json",
    );
    expect(init.body).toBe(JSON.stringify({ name: "Tech" }));
  });

  it("throws ApiError on JSON error envelopes", async () => {
    fetchMock.mockResolvedValueOnce(err(404, "not_found", "missing"));
    try {
      await api.getArticle(1);
      throw new Error("should have thrown");
    } catch (e) {
      expect(e).toBeInstanceOf(ApiError);
      const a = e as ApiError;
      expect(a.status).toBe(404);
      expect(a.code).toBe("not_found");
    }
  });

  it("dispatches ember:unauthorized event on 401 (except login)", async () => {
    const handler = vi.fn();
    window.addEventListener("ember:unauthorized", handler);
    fetchMock.mockResolvedValueOnce(err(401, "unauthorized", "go away"));
    await expect(api.me()).rejects.toThrow(ApiError);
    expect(handler).toHaveBeenCalledTimes(1);
    window.removeEventListener("ember:unauthorized", handler);
  });

  it("does NOT dispatch ember:unauthorized on login 401", async () => {
    const handler = vi.fn();
    window.addEventListener("ember:unauthorized", handler);
    fetchMock.mockResolvedValueOnce(err(401, "invalid_credentials", "nope"));
    await expect(api.login("u", "p")).rejects.toThrow(ApiError);
    expect(handler).not.toHaveBeenCalled();
    window.removeEventListener("ember:unauthorized", handler);
  });

  it("handles non-JSON error body gracefully", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response("oops", { status: 500, statusText: "Internal Server Error" }),
    );
    try {
      await api.me();
      throw new Error("should have thrown");
    } catch (e) {
      const a = e as ApiError;
      expect(a.status).toBe(500);
      expect(a.code).toBe("http_500");
    }
  });

  // Summarization queue admin (#198): the persisted on/off switch and the
  // drain/requeue actions for clearing a stuck backlog.
  it("PATCHes summaries_enabled through setAdminSettings", async () => {
    fetchMock.mockResolvedValueOnce(ok({ summaries_enabled: false }));
    await api.setAdminSettings({ summaries_enabled: false });
    const [url, init] = fetchMock.mock.calls[0] as [string, FetchInit];
    expect(url).toBe("/api/admin/settings");
    expect(init.method).toBe("PATCH");
    expect(init.body).toBe(JSON.stringify({ summaries_enabled: false }));
  });

  it("POSTs to /api/admin/summaries/drain and returns the drained count", async () => {
    fetchMock.mockResolvedValueOnce(ok({ drained: 314 }));
    const res = await api.drainSummaryQueue();
    const [url, init] = fetchMock.mock.calls[0] as [string, FetchInit];
    expect(url).toBe("/api/admin/summaries/drain");
    expect(init.method).toBe("POST");
    expect(res.data.drained).toBe(314);
  });

  it("POSTs to /api/admin/summaries/requeue and returns reset/enqueued counts", async () => {
    fetchMock.mockResolvedValueOnce(ok({ reset: 314, enqueued: 314 }));
    const res = await api.requeueSummaries();
    const [url, init] = fetchMock.mock.calls[0] as [string, FetchInit];
    expect(url).toBe("/api/admin/summaries/requeue");
    expect(init.method).toBe("POST");
    expect(res.data).toEqual({ reset: 314, enqueued: 314 });
  });

  // File uploads bypass call(): multipart body, CSRF header, and an ApiError
  // whose code is always http_<status> (the envelope's code is ignored).
  describe.each([
    ["importOPML", "/api/feeds/import", { imported: 3 }],
    ["importTTRSS", "/api/feeds/import-ttrss", { total: 3, imported: 2, skipped: 1 }],
  ] as const)("%s upload", (name, path, data) => {
    const upload = (f: File) => (api[name] as (f: File) => Promise<unknown>)(f);
    const file = new File(["<opml/>"], "subs.xml", { type: "text/xml" });

    it("POSTs the file as multipart with the CSRF header and returns the envelope", async () => {
      document.cookie = "ember_csrf=tok%20123";
      fetchMock.mockResolvedValueOnce(ok(data));
      const res = await upload(file);
      document.cookie = "ember_csrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT";
      const [url, init] = fetchMock.mock.calls[0] as [string, FetchInit];
      expect(url).toBe(path);
      expect(init.method).toBe("POST");
      expect(init.credentials).toBe("include");
      expect(init.headers).toEqual({ "X-Ember-CSRF": "tok 123" });
      expect(init.body).toBeInstanceOf(FormData);
      expect(((init.body as FormData).get("file") as File).name).toBe("subs.xml");
      expect(res).toEqual({ data });
    });

    it("sends no CSRF header without the cookie", async () => {
      fetchMock.mockResolvedValueOnce(ok(data));
      await upload(file);
      const [, init] = fetchMock.mock.calls[0] as [string, FetchInit];
      expect(init.headers).toEqual({});
    });

    it("throws ApiError with the envelope message and an http_<status> code, without the 401 event", async () => {
      const handler = vi.fn();
      window.addEventListener("ember:unauthorized", handler);
      fetchMock.mockResolvedValueOnce(err(401, "unauthorized", "log in first"));
      const e = (await upload(file).catch((x: unknown) => x)) as ApiError;
      window.removeEventListener("ember:unauthorized", handler);
      expect(e).toBeInstanceOf(ApiError);
      expect(e.status).toBe(401);
      expect(e.code).toBe("http_401");
      expect(e.message).toBe("log in first");
      expect(handler).not.toHaveBeenCalled();
    });

    it("keeps statusText when the error body is not JSON", async () => {
      fetchMock.mockResolvedValueOnce(
        new Response("oops", { status: 413, statusText: "Payload Too Large" }),
      );
      const e = (await upload(file).catch((x: unknown) => x)) as ApiError;
      expect(e.status).toBe(413);
      expect(e.code).toBe("http_413");
      expect(e.message).toBe("Payload Too Large");
    });
  });
});

describe("api client — request details", () => {
  const headersOf = (i: number) => (fetchMock.mock.calls[i][1] as FetchInit).headers as Record<string, string>;

  it("echoes the CSRF cookie on state-changing calls but not on GET", async () => {
    document.cookie = "ember_csrf=abc%2F123";
    try {
      fetchMock.mockResolvedValueOnce(ok({})).mockResolvedValueOnce(ok({})).mockResolvedValueOnce(ok([]));
      await api.deleteFeed(3);
      await api.updateFeed(3, { muted: true });
      await api.listFeeds();
    } finally {
      document.cookie = "ember_csrf=; expires=Thu, 01 Jan 1970 00:00:00 GMT";
    }
    expect(headersOf(0)).toEqual({ "X-Ember-CSRF": "abc/123" });
    expect(headersOf(1)).toEqual({ "Content-Type": "application/json", "X-Ember-CSRF": "abc/123" });
    expect(headersOf(2)).toEqual({});
  });

  it("sends no body or Content-Type for a body-less POST", async () => {
    fetchMock.mockResolvedValueOnce(ok({ feeds: 4 }));
    await api.refreshAllFeeds();
    const init = fetchMock.mock.calls[0][1] as FetchInit;
    expect(init.body).toBeUndefined();
    expect(headersOf(0)).toEqual({});
  });

  it("resolves a 204 with undefined data", async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    expect(await api.deleteFeed(3)).toEqual({ data: undefined });
  });

  it("keeps the envelope code but falls back to statusText when the message is missing", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ error: { code: "rate_limited" } }), { status: 429, statusText: "Too Many Requests" }),
    );
    const e = (await api.me().catch((x: unknown) => x)) as ApiError;
    expect(e.code).toBe("rate_limited");
    expect(e.message).toBe("Too Many Requests");
  });

  it.each([
    ["search", () => api.search("c++ & go", 10, 20), "/api/search?q=c%2B%2B%20%26%20go&limit=10&offset=20"],
    ["removeArticleTag", () => api.removeArticleTag(5, "a/b c"), "/api/articles/5/tags?tag=a%2Fb%20c"],
    ["deleteBackup", () => api.deleteBackup("../x y.db"), "/api/admin/db/backups/..%2Fx%20y.db"],
    ["inbox (unseen)", () => api.inbox(true), "/api/shares/inbox?unseen=1"],
    ["inbox (all)", () => api.inbox(), "/api/shares/inbox"],
  ])("%s encodes user input into the URL", async (_name, run, want) => {
    fetchMock.mockResolvedValueOnce(ok([]));
    await run();
    expect(fetchMock.mock.calls[0][0]).toBe(want);
  });

  it("testEmail omits the recipient when none is given", async () => {
    fetchMock.mockImplementation(() => Promise.resolve(ok({ sent_to: "admin@x.test" })));
    await api.testEmail();
    await api.testEmail("ops@x.test");
    expect((fetchMock.mock.calls[0][1] as FetchInit).body).toBe("{}");
    expect((fetchMock.mock.calls[1][1] as FetchInit).body).toBe(JSON.stringify({ to: "ops@x.test" }));
  });
});
