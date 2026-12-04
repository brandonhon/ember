import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderFaviconWithDot } from "./favicon";

// jsdom neither loads images nor implements canvas, so both are faked: the
// Image stub settles on `src` assignment (failing for URLs containing
// "broken"), and the canvas prototype is spied per test. The module caches by
// URL, so every test uses its own base URL.

const loaded: string[] = [];
class FakeImage {
  crossOrigin = "";
  onload: (() => void) | null = null;
  onerror: ((e: unknown) => void) | null = null;
  set src(v: string) {
    loaded.push(v);
    queueMicrotask(() => (v.includes("broken") ? this.onerror?.(new Event("error")) : this.onload?.()));
  }
}

function fakeCtx() {
  return { drawImage: vi.fn(), beginPath: vi.fn(), arc: vi.fn(), fill: vi.fn(), fillStyle: "" };
}

let ctx: ReturnType<typeof fakeCtx>;

beforeEach(() => {
  loaded.length = 0;
  ctx = fakeCtx();
  vi.stubGlobal("Image", FakeImage);
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation((() => ctx) as never);
  vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockReturnValue("data:image/png;base64,AAA");
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("renderFaviconWithDot", () => {
  it("rasterizes the base icon and draws the halo + dot when asked", async () => {
    expect(await renderFaviconWithDot("/a.png", true)).toBe("data:image/png;base64,AAA");
    expect(loaded).toEqual(["/a.png"]);
    expect(ctx.drawImage).toHaveBeenCalledTimes(1);
    expect(ctx.arc).toHaveBeenCalledTimes(2);
    expect(ctx.fill).toHaveBeenCalledTimes(2);
  });

  it("draws no dot when dot is false", async () => {
    await renderFaviconWithDot("/b.png", false);
    expect(ctx.drawImage).toHaveBeenCalledTimes(1);
    expect(ctx.arc).not.toHaveBeenCalled();
  });

  it("caches per (url, dot) so a repeat call does not reload the image", async () => {
    await renderFaviconWithDot("/c.png", true);
    await renderFaviconWithDot("/c.png", true);
    expect(loaded).toEqual(["/c.png"]);
    await renderFaviconWithDot("/c.png", false);
    expect(loaded).toEqual(["/c.png", "/c.png"]);
  });

  it("falls back to the base URL when the image fails to load", async () => {
    expect(await renderFaviconWithDot("/broken.png", true)).toBe("/broken.png");
    expect(ctx.drawImage).not.toHaveBeenCalled();
  });

  it("falls back to the base URL when no 2D context is available", async () => {
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(null);
    expect(await renderFaviconWithDot("/d.png", true)).toBe("/d.png");
  });

  it("falls back on a tainted canvas and does not cache the failure", async () => {
    const toDataURL = vi.spyOn(HTMLCanvasElement.prototype, "toDataURL").mockImplementation(() => {
      throw new DOMException("tainted", "SecurityError");
    });
    expect(await renderFaviconWithDot("https://other.test/e.png", true)).toBe("https://other.test/e.png");

    toDataURL.mockReturnValue("data:image/png;base64,BBB");
    expect(await renderFaviconWithDot("https://other.test/e.png", true)).toBe("data:image/png;base64,BBB");
  });
});
