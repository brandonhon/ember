import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach } from "vitest";
import TopBar from "./TopBar.svelte";

const fetchMock = vi.fn();

function envelope(data: unknown) {
  return new Response(JSON.stringify({ data, meta: {} }), {
    status: 200,
    headers: { "Content-Type": "application/json" },
  });
}

const hits = (prefix: string, from: number, n: number) =>
  Array.from({ length: n }, (_, i) => ({ id: from + i, title: `${prefix} ${from + i}` }));

let resolveMore: ((r: Response) => void) | undefined;

beforeEach(() => {
  resolveMore = undefined;
  fetchMock.mockReset();
  fetchMock.mockImplementation((input: RequestInfo | URL) => {
    const url = String(input);
    if (url.startsWith("/api/search?q=foo") && url.includes("offset=6")) {
      return new Promise<Response>((r) => (resolveMore = r));
    }
    if (url.startsWith("/api/search?q=foo")) return Promise.resolve(envelope(hits("foo", 1, 6)));
    if (url.startsWith("/api/search?q=bar")) return Promise.resolve(envelope(hits("bar", 100, 2)));
    return Promise.resolve(envelope([]));
  });
  globalThis.fetch = fetchMock;
});

describe("TopBar typeahead Load more", () => {
  it("appends the next page for the current query", async () => {
    const { getByTestId, findByText, findByTestId } = render(TopBar, {
      props: { onOpenSettings: () => {} },
    });
    await fireEvent.input(getByTestId("search-input"), { target: { value: "foo" } });
    await findByText("foo 1", {}, { timeout: 2000 });
    await fireEvent.click(await findByTestId("search-load-more"));
    await vi.waitFor(() => expect(resolveMore).toBeTypeOf("function"));
    resolveMore!(envelope(hits("foo", 7, 2)));
    await findByText("foo 8");
  });

  it("does not append the previous query's next page after the query changed", async () => {
    const { getByTestId, findByText, findByTestId, queryByText } = render(TopBar, {
      props: { onOpenSettings: () => {} },
    });
    const input = getByTestId("search-input");
    await fireEvent.input(input, { target: { value: "foo" } });
    await findByText("foo 1", {}, { timeout: 2000 });
    await fireEvent.click(await findByTestId("search-load-more"));
    await vi.waitFor(() => expect(resolveMore).toBeTypeOf("function"));

    await fireEvent.input(input, { target: { value: "bar" } });
    await findByText("bar 100", {}, { timeout: 2000 });

    resolveMore!(envelope(hits("foo", 7, 6)));
    await new Promise((r) => setTimeout(r, 0));
    expect(queryByText("foo 7")).toBeNull();
    expect(queryByText("bar 101")).not.toBeNull();
  });
});
