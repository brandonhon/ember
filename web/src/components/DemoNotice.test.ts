import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect } from "vitest";
import DemoNotice from "./DemoNotice.svelte";
import { demoNotice } from "../demo/demo";

describe("DemoNotice", () => {
  it("renders only while demoNotice is set, and 'Keep exploring' dismisses it", async () => {
    const r = render(DemoNotice);
    expect(r.queryByRole("dialog")).toBeNull();

    demoNotice.set(true);
    expect(await r.findByRole("dialog", { name: "Demo notice" })).toHaveTextContent("This is a live demo");

    await fireEvent.click(r.getByText("Keep exploring"));
    expect(r.queryByRole("dialog")).toBeNull();
  });
});
