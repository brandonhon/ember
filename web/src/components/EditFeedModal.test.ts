import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi } from "vitest";
import EditFeedModal from "./EditFeedModal.svelte";
import type { Category, FeedWithCounts } from "../lib/types";

function feedRow(over: Partial<FeedWithCounts> = {}): FeedWithCounts {
  return {
    id: 1,
    url: "https://x.test/feed",
    title: "Example Feed",
    fetch_interval: 1800,
    error_count: 0,
    created_at: 0,
    subscription_id: 7,
    muted: false,
    summarize: true,
    summarize_mode: "",
    position: 0,
    unread: 0,
    ...over,
  };
}

const categories: Category[] = [
  { id: 3, user_id: 1, name: "Tech", position: 0, created_at: 0 },
  { id: 5, user_id: 1, name: "News", position: 1, created_at: 0 },
];

function setup(feed: FeedWithCounts, onSave = vi.fn().mockResolvedValue(undefined)) {
  const onClose = vi.fn();
  const r = render(EditFeedModal, { props: { feed, categories, onSave, onClose } });
  return { ...r, onSave, onClose };
}

describe("EditFeedModal", () => {
  it("seeds the form from the subscription, preferring the title override", () => {
    const r = setup(feedRow({ title_override: "My Name", category_id: 5 }));
    expect(r.getByTestId("edit-feed-title-input")).toHaveValue("My Name");
    expect((r.getByTestId("edit-feed-folder") as HTMLSelectElement).selectedOptions[0].textContent).toBe("News");
    expect(r.getByTestId("edit-feed-url")).toHaveValue("https://x.test/feed");
  });

  it("sends an empty patch when nothing changed, then closes", async () => {
    const r = setup(feedRow({ category_id: 3 }));
    await fireEvent.click(r.getByTestId("edit-feed-save"));
    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalledTimes(1));
    expect(r.onSave).toHaveBeenCalledWith({});
  });

  it("sends only the changed fields, trimmed", async () => {
    const r = setup(feedRow());
    await fireEvent.input(r.getByTestId("edit-feed-title-input"), { target: { value: "  Renamed  " } });
    await fireEvent.change(r.getByTestId("edit-feed-folder"), { target: { value: "3" } });
    await fireEvent.input(r.getByTestId("edit-feed-url"), { target: { value: " https://y.test/rss " } });
    await fireEvent.click(r.getByTestId("edit-feed-save"));

    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalled());
    expect(r.onSave).toHaveBeenCalledWith({
      title_override: "Renamed",
      category_id: 3,
      url: "https://y.test/rss",
    });
  });

  it("moving to 'No folder' sends clear_category, never category_id 0", async () => {
    const r = setup(feedRow({ category_id: 3 }));
    await fireEvent.change(r.getByTestId("edit-feed-folder"), { target: { value: "0" } });
    await fireEvent.click(r.getByTestId("edit-feed-save"));

    await vi.waitFor(() => expect(r.onSave).toHaveBeenCalled());
    expect(r.onSave).toHaveBeenCalledWith({ clear_category: true });
  });

  it("ignores a blanked URL rather than sending an empty one", async () => {
    const r = setup(feedRow());
    await fireEvent.input(r.getByTestId("edit-feed-url"), { target: { value: "   " } });
    await fireEvent.click(r.getByTestId("edit-feed-save"));
    await vi.waitFor(() => expect(r.onSave).toHaveBeenCalledWith({}));
  });

  it("shows the save error and stays open with the form re-enabled", async () => {
    const onSave = vi.fn().mockRejectedValue(new Error("you're already subscribed to that feed"));
    const r = setup(feedRow(), onSave);
    await fireEvent.input(r.getByTestId("edit-feed-url"), { target: { value: "https://dupe.test/feed" } });
    await fireEvent.click(r.getByTestId("edit-feed-save"));

    expect(await r.findByTestId("edit-feed-error")).toHaveTextContent("you're already subscribed to that feed");
    expect(r.onClose).not.toHaveBeenCalled();
    expect(r.getByTestId("edit-feed-save")).not.toBeDisabled();
    expect(r.getByTestId("edit-feed-url")).toHaveValue("https://dupe.test/feed");
  });

  it("disables the form while saving", async () => {
    let finish!: () => void;
    const onSave = vi.fn(() => new Promise<void>((res) => (finish = res)));
    const r = setup(feedRow(), onSave);
    await fireEvent.click(r.getByTestId("edit-feed-save"));

    expect(r.getByTestId("edit-feed-save")).toHaveTextContent("Saving…");
    expect(r.getByTestId("edit-feed-save")).toBeDisabled();
    expect(r.getByTestId("edit-feed-title-input")).toBeDisabled();
    finish();
    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalled());
  });
});
