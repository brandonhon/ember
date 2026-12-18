import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach } from "vitest";
import Reader from "./Reader.svelte";
import { articles, selectedArticleId } from "../lib/stores";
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
    is_read: true,
    is_starred: false,
    is_later: false,
    dup_count: 0,
    ...over,
  };
}

let pendingMutation: (r: Response) => void;

beforeEach(() => {
  fetchMock.mockReset();
  fetchMock.mockImplementation((input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (url.startsWith("/api/articles/1/tags") && method !== "GET") {
      return new Promise<Response>((r) => (pendingMutation = r));
    }
    if (url === "/api/articles/1/tags") return Promise.resolve(envelope(["one"]));
    if (url === "/api/articles/2/tags") return Promise.resolve(envelope(["two"]));
    return Promise.resolve(envelope([]));
  });
  globalThis.fetch = fetchMock;
  articles.set({
    items: [article({ id: 1, title: "First" }), article({ id: 2, guid: "g2", title: "Second" })],
    loading: false,
    hasMore: false,
  });
  selectedArticleId.set(1);
});

// A tag add/remove response carries the tag list of the article it was sent
// for; if the user opened another article meanwhile it must not replace the
// newly opened article's tags.
describe("Reader tag mutations", () => {
  it("an add-tag response for the previous article does not overwrite the open one's tags", async () => {
    const { findByText, getByTestId, queryByText } = render(Reader);
    await findByText("#one");
    const input = getByTestId("tag-input") as HTMLInputElement;
    await fireEvent.input(input, { target: { value: "late" } });
    await fireEvent.keyDown(input, { key: "Enter" });
    await vi.waitFor(() => expect(pendingMutation).toBeTypeOf("function"));

    selectedArticleId.set(2);
    await findByText("#two");
    pendingMutation(envelope(["one", "late"]));
    await new Promise((r) => setTimeout(r, 0));
    await Promise.resolve();
    expect(queryByText("#late")).toBeNull();
    expect(queryByText("#two")).not.toBeNull();
  });

  it("a remove-tag response for the previous article does not overwrite the open one's tags", async () => {
    const { findByText, getByLabelText, queryByText } = render(Reader);
    await findByText("#one");
    await fireEvent.click(getByLabelText("Remove tag one"));
    await vi.waitFor(() => expect(pendingMutation).toBeTypeOf("function"));

    selectedArticleId.set(2);
    await findByText("#two");
    pendingMutation(envelope([]));
    await new Promise((r) => setTimeout(r, 0));
    await Promise.resolve();
    expect(queryByText("#two")).not.toBeNull();
  });
});
