import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi } from "vitest";
import FeedPickerModal from "./FeedPickerModal.svelte";
import type { DiscoveredFeed } from "../lib/types";

const discovered: DiscoveredFeed[] = [
  { url: "https://x.test/rss", title: "Posts", type: "rss" },
  { url: "https://x.test/comments.atom", title: "  ", type: "atom" },
  { url: "https://x.test/podcast", title: "Podcast", type: "" },
];

function setup(onAdd = vi.fn().mockResolvedValue(undefined)) {
  const onClose = vi.fn();
  const r = render(FeedPickerModal, { props: { feeds: discovered, onAdd, onClose } });
  const boxes = () => r.getAllByTestId("feed-picker-item").map((l) => l.querySelector("input") as HTMLInputElement);
  return { ...r, onAdd, onClose, boxes };
}

describe("FeedPickerModal", () => {
  it("lists every discovered feed, all pre-selected, with a URL fallback for blank titles", () => {
    const r = setup();
    const items = r.getAllByTestId("feed-picker-item");
    expect(items).toHaveLength(3);
    expect(items[0]).toHaveTextContent("Posts");
    expect(items[0]).toHaveTextContent("rss");
    expect(items[1].querySelector(".feed-title")).toHaveTextContent("https://x.test/comments.atom");
    expect(r.boxes().every((b) => b.checked)).toBe(true);
    expect(r.getByTestId("feed-picker-add")).toHaveTextContent("Add 3 feeds");
  });

  it("adds only the checked feeds, in list order, then closes", async () => {
    const r = setup();
    await fireEvent.click(r.boxes()[1]);
    expect(r.getByTestId("feed-picker-add")).toHaveTextContent("Add 2 feeds");
    await fireEvent.click(r.getByTestId("feed-picker-add"));

    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalledTimes(1));
    expect(r.onAdd).toHaveBeenCalledWith(["https://x.test/rss", "https://x.test/podcast"]);
  });

  it("disables Add when nothing is selected", async () => {
    const r = setup();
    for (const b of r.boxes()) await fireEvent.click(b);
    expect(r.getByTestId("feed-picker-add")).toBeDisabled();
    await fireEvent.click(r.boxes()[2]);
    expect(r.getByTestId("feed-picker-add")).toHaveTextContent("Add 1 feed");
    expect(r.getByTestId("feed-picker-add")).not.toBeDisabled();
  });

  it("on a partial failure shows the error, stays open and keeps the selection for a retry", async () => {
    const onAdd = vi.fn().mockRejectedValue(new Error("https://x.test/podcast: upstream returned 502"));
    const r = setup(onAdd);
    await fireEvent.click(r.getByTestId("feed-picker-add"));

    expect(await r.findByTestId("feed-picker-error")).toHaveTextContent("upstream returned 502");
    expect(r.onClose).not.toHaveBeenCalled();
    expect(r.boxes().every((b) => b.checked && !b.disabled)).toBe(true);
    expect(r.getByTestId("feed-picker-add")).toHaveTextContent("Add 3 feeds");

    onAdd.mockResolvedValue(undefined);
    await fireEvent.click(r.boxes()[2]);
    await fireEvent.click(r.getByTestId("feed-picker-add"));
    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalled());
    expect(onAdd).toHaveBeenLastCalledWith(["https://x.test/rss", "https://x.test/comments.atom"]);
    expect(r.queryByTestId("feed-picker-error")).toBeNull();
  });

  it("locks the checkboxes while adding", async () => {
    let finish!: () => void;
    const r = setup(vi.fn(() => new Promise<void>((res) => (finish = res))));
    await fireEvent.click(r.getByTestId("feed-picker-add"));
    expect(r.getByTestId("feed-picker-add")).toHaveTextContent("Adding…");
    expect(r.boxes().every((b) => b.disabled)).toBe(true);
    finish();
    await vi.waitFor(() => expect(r.onClose).toHaveBeenCalled());
  });
});
