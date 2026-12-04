// Demo-mode flags shared by the app's components. Kept free of the demo seed
// data so importing it costs nothing in production; the fetch shim itself
// (./shim.ts) is loaded on demand by main.ts in demo builds only.

import { writable } from "svelte/store";

export const DEMO: boolean = import.meta.env.VITE_DEMO_MODE === "1";

// Drives the "this is a demo site" modal (DemoNotice.svelte). Fired by the
// shim when a write that can't persist is attempted, and directly by
// components for actions that bypass fetch (e.g. the OPML export navigation).
export const demoNotice = writable(false);
export function notifyDemoBlocked(): void {
  if (DEMO) demoNotice.set(true);
}

// Build-time stamp shown in the banner. installDemo() falls back to the seed's
// captured date when VITE_DEMO_DATE isn't set.
export const demoDate = writable<string>((import.meta.env.VITE_DEMO_DATE as string) || "");
