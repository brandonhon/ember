import { render, fireEvent, within } from "@testing-library/svelte";
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import type { Filter } from "../lib/types";

const { api } = vi.hoisted(() => ({
  api: {
    listFilters: vi.fn(),
    createFilter: vi.fn(),
    updateFilter: vi.fn(),
    deleteFilter: vi.fn(),
    previewFilter: vi.fn(),
    exportFilters: vi.fn(),
    importFilters: vi.fn(),
  },
}));

vi.mock("../lib/api", async () => {
  const actual = await vi.importActual<typeof import("../lib/api")>("../lib/api");
  return { ...actual, api };
});

import FilterManager from "./FilterManager.svelte";
import { ApiError } from "../lib/api";

function filterRow(over: Partial<Filter> = {}): Filter {
  return {
    id: 4,
    user_id: 1,
    name: "No crypto",
    match_json: JSON.stringify({ field: "title", op: "contains", value: "crypto", case_sensitive: false }),
    action: "mark_read",
    enabled: true,
    created_at: 0,
    priority: 50,
    action_value: "",
    ...over,
  };
}

beforeEach(() => {
  vi.clearAllMocks();
  api.listFilters.mockResolvedValue({ data: [filterRow()] });
  api.createFilter.mockResolvedValue({ data: filterRow({ id: 9 }) });
  api.updateFilter.mockResolvedValue({ data: undefined });
  api.deleteFilter.mockResolvedValue({ data: undefined });
});

afterEach(() => {
  vi.restoreAllMocks();
});

function setup() {
  const onClose = vi.fn();
  const r = render(FilterManager, { props: { onClose } });
  return { ...r, onClose };
}

const input = (el: HTMLElement, value: string) => fireEvent.input(el, { target: { value } });
const change = (el: HTMLElement, value: string) => fireEvent.change(el, { target: { value } });

describe("FilterManager — list", () => {
  it("loads and describes the user's filters", async () => {
    const r = setup();
    const row = await r.findByTestId("filter-row-4");
    expect(row).toHaveTextContent("No crypto");
    expect(row).toHaveTextContent('title contains "crypto"');
    expect(row).toHaveTextContent("→ mark_read");
    expect(within(row).getByText("Disable")).toBeTruthy();
  });

  it("shows the empty state", async () => {
    api.listFilters.mockResolvedValue({ data: [] });
    const r = setup();
    expect(await r.findByText("No filters yet.")).toBeTruthy();
  });

  it("shows the load error", async () => {
    api.listFilters.mockRejectedValue(new ApiError(500, "internal", "db is down"));
    const r = setup();
    expect(await r.findByTestId("filter-error")).toHaveTextContent("db is down");
  });
});

describe("FilterManager — create / edit", () => {
  it("rejects a draft with no name or value without calling the API", async () => {
    const r = setup();
    await r.findByTestId("filter-row-4");
    await fireEvent.click(r.getByTestId("filter-save"));
    expect(r.getByTestId("filter-error")).toHaveTextContent("name and value required");
    expect(api.createFilter).not.toHaveBeenCalled();
  });

  it("creates a filter with the exact payload, then reloads and resets the form", async () => {
    const r = setup();
    await r.findByTestId("filter-row-4");

    await input(r.getByTestId("filter-name"), "  Newsletters  ");
    await change(r.getByTestId("filter-field"), "author");
    await input(r.getByTestId("filter-value"), "substack");
    await change(r.getByTestId("filter-action"), "tag");
    await input(r.getByTestId("filter-action-value"), " news ");
    await input(r.getByTestId("filter-priority"), "10");
    await fireEvent.click(r.getByTestId("filter-save"));

    await vi.waitFor(() => expect(api.listFilters).toHaveBeenCalledTimes(2));
    expect(api.createFilter).toHaveBeenCalledWith({
      name: "Newsletters",
      match_json: JSON.stringify({ field: "author", op: "contains", value: "substack", case_sensitive: false }),
      action: "tag",
      enabled: true,
      priority: 10,
      action_value: "news",
    });
    expect(api.updateFilter).not.toHaveBeenCalled();
    expect(r.getByTestId("filter-name")).toHaveValue("");
    expect(r.getByTestId("filter-save")).toHaveTextContent("Add filter");
  });

  it("edits an existing filter via PATCH on its id", async () => {
    const r = setup();
    const row = await r.findByTestId("filter-row-4");
    await fireEvent.click(within(row).getByText("Edit"));

    expect(r.getByTestId("filter-name")).toHaveValue("No crypto");
    expect(r.getByTestId("filter-value")).toHaveValue("crypto");
    expect(r.getByTestId("filter-priority")).toHaveValue(50);
    expect(r.getByTestId("filter-save")).toHaveTextContent("Save changes");

    await input(r.getByTestId("filter-name"), "No crypto or NFTs");
    await input(r.getByTestId("filter-value"), "crypto, nft");
    await fireEvent.click(r.getByTestId("filter-save"));

    await vi.waitFor(() =>
      expect(api.updateFilter).toHaveBeenCalledWith(4, {
        name: "No crypto or NFTs",
        match_json: JSON.stringify({ field: "title", op: "contains", value: "crypto, nft", case_sensitive: false }),
        action: "mark_read",
        enabled: true,
        priority: 50,
        action_value: "",
      }),
    );
    expect(api.createFilter).not.toHaveBeenCalled();
  });

  it("keeps the draft and shows the server error when save fails", async () => {
    api.createFilter.mockRejectedValue(new ApiError(400, "bad_request", "invalid regex"));
    const r = setup();
    await r.findByTestId("filter-row-4");
    await input(r.getByTestId("filter-name"), "Bad");
    await input(r.getByTestId("filter-value"), "(");
    await fireEvent.click(r.getByTestId("filter-save"));

    expect(await r.findByTestId("filter-error")).toHaveTextContent("invalid regex");
    expect(r.getByTestId("filter-name")).toHaveValue("Bad");
  });

  it("toggles enabled and deletes from the row", async () => {
    const r = setup();
    const row = await r.findByTestId("filter-row-4");

    await fireEvent.click(within(row).getByText("Disable"));
    await vi.waitFor(() => expect(api.updateFilter).toHaveBeenCalledWith(4, { enabled: false }));

    api.listFilters.mockResolvedValue({ data: [] });
    await fireEvent.click(within(r.getByTestId("filter-row-4")).getByText("Delete"));
    await vi.waitFor(() => expect(api.deleteFilter).toHaveBeenCalledWith(4));
    expect(await r.findByText("No filters yet.")).toBeTruthy();
  });

  it("shows the error when delete fails and keeps the row", async () => {
    api.deleteFilter.mockRejectedValue(new ApiError(404, "not_found", "filter not found"));
    const r = setup();
    const row = await r.findByTestId("filter-row-4");
    await fireEvent.click(within(row).getByText("Delete"));
    expect(await r.findByTestId("filter-error")).toHaveTextContent("filter not found");
    expect(r.getByTestId("filter-row-4")).toBeTruthy();
  });
});

describe("FilterManager — preview", () => {
  it("asks for a value before previewing", async () => {
    const r = setup();
    await fireEvent.click(r.getByTestId("filter-preview"));
    expect(r.getByText("value required to preview")).toBeTruthy();
    expect(api.previewFilter).not.toHaveBeenCalled();
  });

  it("previews the current match over 7 days and clears when the match changes", async () => {
    api.previewFilter.mockResolvedValue({ data: { count: 3 } });
    const r = setup();
    await input(r.getByTestId("filter-value"), "rust");
    await fireEvent.click(r.getByTestId("filter-preview"));

    expect(await r.findByTestId("filter-preview-result")).toHaveTextContent("Would match 3 articles");
    expect(api.previewFilter).toHaveBeenCalledWith(
      JSON.stringify({ field: "title", op: "contains", value: "rust", case_sensitive: false }),
      7,
    );

    await input(r.getByTestId("filter-value"), "go");
    expect(r.queryByTestId("filter-preview-result")).toBeNull();
  });

  it("drops a preview result that arrives after the match was edited", async () => {
    let resolve!: (v: unknown) => void;
    api.previewFilter.mockReturnValue(new Promise((res) => (resolve = res)));
    const r = setup();
    await input(r.getByTestId("filter-value"), "rust");
    await fireEvent.click(r.getByTestId("filter-preview"));
    await input(r.getByTestId("filter-value"), "rustlang");

    resolve({ data: { count: 99 } });
    await vi.waitFor(() => expect(r.getByTestId("filter-preview")).not.toBeDisabled());
    expect(r.queryByTestId("filter-preview-result")).toBeNull();
  });
});

describe("FilterManager — import / export", () => {
  function pick(r: ReturnType<typeof setup>, contents: string) {
    const el = r.getByTestId("filters-import-input") as HTMLInputElement;
    const file = new File([contents], "filters.json", { type: "application/json" });
    Object.defineProperty(el, "files", { value: [file], configurable: true });
    return fireEvent.change(el);
  }

  it("imports a backup file and reports the counts", async () => {
    api.importFilters.mockResolvedValue({ data: { imported: 2, skipped: 1 } });
    const r = setup();
    await r.findByTestId("filter-row-4");
    const bundle = { version: 1, filters: [] };
    await pick(r, JSON.stringify(bundle));

    expect(await r.findByTestId("filters-notice")).toHaveTextContent("Imported 2 filters, skipped 1.");
    expect(api.importFilters).toHaveBeenCalledWith(bundle);
    expect(api.listFilters).toHaveBeenCalledTimes(2);
  });

  it("rejects a file that is not JSON without calling the API", async () => {
    const r = setup();
    await pick(r, "not json");
    expect(await r.findByTestId("filter-error")).toHaveTextContent(
      "Couldn't read that file — is it a valid filters backup?",
    );
    expect(api.importFilters).not.toHaveBeenCalled();
  });

  it("downloads the export as ember-filters.json", async () => {
    api.exportFilters.mockResolvedValue(new Response("{}", { status: 200 }));
    const createURL = vi.fn(() => "blob:x");
    const revokeURL = vi.fn();
    Object.assign(URL, { createObjectURL: createURL, revokeObjectURL: revokeURL });
    const clicked: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.download);
    });

    const r = setup();
    await fireEvent.click(r.getByTestId("filters-export"));
    await vi.waitFor(() => expect(clicked).toEqual(["ember-filters.json"]));
    expect(revokeURL).toHaveBeenCalledWith("blob:x");
  });

  it("shows an error when the export request fails", async () => {
    api.exportFilters.mockResolvedValue(new Response("", { status: 500 }));
    const r = setup();
    await fireEvent.click(r.getByTestId("filters-export"));
    expect(await r.findByTestId("filter-error")).toHaveTextContent("export failed");
  });
});

describe("FilterManager — close", () => {
  it("closes on the × button and backdrop, not on clicks inside the card", async () => {
    const r = setup();
    await fireEvent.click(r.getByTestId("filter-name"));
    expect(r.onClose).not.toHaveBeenCalled();
    await fireEvent.click(r.getByLabelText("Close"));
    await fireEvent.click(r.getByTestId("filter-manager"));
    expect(r.onClose).toHaveBeenCalledTimes(2);
  });
});
