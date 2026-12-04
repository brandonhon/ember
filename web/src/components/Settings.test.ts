import { render } from "@testing-library/svelte";
import { describe, it, expect, vi } from "vitest";
import Settings from "./Settings.svelte";

describe("Settings pref rows", () => {
  it("renders label + hint, and omits the hint when none is given", () => {
    globalThis.fetch = vi.fn(() => new Promise<Response>(() => {}));
    const { container } = render(Settings, { props: { onClose: () => {} } });
    const rows = [...container.querySelectorAll(".pref-row")];
    const text = (r: Element) => r.querySelector(":scope > div:first-child");

    const email = rows.find((r) => r.querySelector(".pref-label")?.textContent === "Email address")!;
    expect(email.tagName).toBe("LABEL");
    // Same shape the hand-written rows had: <div><div.pref-label/><div.pref-hint/></div>
    expect([...text(email)!.children].map((c) => `${c.tagName}.${c.className.split(" ")[0]}`)).toEqual([
      "DIV.pref-label",
      "DIV.pref-hint",
    ]);
    expect(text(email)?.querySelector(".pref-hint")?.textContent).toBe(
      "Used for the daily digest and account contact. Leave blank to clear.",
    );
    expect(email.querySelector("input")).toBeTruthy();

    const confirm = rows.find((r) => r.querySelector(".pref-label")?.textContent === "Confirm new password")!;
    expect(text(confirm)?.children.length).toBe(1);
    expect(confirm.querySelector(".pref-hint")).toBeNull();
  });
});
