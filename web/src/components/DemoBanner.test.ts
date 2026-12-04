import { render } from "@testing-library/svelte";
import { describe, it, expect } from "vitest";
import DemoBanner from "./DemoBanner.svelte";
import { demoDate } from "../demo/demo";

describe("DemoBanner", () => {
  it("shows the freeze date when one is set", () => {
    demoDate.set("2026-11-30");
    const r = render(DemoBanner);
    expect(r.getByRole("note", { name: "Demo mode" })).toHaveTextContent("data frozen as of 2026-11-30");
    demoDate.set("");
  });

  it("omits the date when unknown", () => {
    const r = render(DemoBanner);
    const note = r.getByRole("note", { name: "Demo mode" });
    expect(note).toHaveTextContent("data frozen; changes reset on reload");
    expect(r.getByText(/Self-host/).closest("a")).toHaveAttribute("href", "/");
  });
});
