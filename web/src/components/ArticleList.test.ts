import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach } from "vitest";
import { get } from "svelte/store";
import ArticleList from "./ArticleList.svelte";
import { activeView, articles, selectedArticleId } from "../lib/stores";
import type { ArticleView } from "../lib/types";

const fetchMock = vi.fn();

function envelope(data: unknown) {
  return new Response(JSON.stringify({ data, meta: {} }), {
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

beforeEach(() => {
  fetchMock.mockReset();
  globalThis.fetch = fetchMock;
  selectedArticleId.set(null);
});

describe("ArticleList mark all read", () => {
  it("does not reload the old view into the list after the user switched views", async () => {
    activeView.set({ kind: "smart", view: "fresh" });
    articles.set({ items: [article({ id: 1, published_at: Date.now() / 1000 })], loading: false, hasMore: false });

    let resolveRead!: (r: Response) => void;
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url === "/api/articles/read") return new Promise<Response>((r) => (resolveRead = r));
      if (url.startsWith("/api/articles?view=fresh")) return Promise.resolve(envelope([article({ id: 3 })]));
      return Promise.resolve(envelope([]));
    });

    const { getByTestId } = render(ArticleList);
    await fireEvent.click(getByTestId("mark-all-read"));

    // While the mark-read request is in flight the user opens a feed.
    activeView.set({ kind: "feed", id: 2 });
    articles.set({ items: [article({ id: 20, feed_id: 2 })], loading: false, hasMore: false });

    resolveRead(envelope({ count: 1 }));
    await vi.waitFor(() =>
      expect(fetchMock.mock.calls.some(([u]) => String(u) === "/api/categories")).toBe(true),
    );
    const urls = fetchMock.mock.calls.map(([u]) => String(u));
    expect(urls.some((u) => u.startsWith("/api/articles?view=fresh"))).toBe(false);
    expect(get(articles).items.map((a) => a.id)).toEqual([20]);
  });
});
