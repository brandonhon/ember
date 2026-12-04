<script lang="ts">
  import type { Snippet } from "svelte";

  // Shared shell for the small in-app dialogs: dimmed backdrop (click to
  // close), titled card, × button. role="dialog" aria-modal="true" is what
  // keyboard.ts checks to suppress global shortcuts while a dialog is open.
  let { title, titleId, testid, width, onClose, children }: {
    title: string;
    titleId: string;
    testid: string;
    width: number;
    onClose: () => void;
    children: Snippet;
  } = $props();
</script>

<div class="backdrop" role="dialog" aria-modal="true" aria-labelledby={titleId} onclick={onClose} data-testid={testid}>
  <div class="modal" style="width: min({width}px, 95vw)" onclick={(e) => e.stopPropagation()}>
    <header>
      <h2 id={titleId}>{title}</h2>
      <button class="close" onclick={onClose} aria-label="Close">×</button>
    </header>
    {@render children()}
  </div>
</div>

<style>
  .backdrop {
    position: fixed; inset: 0;
    background: rgba(0, 0, 0, 0.45);
    display: flex; align-items: flex-start; justify-content: center;
    padding-top: 5rem; z-index: 100;
  }
  .modal {
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 8px;
    padding: 1.25rem 1.5rem;
    color: var(--text);
  }
  header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 0.5rem; }
  h2 { margin: 0; font-family: "Fraunces", serif; }
  .close { background: transparent; border: 0; font-size: 1.5rem; cursor: pointer; color: var(--muted); }
</style>
