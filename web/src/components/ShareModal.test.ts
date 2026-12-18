import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach } from "vitest";
import type { ArticleView, User } from "../lib/types";

const { api } = vi.hoisted(() => ({
  api: { listUsers: vi.fn(), createShare: vi.fn() },
}));

vi.mock("../lib/api", async () => {
  const actual = await vi.importActual<typeof import("../lib/api")>("../lib/api");
  return { ...actual, api };
});

import ShareModal from "./ShareModal.svelte";
import { ApiError } from "../lib/api";
import { articles, user } from "../lib/stores";

const u = (id: number, username: string): User => ({ id, username, is_admin: false, settings_json: "{}", created_at: 0 });

function article(over: Partial<ArticleView> = {}): ArticleView {
  return {
    id: 42,
    feed_id: 1,
    guid: "g",
    title: "Big News",
    url: "https://x.test/big-news",
    fetched_at: 0,
    content_hash: "h",
    is_read: false,
    is_starred: false,
    is_later: false,
    dup_count: 0,
    ...over,
  };
}

const writeText = vi.fn();

beforeEach(() => {
  vi.clearAllMocks();
  user.set(u(1, "me"));
  articles.set({ items: [article()], loading: false, hasMore: false });
  api.listUsers.mockResolvedValue({ data: [u(1, "me"), u(2, "bob"), u(3, "carol")] });
  api.createShare.mockResolvedValue({ data: {} });
  writeText.mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
});

function setup() {
  const onClose = vi.fn();
  const r = render(ShareModal, { props: { articleId: 42, articleTitle: "Big News", onClose } });
  return { ...r, onClose };
}

describe("ShareModal — share with a user", () => {
  it("lists other users only, and requires a recipient before sending", async () => {
    const r = setup();
    const to = (await r.findByTestId("share-to")) as HTMLSelectElement;
    expect([...to.options].map((o) => o.textContent)).toEqual(["— pick a user —", "bob", "carol"]);
    expect(r.getByTestId("share-send")).toBeDisabled();
  });

  it("sends to the picked user with the trimmed note, shows Sent, then closes", async () => {
    const r = setup();
    await fireEvent.change(await r.findByTestId("share-to"), { target: { value: "3" } });
    await fireEvent.input(r.getByTestId("share-note"), { target: { value: "  worth a read  " } });
    await fireEvent.click(r.getByTestId("share-send"));

    expect(await r.findByText("Sent.")).toBeTruthy();
    expect(api.createShare).toHaveBeenCalledWith(42, 3, "worth a read");
    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalledTimes(1), { timeout: 2000 });
  });

  it("omits a blank note", async () => {
    const r = setup();
    await fireEvent.change(await r.findByTestId("share-to"), { target: { value: "2" } });
    await fireEvent.input(r.getByTestId("share-note"), { target: { value: "   " } });
    await fireEvent.click(r.getByTestId("share-send"));
    await vi.waitFor(() => expect(api.createShare).toHaveBeenCalledWith(42, 2, undefined));
  });

  it("shows the server error and stays open when sending fails", async () => {
    api.createShare.mockRejectedValue(new ApiError(404, "not_found", "user not found"));
    const r = setup();
    await fireEvent.change(await r.findByTestId("share-to"), { target: { value: "2" } });
    await fireEvent.click(r.getByTestId("share-send"));

    expect(await r.findByTestId("share-error")).toHaveTextContent("user not found");
    expect(r.queryByText("Sent.")).toBeNull();
    expect(r.getByTestId("share-send")).not.toBeDisabled();
    expect(r.onClose).not.toHaveBeenCalled();
  });

  it("says so when there is nobody else to share with", async () => {
    api.listUsers.mockResolvedValue({ data: [u(1, "me")] });
    const r = setup();
    expect(await r.findByText("No other users to share with.")).toBeTruthy();
  });

  it("shows the error when the user list can't load", async () => {
    api.listUsers.mockRejectedValue(new ApiError(403, "forbidden", "forbidden"));
    const r = setup();
    expect(await r.findByTestId("share-error")).toHaveTextContent("forbidden");
  });
});

describe("ShareModal — copy link", () => {
  it("copies the article URL when the tab opens", async () => {
    const r = setup();
    await fireEvent.click(r.getByTestId("share-tab-link"));
    expect(await r.findByTestId("share-link-msg")).toHaveTextContent("Link copied to clipboard");
    expect(writeText).toHaveBeenCalledWith("https://x.test/big-news");
    expect(r.getByTestId("share-link-input")).toHaveValue("https://x.test/big-news");
  });

  it("falls back to a manual-copy hint when the clipboard rejects", async () => {
    writeText.mockRejectedValue(new Error("denied"));
    const r = setup();
    await fireEvent.click(r.getByTestId("share-tab-link"));
    expect(await r.findByTestId("share-link-msg")).toHaveTextContent("Copy failed — please copy manually");
  });

  it("does not touch the clipboard when the article has no URL", async () => {
    articles.set({ items: [article({ url: undefined })], loading: false, hasMore: false });
    const r = setup();
    await fireEvent.click(r.getByTestId("share-tab-link"));
    expect(await r.findByTestId("share-link-msg")).toHaveTextContent("No URL to copy");
    expect(writeText).not.toHaveBeenCalled();
  });
});
