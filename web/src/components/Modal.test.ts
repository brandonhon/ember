import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi } from "vitest";
import { createRawSnippet } from "svelte";
import Modal from "./Modal.svelte";

function setup() {
  const onClose = vi.fn();
  const children = createRawSnippet(() => ({
    render: () => `<p data-testid="modal-body">Body</p>`,
  }));
  const r = render(Modal, {
    props: { title: "Edit feed", titleId: "t-id", testid: "m", width: 440, onClose, children },
  });
  return { ...r, onClose };
}

describe("Modal", () => {
  it("renders an aria-modal dialog labelled by its title", () => {
    const { getByTestId, getByRole } = setup();
    const dlg = getByTestId("m");
    expect(dlg.getAttribute("role")).toBe("dialog");
    expect(dlg.getAttribute("aria-modal")).toBe("true");
    expect(dlg.getAttribute("aria-labelledby")).toBe("t-id");
    expect(getByRole("heading").id).toBe("t-id");
    expect(getByRole("heading").textContent).toBe("Edit feed");
    expect(getByTestId("modal-body")).toBeTruthy();
  });

  it("closes on backdrop click and the × button, not on clicks inside the card", async () => {
    const { getByTestId, getByLabelText, onClose } = setup();
    await fireEvent.click(getByTestId("modal-body"));
    expect(onClose).not.toHaveBeenCalled();
    await fireEvent.click(getByLabelText("Close"));
    expect(onClose).toHaveBeenCalledTimes(1);
    await fireEvent.click(getByTestId("m"));
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
