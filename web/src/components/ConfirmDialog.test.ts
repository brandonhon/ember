import { render, fireEvent } from "@testing-library/svelte";
import { describe, it, expect, vi } from "vitest";
import ConfirmDialog from "./ConfirmDialog.svelte";

function setup(busy = false) {
  const onConfirm = vi.fn();
  const onCancel = vi.fn();
  const r = render(ConfirmDialog, { props: { message: "Delete?", busy, onConfirm, onCancel } });
  return { ...r, onConfirm, onCancel };
}

describe("ConfirmDialog Enter key", () => {
  it("confirms on Enter when focus is not on a button", async () => {
    const { onConfirm } = setup();
    await fireEvent.keyDown(window, { key: "Enter" });
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });

  it("does not confirm when Enter lands on the focused Cancel button", async () => {
    const { getByTestId, onConfirm } = setup();
    await fireEvent.keyDown(getByTestId("confirm-cancel"), { key: "Enter" });
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it("does not confirm while busy", async () => {
    const { onConfirm } = setup(true);
    await fireEvent.keyDown(window, { key: "Enter" });
    expect(onConfirm).not.toHaveBeenCalled();
  });
});
