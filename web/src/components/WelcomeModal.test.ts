import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi, afterEach } from "vitest";
import WelcomeModal from "./WelcomeModal.svelte";

afterEach(() => {
  location.hash = "";
});

describe("WelcomeModal", () => {
  it("routes 'Browse starter packs' to the Settings starter section and closes", async () => {
    const onClose = vi.fn();
    const opened: unknown[] = [];
    const listener = (e: Event) => opened.push((e as CustomEvent).detail);
    window.addEventListener("ember:open-settings", listener);
    const r = render(WelcomeModal, { props: { onClose } });

    await fireEvent.click(r.getByTestId("welcome-browse"));
    window.removeEventListener("ember:open-settings", listener);

    expect(location.hash).toBe("#starter");
    expect(opened).toEqual(["starter"]);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("links to the docs in a new tab", () => {
    const r = render(WelcomeModal, { props: { onClose: vi.fn() } });
    const a = r.getByTestId("welcome-docs");
    expect(a).toHaveAttribute("href", "https://ember-rss.com/getting-started");
    expect(a).toHaveAttribute("target", "_blank");
  });

  it("closes on Escape, ×, and backdrop — not on clicks inside the card", async () => {
    const onClose = vi.fn();
    const r = render(WelcomeModal, { props: { onClose } });
    await fireEvent.click(r.getByText(/Ember is your self-hosted reader/));
    expect(onClose).not.toHaveBeenCalled();
    await fireEvent.keyDown(window, { key: "Escape" });
    await fireEvent.click(r.getByLabelText("Close"));
    await fireEvent.click(r.getByTestId("welcome-modal"));
    expect(onClose).toHaveBeenCalledTimes(3);
  });

  it("stops listening for Escape once unmounted", async () => {
    const onClose = vi.fn();
    const r = render(WelcomeModal, { props: { onClose } });
    r.unmount();
    await fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).not.toHaveBeenCalled();
  });
});
