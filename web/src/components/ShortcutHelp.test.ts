import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi } from "vitest";
import ShortcutHelp from "./ShortcutHelp.svelte";

describe("ShortcutHelp", () => {
  it("lists the keyboard shortcuts", () => {
    const r = render(ShortcutHelp, { props: { onClose: vi.fn() } });
    const rows = [...r.getByTestId("shortcut-help").querySelectorAll("tr")].map((tr) =>
      [...tr.querySelectorAll("td")].map((td) => td.textContent),
    );
    expect(rows).toContainEqual(["j", "Next article"]);
    expect(rows).toContainEqual(["/", "Focus the search bar"]);
    expect(rows).toHaveLength(9);
  });

  it("closes on Escape but ignores other keys", async () => {
    const onClose = vi.fn();
    render(ShortcutHelp, { props: { onClose } });
    await fireEvent.keyDown(window, { key: "j" });
    expect(onClose).not.toHaveBeenCalled();
    await fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
