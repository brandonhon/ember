import { describe, it, expect, beforeEach, vi } from "vitest";
import { get } from "svelte/store";
import {
  activeView,
  appVersion,
  articles,
  branding,
  clearNewArticleBacklog,
  feeds,
  feverAPIKey,
  freshWindowSeconds,
  loadArticles,
  loadMore,
  logout,
  newArticleCount,
  pollForNewArticles,
  refreshBranding,
  refreshMe,
  refreshSmartCounts,
  resetSession,
  selectedArticleId,
  setRead,
  smartCounts,
  summariesEnabled,
  toggleLater,
  toggleStar,
  totalUnread,
  unreadWindowSeconds,
  user,
} from "./stores";
import type { ArticleView, FeedWithCounts } from "./types";

const fetchMock = vi.fn();

beforeEach(() => {
  fetchMock.mockReset();
  globalThis.fetch = fetchMock;
  user.set(null);
  articles.set({ items: [], loading: false, hasMore: false });
  feeds.set([]);
  activeView.set({ kind: "smart", view: "fresh" });
  clearNewArticleBacklog();
});

function envelope<T>(data: T, meta: Record<string, unknown> = {}) {
  return new Response(JSON.stringify({ data, meta }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

function article(over: Partial<ArticleView> = {}): ArticleView {
  return {
    id: 1,
    feed_id: 1,
    guid: "g1",
    title: "T",
    fetched_at: 0,
    content_hash: "h",
    is_read: false,
    is_starred: false,
    is_later: false,
    dup_count: 0,
    ...over,
  };
}

function feedRow(over: Partial<FeedWithCounts> = {}): FeedWithCounts {
  return {
    id: 1,
    url: "https://x.test/feed",
    title: "X",
    fetch_interval: 1800,
    error_count: 0,
    created_at: 0,
    subscription_id: 1,
    muted: false,
    summarize: true,
    summarize_mode: "",
    position: 0,
    unread: 5,
    ...over,
  };
}

describe("loadArticles", () => {
  it("replaces items on first load and stores cursor", async () => {
    fetchMock.mockResolvedValueOnce(
      envelope([article({ id: 5, published_at: 1000 })], {
        next_cursor_pub: 1000,
        next_cursor_id: 5,
      }),
    );
    await loadArticles({ kind: "smart", view: "fresh" });
    const s = get(articles);
    expect(s.items.length).toBe(1);
    expect(s.cursor).toEqual({ pub: 1000, id: 5 });
    expect(s.loading).toBe(false);
  });

  it("appends with cursor on subsequent loads", async () => {
    articles.set({
      items: [article({ id: 1 })],
      loading: false,
      hasMore: true,
      cursor: { pub: 500, id: 1 },
    });
    fetchMock.mockResolvedValueOnce(envelope([article({ id: 2 })], {
      next_cursor_pub: 400,
      next_cursor_id: 2,
    }));
    await loadArticles({ kind: "smart", view: "fresh" }, true);
    expect(get(articles).items.map((a) => a.id)).toEqual([1, 2]);
    const [url] = fetchMock.mock.calls[0] as [string, unknown];
    expect(url).toContain("cursor_pub=500");
    expect(url).toContain("cursor_id=1");
  });

  it("clears hasMore when the page comes back without a cursor (last page)", async () => {
    fetchMock.mockResolvedValueOnce(envelope([article({ id: 7 })])); // no cursor meta
    await loadArticles({ kind: "smart", view: "fresh" });
    const s = get(articles);
    expect(s.hasMore).toBe(false);
    expect(s.cursor).toBeUndefined();
  });

  it("pages search by offset and stops when a short page returns", async () => {
    activeView.set({ kind: "search", query: "rust" });
    // First page: a full 25 results → hasMore, offset advances to 25.
    const full = Array.from({ length: 25 }, (_, i) => article({ id: i + 1, guid: `g${i + 1}` }));
    fetchMock.mockResolvedValueOnce(envelope(full));
    await loadArticles({ kind: "search", query: "rust" });
    let s = get(articles);
    expect(s.items.length).toBe(25);
    expect(s.hasMore).toBe(true);
    expect(s.searchOffset).toBe(25);

    // loadMore requests offset=25; a short page (2) ends paging.
    fetchMock.mockResolvedValueOnce(envelope([article({ id: 26 }), article({ id: 27 })]));
    await loadMore();
    s = get(articles);
    expect(s.items.length).toBe(27);
    expect(s.hasMore).toBe(false);
    const [url] = fetchMock.mock.calls[1] as [string, unknown];
    expect(url).toContain("offset=25");
    expect(url).toContain("limit=25");
  });

  it("captures errors without throwing", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response('{"error":{"code":"boom","message":"x"}}', { status: 500 }),
    );
    await loadArticles({ kind: "smart", view: "fresh" });
    expect(get(articles).err).toBeDefined();
    expect(get(articles).loading).toBe(false);
  });
});

describe("loadArticles errors", () => {
  const fail = () => new Response('{"error":{"code":"boom","message":"x"}}', { status: 500 });
  it.each([
    ["a list view", { kind: "feed", id: 2 } as const],
    ["search", { kind: "search", query: "q" } as const],
  ])("a failed full load of %s does not leave the previous view's cards", async (_, view) => {
    articles.set({ items: [article({ id: 9 })], loading: false, hasMore: true, cursor: { pub: 1, id: 9 } });
    fetchMock.mockResolvedValueOnce(fail());
    await loadArticles(view);
    const s = get(articles);
    expect(s.items).toEqual([]);
    expect(s.hasMore).toBe(false);
    expect(s.err).toBeDefined();
  });

  it("a failed Load more keeps the pages already shown", async () => {
    articles.set({ items: [article({ id: 9 })], loading: false, hasMore: true, cursor: { pub: 1, id: 9 } });
    fetchMock.mockResolvedValueOnce(fail());
    await loadArticles({ kind: "feed", id: 2 }, true);
    expect(get(articles).items.map((a) => a.id)).toEqual([9]);
  });
});

describe("setRead", () => {
  it("optimistically updates items and decrements unread", async () => {
    feeds.set([feedRow({ id: 1, unread: 5 })]);
    // In-window: the per-feed badge only counts articles inside the unread window.
    const recent = Math.floor(Date.now() / 1000) - 60;
    articles.set({
      items: [
        article({ id: 10, feed_id: 1, published_at: recent }),
        article({ id: 11, feed_id: 1, published_at: recent }),
      ],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(envelope({ count: 2 }));
    await setRead([10, 11], true);
    expect(get(articles).items.every((a) => a.is_read)).toBe(true);
    expect(get(feeds)[0].unread).toBe(3);
  });

  // The All-Unread badge is computed server-side over a window. Starred, Read
  // Later, Shared and board lists are NOT windowed, so they routinely show
  // older articles. Decrementing the badge when one of those is read subtracts
  // something the badge never counted, leaving it below the true number — and
  // the reconcile that would fix it is debounced and keeps getting reset while
  // the reader scrolls.
  it("does not decrement All Unread for an article older than the unread window", async () => {
    const nowSec = Math.floor(Date.now() / 1000);
    unreadWindowSeconds.set(24 * 3600);
    smartCounts.set({
      fresh: 0, starred: 1, later: 0, shared: 0, pending_summary: 0,
      unread: 4, unread_by_category: {},
    });
    // A starred article from three days ago: unread, but outside the window.
    articles.set({
      items: [article({ id: 10, feed_id: 1, is_starred: true, published_at: nowSec - 3 * 24 * 3600 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValue(envelope({ count: 1 }));
    await setRead([10], true);
    expect(get(smartCounts).unread).toBe(4);
  });

  it("decrements All Unread for an article inside the unread window", async () => {
    const nowSec = Math.floor(Date.now() / 1000);
    unreadWindowSeconds.set(24 * 3600);
    smartCounts.set({
      fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0,
      unread: 4, unread_by_category: {},
    });
    articles.set({
      items: [article({ id: 10, feed_id: 1, published_at: nowSec - 3600 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValue(envelope({ count: 1 }));
    await setRead([10], true);
    expect(get(smartCounts).unread).toBe(3);
  });

  it("forwards include_siblings so reading a story sweeps its dedup copies", async () => {
    articles.set({ items: [article({ id: 10 })], loading: false, hasMore: false });
    fetchMock.mockResolvedValueOnce(envelope({ count: 1 }));
    await setRead([10], true, true);
    const body = JSON.parse((fetchMock.mock.calls.at(-1)![1] as RequestInit).body as string);
    expect(body).toMatchObject({ ids: [10], read: true, include_siblings: true });
  });
});

describe("pollForNewArticles", () => {
  it("keeps an existing item the poll's top page dropped (open-article invariant)", async () => {
    // The selected/open article can fall off the server's top page (read, or
    // pushed out of a smart-view window), but must NOT vanish from the list.
    articles.set({
      items: [article({ id: 1, published_at: 200 }), article({ id: 2, published_at: 100 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(envelope([article({ id: 1, published_at: 200 })]));
    const n = await pollForNewArticles();
    expect(n).toBe(0);
    // id 2 is preserved at its natural sort position even though the poll omitted it.
    expect(get(articles).items.map((a) => a.id)).toEqual([1, 2]);
  });

  it("treats the server's top page as authoritative for items it returns", async () => {
    articles.set({
      items: [article({ id: 1, is_read: false, published_at: 100 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(envelope([article({ id: 1, is_read: true, published_at: 100 })]));
    await pollForNewArticles();
    expect(get(articles).items[0].is_read).toBe(true);
  });

  // newCount>0 fires a fire-and-forget refreshSidebar (5 more fetches), so
  // EACH fetch needs its own Response — a body can only be read once.
  // mockImplementation returns a fresh envelope per call (a shared
  // mockResolvedValue throws "Body already read"). Helper: first call returns
  // `top`, the rest return [].
  function mockTopPage(top: ArticleView[]) {
    let call = 0;
    fetchMock.mockImplementation(() =>
      Promise.resolve(call++ === 0 ? envelope(top) : envelope([])),
    );
  }

  it("backlogs a newly-arrived article on Fresh (no inject) but counts it once", async () => {
    activeView.set({ kind: "smart", view: "fresh" });
    articles.set({ items: [article({ id: 1, published_at: 100 })], loading: false, hasMore: false });
    mockTopPage([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100 })]);
    const n = await pollForNewArticles();
    expect(n).toBe(1);
    // id 2 is held back — the list the user is scrolling through is untouched.
    expect(get(articles).items.map((a) => a.id)).toEqual([1]);
    expect(get(newArticleCount)).toBe(1);

    // A repeat poll surfacing the same new article must NOT double-count it.
    mockTopPage([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100 })]);
    const n2 = await pollForNewArticles();
    expect(n2).toBe(0);
    expect(get(newArticleCount)).toBe(1);
    expect(get(articles).items.map((a) => a.id)).toEqual([1]);
  });

  it("injects immediately when opts.immediate (explicit Refresh feeds now)", async () => {
    activeView.set({ kind: "smart", view: "fresh" });
    articles.set({ items: [article({ id: 1, published_at: 100 })], loading: false, hasMore: false });
    mockTopPage([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100 })]);
    const n = await pollForNewArticles({ immediate: true });
    expect(n).toBe(1);
    expect(get(articles).items.map((a) => a.id)).toEqual([2, 1]);
  });

  it("merges immediately in non-backlog views (e.g. a feed)", async () => {
    activeView.set({ kind: "feed", id: 1 });
    articles.set({ items: [article({ id: 1, published_at: 100 })], loading: false, hasMore: false });
    mockTopPage([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100 })]);
    const n = await pollForNewArticles();
    expect(n).toBe(1);
    expect(get(articles).items.map((a) => a.id)).toEqual([2, 1]);
  });

  it("loadArticles flushes the backlog: held articles page in and the count resets", async () => {
    activeView.set({ kind: "smart", view: "fresh" });
    articles.set({ items: [article({ id: 1, published_at: 100 })], loading: false, hasMore: false });
    mockTopPage([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100 })]);
    await pollForNewArticles();
    expect(get(newArticleCount)).toBe(1);
    // A full reload (mark-all-read's refill) clears the indicator and brings
    // the held article into the list from the server.
    fetchMock.mockResolvedValueOnce(
      envelope([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100, is_read: true })]),
    );
    await loadArticles({ kind: "smart", view: "fresh" });
    expect(get(newArticleCount)).toBe(0);
    expect(get(articles).items.map((a) => a.id)).toEqual([2, 1]);
  });
});

describe("toggleStar", () => {
  it("flips is_starred locally", async () => {
    articles.set({ items: [article({ id: 42, is_starred: false })], loading: false, hasMore: false });
    fetchMock.mockResolvedValueOnce(envelope({ ok: true }));
    await toggleStar(42, true);
    expect(get(articles).items[0].is_starred).toBe(true);
  });

  // A count fetch issued BEFORE the toggle reflects the pre-toggle server
  // state; letting it land afterwards reverts the optimistic badge bump.
  const zeroCounts = () =>
    envelope({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread: 0, unread_by_category: {} });
  it.each([
    ["starred", toggleStar] as const,
    ["later", toggleLater] as const,
  ])("a count fetch in flight before the toggle cannot revert the %s badge", async (key, toggle) => {
    vi.useFakeTimers();
    try {
      smartCounts.set({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread: 0, unread_by_category: {} });
      articles.set({ items: [article({ id: 42 })], loading: false, hasMore: false });
      let resolveStale!: (r: Response) => void;
      fetchMock
        .mockReturnValueOnce(new Promise<Response>((r) => (resolveStale = r)))
        .mockResolvedValueOnce(envelope({ ok: true }));
      const pCounts = refreshSmartCounts();
      await toggle(42, true);
      expect(get(smartCounts)[key]).toBe(1);
      resolveStale(zeroCounts());
      await pCounts;
      expect(get(smartCounts)[key]).toBe(1);
      // ...and the authoritative counts are re-pulled afterwards.
      fetchMock.mockImplementation(() =>
        Promise.resolve(envelope({ fresh: 0, starred: 1, later: 1, shared: 0, pending_summary: 0, unread: 0, unread_by_category: {} })),
      );
      await vi.advanceTimersByTimeAsync(1000);
      const countFetches = fetchMock.mock.calls.filter(([u]) => String(u).includes("/api/me/smart-counts"));
      expect(countFetches.length).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("totalUnread", () => {
  it("uses the server's deduped count when present (positive)", () => {
    smartCounts.set({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread: 7, unread_by_category: {} });
    feeds.set([feedRow({ id: 1, unread: 3 }), feedRow({ id: 2, unread: 2, url: "https://y.test/feed" })]);
    expect(get(totalUnread)).toBe(7);
  });

  it("trusts a genuine server count of 0 over the non-deduped per-feed sum", () => {
    // Regression: when every in-window unread article is a cross-feed dedup
    // loser, the server's deduped All-Unread count is 0 while the per-feed
    // sum (no dedup) is positive. The badge must show 0 so it matches the
    // empty list — not the per-feed sum.
    smartCounts.set({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread: 0, unread_by_category: {} });
    feeds.set([feedRow({ id: 1, unread: 3 }), feedRow({ id: 2, unread: 2, url: "https://y.test/feed" })]);
    expect(get(totalUnread)).toBe(0);
  });

  it("falls back to summing per-feed counts when an older server omits unread", () => {
    // Older builds return no `unread` key at all (undefined, not 0).
    smartCounts.set({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread_by_category: null } as never);
    feeds.set([feedRow({ id: 1, unread: 3 }), feedRow({ id: 2, unread: 2, url: "https://y.test/feed" })]);
    expect(get(totalUnread)).toBe(5);
  });
});

describe("refreshSmartCounts", () => {
  it("updates pending_summary from the server (drives the summarizing bar to zero)", async () => {
    smartCounts.set({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 7, unread: 0, unread_by_category: {} });
    fetchMock.mockResolvedValueOnce(
      envelope({ fresh: 2, starred: 1, later: 0, shared: 0, pending_summary: 0, unread: 0, unread_by_category: {} }),
    );
    await refreshSmartCounts();
    const sc = get(smartCounts);
    expect(sc.pending_summary).toBe(0);
    expect(sc.fresh).toBe(2);
    // Only the smart-counts endpoint should have been hit (not the full sidebar).
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url] = fetchMock.mock.calls[0] as [string, unknown];
    expect(url).toContain("/api/me/smart-counts");
  });

  it("a stale in-flight response cannot clobber a newer one", async () => {
    const counts = (unread: number) =>
      envelope({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread, unread_by_category: {} });
    // First refresh (stale unread=53) resolves LATE; second (fresh unread=0)
    // resolves first — mirrors a poll-issued count landing after a post-mark
    // refresh. The older response must be dropped.
    let resolveStale!: (r: Response) => void;
    const stale = new Promise<Response>((r) => (resolveStale = r));
    fetchMock.mockReturnValueOnce(stale).mockResolvedValueOnce(counts(0));

    const p1 = refreshSmartCounts(); // seq N, pending
    const p2 = refreshSmartCounts(); // seq N+1, resolves now
    await p2;
    expect(get(smartCounts).unread).toBe(0);

    resolveStale(counts(53));
    await p1;
    expect(get(smartCounts).unread).toBe(0); // stale 53 ignored
  });
});

// Concurrency: list loads and the background poll race each other. Each
// in-flight request is a deferred promise so the test controls landing order.
describe("article list request ordering", () => {
  function deferred() {
    let resolve!: (r: Response) => void;
    const promise = new Promise<Response>((r) => (resolve = r));
    return { promise, resolve };
  }
  beforeEach(() => {
    // Default for anything not explicitly queued (e.g. a sidebar refresh).
    fetchMock.mockImplementation(() => Promise.resolve(envelope([])));
  });

  it("a slower older loadArticles response cannot overwrite a newer view", async () => {
    const slowA = deferred();
    fetchMock
      .mockReturnValueOnce(slowA.promise)
      .mockResolvedValueOnce(envelope([article({ id: 20, feed_id: 2 })]));
    const pA = loadArticles({ kind: "feed", id: 1 });
    const pB = loadArticles({ kind: "feed", id: 2 });
    await pB;
    slowA.resolve(envelope([article({ id: 10, feed_id: 1 })]));
    await pA;
    const s = get(articles);
    expect(s.items.map((a) => a.id)).toEqual([20]);
    expect(s.loading).toBe(false);
  });

  it("a poll in flight during Load more does not drop the appended page", async () => {
    activeView.set({ kind: "feed", id: 1 });
    articles.set({
      items: [article({ id: 4, published_at: 400 }), article({ id: 3, published_at: 300 })],
      loading: false,
      hasMore: true,
      cursor: { pub: 300, id: 3 },
    });
    const poll = deferred();
    fetchMock.mockReturnValueOnce(poll.promise).mockResolvedValueOnce(
      envelope([article({ id: 2, published_at: 200 }), article({ id: 1, published_at: 100 })], {
        next_cursor_pub: 100,
        next_cursor_id: 1,
      }),
    );
    const pPoll = pollForNewArticles();
    await loadMore();
    poll.resolve(
      envelope([
        article({ id: 5, published_at: 500 }),
        article({ id: 4, published_at: 400 }),
        article({ id: 3, published_at: 300 }),
      ]),
    );
    await pPoll;
    const s = get(articles);
    // Page 2 (ids 2, 1) must still be there, matching the advanced cursor.
    expect(s.items.map((a) => a.id)).toEqual(expect.arrayContaining([4, 3, 2, 1]));
    expect(s.cursor).toEqual({ pub: 100, id: 1 });
  });

  it.each([
    ["Fresh (backlog merge)", { kind: "smart", view: "fresh" } as const],
    ["a feed (full merge)", { kind: "feed", id: 1 } as const],
  ])("a poll in flight does not revert a star/read flip made after it was sent: %s", async (_, view) => {
    activeView.set(view);
    articles.set({
      items: [article({ id: 1, published_at: 100 }), article({ id: 2, published_at: 90 })],
      loading: false,
      hasMore: false,
    });
    const poll = deferred();
    fetchMock.mockReturnValueOnce(poll.promise);
    const pPoll = pollForNewArticles();
    await toggleStar(1, true);
    await setRead([1], true);
    // The snapshot predates both flips; id 2 was untouched and still syncs.
    poll.resolve(
      envelope([
        article({ id: 1, published_at: 100 }),
        article({ id: 2, published_at: 90, is_read: true }),
      ]),
    );
    await pPoll;
    const byId = new Map(get(articles).items.map((a) => [a.id, a]));
    expect(byId.get(1)).toMatchObject({ is_starred: true, is_read: true });
    expect(byId.get(2)?.is_read).toBe(true);
  });

  it("a poll in flight across a view switch does not replace the new view's list", async () => {
    activeView.set({ kind: "feed", id: 1 });
    articles.set({
      items: [article({ id: 10, feed_id: 1, published_at: 100 })],
      loading: false,
      hasMore: false,
    });
    const poll = deferred();
    fetchMock
      .mockReturnValueOnce(poll.promise)
      .mockResolvedValueOnce(envelope([article({ id: 20, feed_id: 2, published_at: 50 })]));
    const pPoll = pollForNewArticles();
    const feed2 = { kind: "feed" as const, id: 2 };
    activeView.set(feed2);
    await loadArticles(feed2);
    poll.resolve(
      envelope([article({ id: 11, feed_id: 1, published_at: 200 }), article({ id: 10, feed_id: 1, published_at: 100 })]),
    );
    expect(await pPoll).toBe(0);
    expect(get(articles).items.map((a) => a.id)).toEqual([20]);
  });
});

describe("setRead count accuracy", () => {
  const nowSec = () => Math.floor(Date.now() / 1000);
  const counts = (over: Record<string, unknown> = {}) =>
    ({ fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0, unread: 4, unread_by_category: {}, ...over }) as never;

  it("does not decrement a feed badge for an article outside the unread window", async () => {
    unreadWindowSeconds.set(24 * 3600);
    feeds.set([feedRow({ id: 1, unread: 5 })]);
    articles.set({
      items: [article({ id: 10, feed_id: 1, is_starred: true, published_at: nowSec() - 3 * 24 * 3600 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(envelope({ count: 1 }));
    await setRead([10], true);
    expect(get(feeds)[0].unread).toBe(5);
  });

  it("does not decrement a feed badge for an article that was already read", async () => {
    unreadWindowSeconds.set(24 * 3600);
    feeds.set([feedRow({ id: 1, unread: 5 })]);
    articles.set({
      items: [article({ id: 10, feed_id: 1, is_read: true, published_at: nowSec() - 3600 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(envelope({ count: 1 }));
    await setRead([10], true);
    expect(get(feeds)[0].unread).toBe(5);
  });

  it("reconciles sidebar feed counts after an include_siblings read", async () => {
    vi.useFakeTimers();
    try {
      articles.set({ items: [article({ id: 10, published_at: nowSec() - 3600 })], loading: false, hasMore: false });
      fetchMock.mockImplementation(() => Promise.resolve(envelope([])));
      await setRead([10], true, true);
      await vi.advanceTimersByTimeAsync(1000);
      const urls = fetchMock.mock.calls.map(([u]) => String(u));
      expect(urls.some((u) => u.endsWith("/api/feeds"))).toBe(true);
    } finally {
      vi.useRealTimers();
    }
  });

  it("rolls back the optimistic read state and counts when the request fails", async () => {
    unreadWindowSeconds.set(24 * 3600);
    feeds.set([feedRow({ id: 1, unread: 5 })]);
    smartCounts.set(counts({ fresh: 3, unread: 4 }));
    articles.set({
      items: [article({ id: 10, feed_id: 1, published_at: nowSec() - 60 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(
      new Response('{"error":{"code":"boom","message":"x"}}', { status: 500 }),
    );
    await expect(setRead([10], true)).rejects.toBeDefined();
    expect(get(articles).items[0].is_read).toBe(false);
    expect(get(smartCounts).fresh).toBe(3);
    expect(get(smartCounts).unread).toBe(4);
    expect(get(feeds)[0].unread).toBe(5);
  });

  it("leaves an absent All-Unread count alone instead of producing NaN (demo)", async () => {
    unreadWindowSeconds.set(24 * 3600);
    feeds.set([feedRow({ id: 1, unread: 5 })]);
    smartCounts.set(counts({ unread: undefined, unread_by_category: undefined }));
    articles.set({
      items: [article({ id: 10, feed_id: 1, published_at: nowSec() - 60 })],
      loading: false,
      hasMore: false,
    });
    fetchMock.mockResolvedValueOnce(envelope({ count: 1 }));
    await setRead([10], true);
    expect(get(smartCounts).unread).toBeUndefined();
    expect(get(totalUnread)).toBe(4);
  });
});

describe("logout / resetSession", () => {
  it("logout clears the previous user's view, list, selection, sidebar and counts", async () => {
    user.set({ id: 1, username: "a" } as never);
    activeView.set({ kind: "search", query: "private query" });
    articles.set({ items: [article({ id: 9 })], loading: false, hasMore: true, cursor: { pub: 1, id: 9 } });
    selectedArticleId.set(9);
    feeds.set([feedRow()]);
    smartCounts.set({ fresh: 3, starred: 2, later: 1, shared: 0, pending_summary: 0, unread: 7, unread_by_category: { 1: 7 } });
    newArticleCount.set(4);
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
    await logout();
    expect(get(user)).toBeNull();
    expect(get(activeView)).toEqual({ kind: "smart", view: "fresh" });
    expect(get(articles).items).toEqual([]);
    expect(get(articles).hasMore).toBe(false);
    expect(get(selectedArticleId)).toBeNull();
    expect(get(feeds)).toEqual([]);
    expect(get(smartCounts).unread).toBe(0);
    expect(get(smartCounts).starred).toBe(0);
    expect(get(newArticleCount)).toBe(0);
  });

  it("drops a list load that was in flight when the session ended", async () => {
    let resolve!: (r: Response) => void;
    fetchMock.mockReturnValueOnce(new Promise<Response>((r) => (resolve = r)));
    const p = loadArticles({ kind: "feed", id: 1 });
    resetSession();
    resolve(envelope([article({ id: 9 })]));
    await p;
    expect(get(articles).items).toEqual([]);
  });

  it("drops a smart-count fetch that was in flight when the session ended", async () => {
    let resolve!: (r: Response) => void;
    fetchMock.mockReturnValueOnce(new Promise<Response>((r) => (resolve = r)));
    const p = refreshSmartCounts();
    resetSession();
    resolve(envelope({ fresh: 5, starred: 5, later: 5, shared: 5, pending_summary: 0, unread: 5, unread_by_category: {} }));
    await p;
    expect(get(smartCounts).unread).toBe(0);
  });

  it("deletes the service worker's API cache so the next user can't read it offline", async () => {
    const deleted: string[] = [];
    const cachesStub = {
      keys: vi.fn(async () => ["ember-v3-shell", "ember-v3-assets", "ember-v3-api"]),
      delete: vi.fn(async (k: string) => { deleted.push(k); return true; }),
    };
    vi.stubGlobal("caches", cachesStub);
    try {
      fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }));
      await logout();
      await vi.waitFor(() => expect(deleted).toEqual(["ember-v3-api"]));
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe("toggleStar / toggleLater rollback", () => {
  const counts = (over: Record<string, unknown> = {}) =>
    ({ fresh: 0, starred: 2, later: 2, shared: 0, pending_summary: 0, unread: 0, unread_by_category: {}, ...over }) as never;
  const fail = () => new Response('{"error":{"code":"boom","message":"x"}}', { status: 500 });

  it.each([
    ["is_starred", "starred", toggleStar, "/api/articles/star"] as const,
    ["is_later", "later", toggleLater, "/api/articles/later"] as const,
  ])("%s: bumps the flag and badge optimistically, and sends {id, value}", async (flag, key, toggle, path) => {
    smartCounts.set(counts());
    articles.set({ items: [article({ id: 42 })], loading: false, hasMore: false });
    fetchMock.mockResolvedValueOnce(envelope({ ok: true }));
    await toggle(42, true);
    expect(get(articles).items[0][flag]).toBe(true);
    expect(get(smartCounts)[key]).toBe(3);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe(path);
    expect(JSON.parse(String(init.body))).toEqual({ id: 42, value: true });
  });

  it.each([
    ["is_starred", "starred", toggleStar] as const,
    ["is_later", "later", toggleLater] as const,
  ])("%s: rolls back the flag and the badge when the request fails", async (flag, key, toggle) => {
    smartCounts.set(counts());
    articles.set({ items: [article({ id: 42 })], loading: false, hasMore: false });
    fetchMock.mockResolvedValueOnce(fail());
    await expect(toggle(42, true)).rejects.toBeDefined();
    expect(get(articles).items[0][flag]).toBe(false);
    expect(get(smartCounts)[key]).toBe(2);
  });

  it.each([
    ["is_starred", "starred", toggleStar] as const,
    ["is_later", "later", toggleLater] as const,
  ])("%s: a no-op toggle (already set) leaves the badge alone", async (flag, key, toggle) => {
    smartCounts.set(counts());
    articles.set({ items: [article({ id: 42, [flag]: true })], loading: false, hasMore: false });
    fetchMock.mockResolvedValueOnce(envelope({ ok: true }));
    await toggle(42, true);
    expect(get(smartCounts)[key]).toBe(2);
  });
});

describe("refreshMe", () => {
  const me = (over: Record<string, unknown> = {}) => ({
    user: { id: 1, username: "alice", is_admin: false, settings_json: "{}", created_at: 0 },
    fever_api_key: "fk",
    version: "v1.2.3",
    ...over,
  });

  beforeEach(() => {
    freshWindowSeconds.set(6 * 3600);
    unreadWindowSeconds.set(24 * 3600);
    summariesEnabled.set(true);
  });

  it("populates the session stores from /api/me", async () => {
    fetchMock.mockResolvedValueOnce(
      envelope(me({ fresh_window_seconds: 3600, unread_window_seconds: 7200, summaries_enabled: false })),
    );
    const u = await refreshMe();
    expect(u?.username).toBe("alice");
    expect(get(user)?.username).toBe("alice");
    expect(get(feverAPIKey)).toBe("fk");
    expect(get(appVersion)).toBe("v1.2.3");
    expect(get(freshWindowSeconds)).toBe(3600);
    expect(get(unreadWindowSeconds)).toBe(7200);
    expect(get(summariesEnabled)).toBe(false);
  });

  it("keeps the default windows when the server omits or zeroes them", async () => {
    fetchMock.mockResolvedValueOnce(envelope(me({ fresh_window_seconds: 0 })));
    await refreshMe();
    expect(get(freshWindowSeconds)).toBe(6 * 3600);
    expect(get(unreadWindowSeconds)).toBe(24 * 3600);
    expect(get(summariesEnabled)).toBe(true);
  });

  it("clears the user and returns null on 401", async () => {
    user.set({ id: 9, username: "stale", is_admin: false, settings_json: "{}", created_at: 0 });
    fetchMock.mockResolvedValueOnce(new Response('{"error":{"code":"unauthorized","message":"x"}}', { status: 401 }));
    expect(await refreshMe()).toBeNull();
    expect(get(user)).toBeNull();
  });

  it("rethrows any other failure and leaves the user untouched", async () => {
    const stale = { id: 9, username: "kept", is_admin: false, settings_json: "{}", created_at: 0 };
    user.set(stale);
    fetchMock.mockResolvedValueOnce(new Response("down", { status: 503 }));
    await expect(refreshMe()).rejects.toMatchObject({ status: 503 });
    expect(get(user)).toEqual(stale);
  });
});

describe("pollForNewArticles guards", () => {
  it("never polls the search view", async () => {
    activeView.set({ kind: "search", query: "rust" });
    articles.set({ items: [article({ id: 1 })], loading: false, hasMore: false });
    expect(await pollForNewArticles()).toBe(0);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("skips while a list load is in flight", async () => {
    articles.set({ items: [], loading: true, hasMore: false });
    expect(await pollForNewArticles()).toBe(0);
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("swallows a failed poll and leaves the list as it was", async () => {
    activeView.set({ kind: "feed", id: 1 });
    articles.set({ items: [article({ id: 5 })], loading: false, hasMore: false });
    fetchMock.mockRejectedValueOnce(new TypeError("network down"));
    expect(await pollForNewArticles()).toBe(0);
    expect(get(articles).items.map((a) => a.id)).toEqual([5]);
    expect(get(articles).err).toBeUndefined();
  });
});

describe("loadArticles view → query", () => {
  it.each([
    [{ kind: "category" as const, id: 3 }, "category_id=3"],
    [{ kind: "board" as const, id: 8 }, "board_id=8"],
    [{ kind: "feed" as const, id: 5 }, "feed_id=5"],
    [{ kind: "smart" as const, view: "starred" as const }, "view=starred"],
  ])("%o queries %s", async (view, param) => {
    fetchMock.mockResolvedValueOnce(envelope([]));
    await loadArticles(view);
    expect(String(fetchMock.mock.calls[0][0])).toBe(`/api/articles?${param}`);
  });
});

describe("loadMore guards", () => {
  it("does nothing on the last page", async () => {
    articles.set({ items: [article()], loading: false, hasMore: false });
    await loadMore();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("does nothing while a load is already in flight", async () => {
    articles.set({ items: [article()], loading: true, hasMore: true, cursor: { pub: 1, id: 1 } });
    await loadMore();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});

describe("refreshBranding", () => {
  beforeEach(() => {
    document.title = "";
    document.head.innerHTML = '<link rel="icon" href="/icon.svg">';
  });

  it("applies the server's branding to the store, the tab title and the favicon", async () => {
    fetchMock.mockResolvedValueOnce(envelope({ name: "Acme Reader", page_title: "Acme", favicon_url: "/acme.png" }));
    await refreshBranding();
    expect(get(branding)).toEqual({ name: "Acme Reader", page_title: "Acme", favicon_url: "/acme.png" });
    expect(document.title).toBe("Acme");
    expect(document.querySelector<HTMLLinkElement>('link[rel="icon"]')?.getAttribute("href")).toBe("/acme.png");
  });

  it("falls back to the name for the title when page_title is blank", async () => {
    fetchMock.mockResolvedValueOnce(envelope({ name: "Acme Reader", page_title: "" }));
    await refreshBranding();
    expect(document.title).toBe("Acme Reader");
  });

  it.each([
    ["a non-2xx response", () => Promise.resolve(new Response("", { status: 500 }))],
    ["a network error", () => Promise.reject(new TypeError("offline"))],
  ])("keeps the current branding on %s", async (_label, respond) => {
    const before = get(branding);
    fetchMock.mockImplementationOnce(respond);
    await refreshBranding();
    expect(get(branding)).toEqual(before);
    expect(document.title).toBe("");
  });
});
