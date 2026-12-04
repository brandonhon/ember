<script lang="ts">
  import {
    activeView,
    boards,
    categories,
    feeds,
    totalUnread,
    smartCounts,
    loadArticles,
    refreshSidebar,
    savedSearches,
    summariesEnabled,
  } from "../lib/stores";
  import { api } from "../lib/api";
  import { errMessage } from "../lib/action.svelte";
  import type { Board, DiscoveredFeed, FeedWithCounts } from "../lib/types";
  import ConfirmDialog from "./ConfirmDialog.svelte";
  import FeedPickerModal from "./FeedPickerModal.svelte";
  import EditFeedModal from "./EditFeedModal.svelte";

  import { onMount, onDestroy } from "svelte";
  import { get } from "svelte/store";

  // The feed currently open in the edit modal (null = closed).
  let editingFeed = $state<FeedWithCounts | null>(null);
  async function saveFeedEdit(req: { title_override?: string; category_id?: number; clear_category?: boolean; url?: string }): Promise<void> {
    if (!editingFeed) return;
    await api.updateFeed(editingFeed.subscription_id, req);
    await refreshSidebar();
  }

  // Confirmation modal state. Set to an object to open the dialog; the
  // onConfirm callback runs the destructive action, and we clear state when
  // it returns. Replaces window.confirm().
  type ConfirmReq = {
    title?: string;
    message: string;
    confirmLabel?: string;
    destructive?: boolean;
    run: () => Promise<void> | void;
  };
  let confirmReq = $state<ConfirmReq | null>(null);
  let confirmBusy = $state(false);
  async function runConfirm() {
    if (!confirmReq || confirmBusy) return;
    confirmBusy = true;
    try {
      await confirmReq.run();
      confirmReq = null;
    } finally {
      confirmBusy = false;
    }
  }

  // Folder collapse state, persisted to localStorage so it survives reloads.
  const COLLAPSE_KEY = "ember:folders-collapsed";
  const UNCAT_KEY = "ember:uncat-collapsed";
  function loadCollapsed(): Record<number, boolean> {
    try {
      return JSON.parse(localStorage.getItem(COLLAPSE_KEY) || "{}") as Record<number, boolean>;
    } catch {
      return {};
    }
  }
  let collapsedCategories = $state<Record<number, boolean>>(loadCollapsed());
  let collapsedUncategorized = $state(localStorage.getItem(UNCAT_KEY) === "1");
  $effect(() => {
    try { localStorage.setItem(COLLAPSE_KEY, JSON.stringify(collapsedCategories)); } catch { /* quota / private mode */ }
  });
  $effect(() => {
    try { localStorage.setItem(UNCAT_KEY, collapsedUncategorized ? "1" : "0"); } catch { /* quota / private mode */ }
  });
  // The category a dragged feed is hovering over (for the drop highlight).
  // 0 = the Uncategorized folder. null = not dragging onto a folder.
  let feedDropCat = $state<number | null>(null);
  let addFormOpen = $state(false);
  // Cursor jumps into the URL field the moment the add-feed form expands —
  // saves a click for the common case (user clicked "Add feed" because
  // they want to paste a URL right now).
  let addFeedInputEl: HTMLInputElement | undefined = $state();
  $effect(() => { if (addFormOpen) addFeedInputEl?.focus(); });
  let addingFeed = $state(false);
  let newFeedURL = $state("");
  // Folder the new feed lands in. 0 = no folder, matching EditFeedModal.
  let newFeedCategory = $state(0);
  let addError = $state("");
  // When a site advertises more than one feed, hold the candidates here to
  // open the picker modal instead of subscribing immediately.
  let pickerFeeds = $state<DiscoveredFeed[] | null>(null);
  let newBoardName = $state("");
  let newBoardFormOpen = $state(false);
  let creatingBoard = $state(false);
  // Which feed row's action menu is open (by feed id). Null = none.
  let menuFor = $state<number | null>(null);
  // Per-category UI state: open menu, inline rename input, color popover.
  let categoryMenuFor = $state<number | null>(null);
  let renamingCategoryID = $state<number | null>(null);
  let renameValue = $state("");
  let colorPickerFor = $state<number | null>(null);
  // Feed whose "Move to folder" panel is open. Dragging a feed does the same
  // job, but that gesture needs a pointer — HTML5 drag-and-drop gets no events
  // from touch — so this is the route on a phone or tablet.
  let movingFeed = $state<FeedWithCounts | null>(null);

  const CAT_PALETTE = ["#3b82c4", "#4f7a3d", "#b07d1a", "#a93b16", "#7a3d8b", "#1d4ed8", "#7c4a2a", "#5b6770"];

  function onDocClick(e: MouseEvent) {
    const t = e.target as HTMLElement;
    if (menuFor !== null && !t.closest(`[data-feed-menu-for]`) && !t.closest(`[data-feed-actions-trigger]`)) {
      menuFor = null;
    }
    if (
      movingFeed !== null &&
      !t.closest(`[data-feed-move-for]`) &&
      // The click that opens the panel comes from inside the feed menu and
      // bubbles to here; without this it would close the panel immediately.
      !t.closest(`[data-feed-menu-for]`) &&
      !t.closest(`[data-feed-actions-trigger]`)
    ) {
      movingFeed = null;
    }
    if (
      categoryMenuFor !== null &&
      !t.closest(`[data-cat-menu-for]`) &&
      !t.closest(`[data-cat-actions-trigger]`) &&
      !t.closest(`[data-cat-color-for]`)
    ) {
      categoryMenuFor = null;
      colorPickerFor = null;
    }
  }
  onMount(() => document.addEventListener("click", onDocClick));
  onDestroy(() => document.removeEventListener("click", onDocClick));

  // Unlike mute, this changes the ARTICLE payload — summaries are blanked
  // per-user server-side — so the loaded list must be re-fetched too;
  // refreshSidebar alone would leave stale summary text on screen.
  async function toggleSummarize(f: FeedWithCounts) {
    menuFor = null;
    try {
      await api.updateFeed(f.subscription_id, { summarize: !f.summarize });
      await refreshSidebar();
      await loadArticles(get(activeView));
    } catch (err) {
      console.error("toggleSummarize", err);
    }
  }

  // Picking a mode implies opting back in: choosing WHEN a feed gets
  // summarized only makes sense if it gets summarized at all, and a menu that
  // silently left the hard opt-out in place would look broken. Same refresh
  // pair as toggleSummarize — the mode changes which articles carry summary
  // text, so the loaded list has to be re-fetched too.
  async function setFeedMode(f: FeedWithCounts, mode: string) {
    menuFor = null;
    try {
      await api.updateFeed(f.subscription_id, { summarize_mode: mode, summarize: true });
      await refreshSidebar();
      await loadArticles(get(activeView));
    } catch (err) {
      console.error("setFeedMode", err);
    }
  }

  async function toggleMute(f: FeedWithCounts) {
    menuFor = null;
    try {
      await api.updateFeed(f.subscription_id, { muted: !f.muted });
      await refreshSidebar();
    } catch (err) {
      console.error("toggleMute", err);
    }
  }

  async function deleteFeed(f: FeedWithCounts) {
    menuFor = null;
    const name = f.title_override || f.title;
    confirmReq = {
      title: "Unsubscribe?",
      message: `Remove "${name}" from your list. The feed itself stays available for other users.`,
      confirmLabel: "Unsubscribe",
      destructive: true,
      run: () => doDeleteFeed(f),
    };
  }

  async function doDeleteFeed(f: FeedWithCounts) {
    try {
      await api.deleteFeed(f.subscription_id);
      await refreshSidebar();
      // If the deleted feed was the active view, fall back to Fresh.
      if ($activeView.kind === "feed" && $activeView.id === f.id) {
        pickSmart("fresh");
      }
    } catch (err) {
      console.error("deleteFeed", err);
    }
  }

  async function resummarize(f: FeedWithCounts) {
    menuFor = null;
    try {
      const res = await api.resummarizeFeed(f.subscription_id);
      alert(`Re-enqueued ${res.data.enqueued} of ${res.data.reset} skipped articles for summarization.`);
      await refreshSidebar();
    } catch (err) {
      console.error("resummarize", err);
    }
  }

  async function markFeedRead(f: FeedWithCounts) {
    menuFor = null;
    try {
      await api.markAllRead({ feed_id: f.id });
      // Reload the current view's list and refresh the sidebar badges.
      await Promise.all([loadArticles($activeView), refreshSidebar()]);
    } catch (err) {
      console.error("markFeedRead", err);
    }
  }

  // Mark every unread article read — the server bounds this to the All-Unread
  // window (UnreadCutoff), so it clears exactly what the All Unread view shows.
  async function markAllUnreadRead() {
    try {
      await api.markAllRead({ view: "unread" });
      await Promise.all([loadArticles($activeView), refreshSidebar()]);
    } catch (err) {
      console.error("markAllUnreadRead", err);
    }
  }

  const grouped = $derived.by(() => {
    const byCat = new Map<number, FeedWithCounts[]>();
    const uncat: FeedWithCounts[] = [];
    for (const f of $feeds) {
      if (f.category_id) {
        const arr = byCat.get(f.category_id) ?? [];
        arr.push(f);
        byCat.set(f.category_id, arr);
      } else {
        uncat.push(f);
      }
    }
    return { byCat, uncat };
  });

  // Drag-and-drop reorder ----------------------------------------------
  // Folders and feeds can be reordered by dragging. State is local to the
  // sidebar; we mutate the categories/feeds stores optimistically on drop and
  // POST the new ordering to the server. A failure refreshes from server.
  type DragRef =
    | { kind: "folder"; id: number }
    | { kind: "feed"; id: number; cat: number | 0 };
  let drag = $state<DragRef | null>(null);
  let dropTarget = $state<DragRef | null>(null);

  // The kind is encoded in the MIME type because `getData` is blocked during
  // dragover (drag-data protection mode) while `types` is always readable — so
  // a hover can tell a feed drag from a folder drag without the module state.
  const DRAG_FEED_MIME = "text/x-ember-feed";
  const DRAG_FOLDER_MIME = "text/x-ember-folder";

  function dragKey(r: DragRef): string {
    return r.kind === "folder" ? `folder:${r.id}` : `feed:${r.id}:${r.cat}`;
  }
  function parseDragKey(key: string): DragRef | null {
    const p = key.split(":");
    if (p[0] === "folder" && p.length === 2) {
      const id = Number(p[1]);
      return Number.isFinite(id) ? { kind: "folder", id } : null;
    }
    if (p[0] === "feed" && p.length === 3) {
      const id = Number(p[1]);
      const cat = Number(p[2]);
      return Number.isFinite(id) && Number.isFinite(cat) ? { kind: "feed", id, cat } : null;
    }
    return null;
  }
  // `drag` is only a convenience for the hover highlight: the browser may clear
  // it (via dragend) before the drop lands, and a drop handler that returns
  // without preventDefault() REJECTS the drop — the row snaps back and nothing
  // happens. dataTransfer carries the payload for the whole drag, so the drop
  // path trusts that first and falls back to the module state.
  function dragKindFrom(e: DragEvent): "feed" | "folder" | null {
    const types = e.dataTransfer?.types;
    if (types?.includes(DRAG_FEED_MIME)) return "feed";
    if (types?.includes(DRAG_FOLDER_MIME)) return "folder";
    return drag?.kind ?? null;
  }
  function dragRefFrom(e: DragEvent): DragRef | null {
    const raw =
      e.dataTransfer?.getData(DRAG_FEED_MIME) ||
      e.dataTransfer?.getData(DRAG_FOLDER_MIME) ||
      "";
    return (raw ? parseDragKey(raw) : null) ?? drag;
  }
  function sameDrag(a: DragRef | null, b: DragRef | null): boolean {
    if (!a || !b) return false;
    return dragKey(a) === dragKey(b);
  }

  // Category patch for a drop target. catID 0 means "Uncategorized", which the
  // server only accepts as clear_category — category_id 0 is not a real row and
  // trips the subscriptions FK.
  function categoryPatch(catID: number): { category_id?: number; clear_category?: boolean } {
    return catID > 0 ? { category_id: catID } : { clear_category: true };
  }

  function onFolderDragStart(e: DragEvent, catID: number) {
    drag = { kind: "folder", id: catID };
    e.dataTransfer?.setData(DRAG_FOLDER_MIME, dragKey(drag));
    if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
  }
  function onFeedDragStart(e: DragEvent, f: FeedWithCounts) {
    drag = { kind: "feed", id: f.subscription_id, cat: f.category_id ?? 0 };
    e.dataTransfer?.setData(DRAG_FEED_MIME, dragKey(drag));
    if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
  }
  function onDragOver(e: DragEvent, target: DragRef) {
    if (dragKindFrom(e) !== target.kind) return;
    // Feeds: cross-category drops are allowed — onFeedDrop updates the
    // subscription's category_id alongside the position. Folders drag only
    // within the folder list.
    e.preventDefault();
    // Claim it: the enclosing folder is a drop target too, and it would
    // otherwise also highlight and move the feed without a position.
    e.stopPropagation();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    dropTarget = target;
  }
  function onDragEnd() {
    drag = null;
    dropTarget = null;
  }
  async function onFolderDrop(e: DragEvent, targetID: number, ref?: DragRef | null) {
    e.preventDefault();
    const d = ref ?? dragRefFrom(e);
    if (!d || d.kind !== "folder" || d.id === targetID) {
      onDragEnd();
      return;
    }
    const ids = $categories.map((c) => c.id);
    const from = ids.indexOf(d.id);
    const to = ids.indexOf(targetID);
    if (from < 0 || to < 0) {
      onDragEnd();
      return;
    }
    const [moved] = ids.splice(from, 1);
    ids.splice(to, 0, moved);
    categories.update((cs) => {
      const map = new Map(cs.map((c) => [c.id, c] as const));
      return ids.map((id, i) => ({ ...(map.get(id) as typeof cs[number]), position: i }));
    });
    onDragEnd();
    try {
      await api.reorderCategories(ids);
    } catch (err) {
      console.error("reorderCategories", err);
      await refreshSidebar();
    }
  }
  async function onFeedDrop(e: DragEvent, target: FeedWithCounts) {
    // Snapshot the drag ref: the browser fires dragend (which clears `drag`)
    // as soon as this handler returns, so every read after the first await
    // below must go through the local copy.
    const d = dragRefFrom(e);
    // A folder dropped on a feed row means "put it where this row's folder is";
    // leave the event alone so it reaches the enclosing folder's handler.
    if (!d || d.kind !== "feed") return;
    e.preventDefault();
    e.stopPropagation(); // this row handles it, not the enclosing folder
    if (d.id === target.subscription_id) {
      onDragEnd();
      return;
    }
    const targetCat = target.category_id ?? 0;
    const crossCat = d.cat !== targetCat;

    // For cross-category drops, first move the subscription into the target
    // category (or out of any category when targetCat === 0). The reorder
    // call below then slots it at the target's position in the new list.
    if (crossCat) {
      try {
        await api.updateFeed(d.id, categoryPatch(targetCat));
      } catch (err) {
        console.error("updateFeed category", err);
        await refreshSidebar();
        onDragEnd();
        return;
      }
    }

    // Optimistic local update: mutate the feeds store so the dragged feed
    // lives in the target category before the server roundtrip finishes.
    if (crossCat) {
      feeds.update((fs) => fs.map((f) =>
        f.subscription_id === d.id
          ? { ...f, category_id: targetCat > 0 ? targetCat : undefined }
          : f
      ));
    }

    // Now build the target category's feed list, including the dragged feed,
    // and compute new positions. Server takes ids in display order;
    // ReorderSubscriptions only updates the rows it sees so per-category
    // reorder is safe.
    const allFeeds = (() => {
      // Re-read after the optimistic update above.
      let snapshot: FeedWithCounts[] = [];
      const unsub = feeds.subscribe((v) => (snapshot = v));
      unsub();
      return snapshot;
    })();
    const targetList = allFeeds.filter((f) =>
      (f.category_id ?? 0) === targetCat
    );
    const ids = targetList.map((f) => f.subscription_id);
    // The dragged feed is in targetList now (we updated category_id above).
    const from = ids.indexOf(d.id);
    const to = ids.indexOf(target.subscription_id);
    if (from < 0 || to < 0) {
      onDragEnd();
      return;
    }
    const [moved] = ids.splice(from, 1);
    ids.splice(to, 0, moved);
    // Re-sort the store so the visual order matches the new ids order
    // within the target category.
    feeds.update((fs) => {
      const sub2pos = new Map(ids.map((id, i) => [id, i] as const));
      return fs.slice().sort((a, b) => {
        const ap = sub2pos.get(a.subscription_id);
        const bp = sub2pos.get(b.subscription_id);
        if (ap !== undefined && bp !== undefined) return ap - bp;
        if (ap !== undefined) return -1;
        if (bp !== undefined) return 1;
        return 0;
      });
    });
    onDragEnd();
    try {
      await api.reorderFeeds(ids);
    } catch (err) {
      console.error("reorderFeeds", err);
      await refreshSidebar();
    }
  }

  function unreadInCategory(catID: number): number {
    // Prefer the server's per-category count (deduped + windowed + summary-
    // gated, so it matches the category list). The server omits zero-count
    // categories from the map entirely, so a *missing key* means 0 — NOT
    // "unknown." Only fall back to the non-deduped per-feed sum when the whole
    // map is absent (an older server that never sent one); otherwise a folder
    // whose unread are all cross-feed dedup losers would show the per-feed sum
    // and inflate the folder totals past the deduped All-Unread badge.
    const byCat = $smartCounts.unread_by_category;
    if (byCat) return byCat[catID] ?? 0;
    let sum = 0;
    const list = grouped.byCat.get(catID) ?? [];
    for (const f of list) sum += f.unread || 0;
    return sum;
  }

  // Deterministic dot color per category id.
  const DOT_COLORS = ["#3b82c4", "#4f7a3d", "#b07d1a", "#c2451d", "#7a3d8b", "#1d4ed8"];
  function dotColor(catID: number): string {
    return DOT_COLORS[catID % DOT_COLORS.length];
  }
  const FAV_COLORS = ["#ff6154", "#0a0a0a", "#e63946", "#1d4ed8", "#623ce6", "#ee0000", "#326ce5", "#111", "#cc0000", "#bb1919"];
  function favColor(feedID: number): string {
    return FAV_COLORS[feedID % FAV_COLORS.length];
  }
  function faviconLetter(title: string): string {
    return (title?.[0] ?? "?").toUpperCase();
  }

  function pickSmart(view: "fresh" | "today" | "unread" | "starred" | "later" | "shared") {
    activeView.set({ kind: "smart", view });
    loadArticles({ kind: "smart", view });
  }
  function pickFeed(id: number) {
    activeView.set({ kind: "feed", id });
    loadArticles({ kind: "feed", id });
  }
  function pickCategory(id: number) {
    activeView.set({ kind: "category", id });
    loadArticles({ kind: "category", id });
  }
  function pickBoard(id: number) {
    activeView.set({ kind: "board", id });
    loadArticles({ kind: "board", id });
  }
  function pickSavedSearch(id: number, query: string) {
    const v = { kind: "search" as const, query, savedID: id };
    activeView.set(v);
    loadArticles(v);
  }
  // New saved search inline form state.
  let newSearchFormOpen = $state(false);
  let newSearchName = $state("");
  let newSearchQuery = $state("");
  let creatingSearch = $state(false);
  async function submitNewSavedSearch(e: Event) {
    e.preventDefault();
    if (!newSearchName.trim() || !newSearchQuery.trim()) return;
    creatingSearch = true;
    try {
      await api.createSavedSearch(newSearchName.trim(), newSearchQuery.trim());
      newSearchName = "";
      newSearchQuery = "";
      newSearchFormOpen = false;
      await refreshSidebar();
    } catch (err) {
      console.error("createSavedSearch", err);
    } finally {
      creatingSearch = false;
    }
  }
  function deleteSavedSearch(id: number, name: string) {
    confirmReq = {
      title: "Delete saved search?",
      message: `Remove "${name}" from your saved searches.`,
      confirmLabel: "Delete",
      destructive: true,
      run: async () => {
        try {
          await api.deleteSavedSearch(id);
          await refreshSidebar();
        } catch (err) {
          console.error("deleteSavedSearch", err);
        }
      },
    };
  }
  function isActiveSavedSearch(id: number): boolean {
    return $activeView.kind === "search" && $activeView.savedID === id;
  }
  function toggleCategory(catID: number) {
    collapsedCategories[catID] = !collapsedCategories[catID];
  }

  // True when every folder (named + Uncategorized) is collapsed — drives the
  // collapse-all toggle's icon + label.
  const everythingCollapsed = $derived.by(() => {
    const anyOpen =
      $categories.some((c) => !collapsedCategories[c.id]) ||
      (grouped.uncat.length > 0 && !collapsedUncategorized);
    return !anyOpen;
  });
  function toggleCollapseAll() {
    const collapse = !everythingCollapsed; // anything open → collapse all
    const next: Record<number, boolean> = {};
    for (const c of get(categories)) next[c.id] = collapse;
    collapsedCategories = next;
    collapsedUncategorized = collapse;
  }

  // Create a new empty folder and drop straight into inline-rename so the user
  // names it immediately (reuses the rename input + commit path).
  async function createFolder() {
    try {
      const res = await api.createCategory({ name: "New folder" });
      await refreshSidebar();
      const id = (res.data as { id?: number } | undefined)?.id;
      if (id) startRenameCategory(id, "New folder");
    } catch (err) {
      console.error("createFolder", err);
    }
  }

  // --- Feed → folder drag/drop. Every folder header (named + Uncategorized) is
  // a drop target, so a feed can be moved into a folder that has no rows to
  // land on. catID 0 = Uncategorized (clears the feed's category). ---
  // Anything released anywhere inside a folder — the header, a row, or the
  // empty space around them — is aimed at that folder: a feed moves into it, a
  // folder takes its position. The header and the rows claim the drops they
  // handle themselves (those also set a position within the folder), so these
  // wrapper handlers cover the gaps, which is where an ordinary drop-it-here
  // gesture actually lands.
  //
  // catID 0 is the Uncategorized zone: it isn't a real category and can't take
  // part in folder ordering, so it accepts feeds only.
  function onFolderBodyOver(e: DragEvent, catID: number) {
    const kind = dragKindFrom(e);
    if (!kind) return;
    if (kind === "folder" && catID === 0) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    if (kind === "feed") feedDropCat = catID;
    else dropTarget = { kind: "folder", id: catID };
  }
  // dragleave fires when the pointer crosses onto a child too, which would
  // strobe the highlight; ignore those by checking the element we moved to.
  function onFolderBodyLeave(e: DragEvent, catID: number) {
    const to = e.relatedTarget;
    const self = e.currentTarget;
    if (to instanceof Node && self instanceof Node && self.contains(to)) return;
    if (feedDropCat === catID) feedDropCat = null;
    if (sameDrag(dropTarget, { kind: "folder", id: catID })) dropTarget = null;
  }
  function onFolderBodyDrop(e: DragEvent, catID: number) {
    const d = dragRefFrom(e);
    if (!d) return;
    if (d.kind === "feed") {
      void onFolderFeedDrop(e, catID, d);
    } else if (catID !== 0) {
      void onFolderDrop(e, catID, d);
    }
  }
  async function onFolderFeedDrop(e: DragEvent, catID: number, ref?: DragRef | null) {
    e.preventDefault();
    feedDropCat = null;
    const d = ref ?? dragRefFrom(e);
    if (!d || d.kind !== "feed") {
      onDragEnd();
      return;
    }
    if (d.cat === catID) {
      onDragEnd();
      return; // already in this folder
    }
    try {
      await api.updateFeed(d.id, categoryPatch(catID));
      await refreshSidebar();
    } catch (err) {
      console.error("move feed to folder", err);
      await refreshSidebar();
    }
    onDragEnd();
  }

  // Refile a feed from the ⋯ menu. Same server call the drag path makes, so the
  // two stay consistent — including catID 0 meaning "no folder".
  async function moveFeedToFolder(f: FeedWithCounts, catID: number) {
    movingFeed = null;
    if ((f.category_id ?? 0) === catID) return;
    try {
      await api.updateFeed(f.subscription_id, categoryPatch(catID));
    } catch (err) {
      console.error("move feed to folder", err);
    }
    await refreshSidebar();
  }

  function startRenameCategory(catID: number, current: string) {
    categoryMenuFor = null;
    renamingCategoryID = catID;
    renameValue = current;
  }

  async function commitRename(catID: number) {
    const name = renameValue.trim();
    renamingCategoryID = null;
    if (!name) return;
    try {
      await api.updateCategory(catID, { name });
      await refreshSidebar();
    } catch (err) {
      console.error("rename category", err);
    }
  }

  function cancelRename() {
    renamingCategoryID = null;
  }

  async function pickCategoryColor(catID: number, color: string) {
    colorPickerFor = null;
    categoryMenuFor = null;
    try {
      await api.updateCategory(catID, { color });
      await refreshSidebar();
    } catch (err) {
      console.error("color category", err);
    }
  }

  async function deleteCategory(catID: number, name: string) {
    categoryMenuFor = null;
    confirmReq = {
      title: "Delete folder?",
      message: `Delete "${name}". Feeds inside it become uncategorized.`,
      confirmLabel: "Delete",
      destructive: true,
      run: () => doDeleteCategory(catID),
    };
  }

  async function doDeleteCategory(catID: number) {
    try {
      await api.deleteCategory(catID);
      await refreshSidebar();
      if ($activeView.kind === "category" && $activeView.id === catID) {
        pickSmart("fresh");
      }
    } catch (err) {
      console.error("delete category", err);
    }
  }

  async function submitNewBoard(e: Event) {
    e.preventDefault();
    if (!newBoardName.trim()) return;
    creatingBoard = true;
    try {
      await api.createBoard(newBoardName.trim());
      newBoardName = "";
      newBoardFormOpen = false;
      await refreshSidebar();
    } catch (err) {
      console.error("createBoard", err);
    } finally {
      creatingBoard = false;
    }
  }

  // Pinning to a board is one of the three "I mean to read this" signals that
  // trigger a summary in on-demand mode. A board used for filing rather than
  // reading opts out of that here, so dropping something into it stays free.
  async function toggleBoardSummarize(b: Board) {
    try {
      await api.updateBoard(b.id, { summarize: !b.summarize });
      await refreshSidebar();
    } catch (err) {
      console.error("toggleBoardSummarize", err);
    }
  }

  async function deleteBoard(id: number, name: string) {
    confirmReq = {
      title: "Delete board?",
      message: `Delete the board "${name}". Articles inside it stay in your library.`,
      confirmLabel: "Delete",
      destructive: true,
      run: () => doDeleteBoard(id),
    };
  }

  async function doDeleteBoard(id: number) {
    try {
      await api.deleteBoard(id);
      await refreshSidebar();
      if ($activeView.kind === "board" && $activeView.id === id) {
        activeView.set({ kind: "smart", view: "fresh" });
        loadArticles({ kind: "smart", view: "fresh" });
      }
    } catch (err) {
      console.error("deleteBoard", err);
    }
  }

  function isActiveBoard(id: number): boolean {
    return $activeView.kind === "board" && $activeView.id === id;
  }

  // Opening the form pre-selects the folder the user is currently looking at —
  // "add a feed to this folder" is the usual intent when a folder is the active
  // view. Any other view starts at "No folder".
  function openAddFeed() {
    newFeedCategory = $activeView.kind === "category" ? $activeView.id : 0;
    addFormOpen = true;
  }

  // The API takes category_id only for a real folder; 0 is not a category row
  // and would trip the subscriptions FK, so omit it for "No folder".
  function newFeedCategoryArg(): number | undefined {
    return newFeedCategory > 0 ? newFeedCategory : undefined;
  }

  async function submitAddFeed(e: Event) {
    e.preventDefault();
    const url = newFeedURL.trim();
    if (!url) return;
    addError = "";
    addingFeed = true;
    try {
      // Ask the backend what feeds the URL exposes. >1 → let the user pick;
      // exactly 1 → add that feed; 0 → fall through to addFeed so the
      // server-side discovery/probe still has a chance.
      let feedsFound: DiscoveredFeed[] = [];
      try {
        feedsFound = (await api.discoverFeeds(url)).data?.feeds ?? [];
      } catch {
        // Discovery is best-effort; fall back to the direct add path below.
      }
      if (feedsFound.length > 1) {
        pickerFeeds = feedsFound;
        return; // picker drives the rest; keep the form populated until done
      }
      await api.addFeed(feedsFound.length === 1 ? feedsFound[0].url : url, newFeedCategoryArg());
      await afterFeedsAdded();
    } catch (err) {
      addError = errMessage(err);
    } finally {
      addingFeed = false;
    }
  }

  // Add the feeds the user picked from the multi-feed modal, in sequence. They
  // all land in the folder chosen on the add form that opened the picker.
  async function addPickedFeeds(urls: string[]) {
    const cat = newFeedCategoryArg();
    for (const u of urls) {
      await api.addFeed(u, cat);
    }
    await afterFeedsAdded();
  }

  // Shared post-add refresh. The backend ingests synchronously, but the
  // article list isn't reloaded by refreshSidebar(); pull the current view so
  // new items appear without navigating. A delayed second refresh catches the
  // summarizer pending count once Ollama starts chewing the new feed(s).
  async function afterFeedsAdded() {
    newFeedURL = "";
    newFeedCategory = 0;
    addFormOpen = false;
    await refreshSidebar();
    await loadArticles($activeView);
    setTimeout(() => { void refreshSidebar(); }, 2000);
  }

  function cancelAdd() {
    addFormOpen = false;
    newFeedURL = "";
    newFeedCategory = 0;
    addError = "";
  }

  function isActiveSmart(v: string): boolean {
    return $activeView.kind === "smart" && $activeView.view === v;
  }
  function isActiveFeed(id: number): boolean {
    return $activeView.kind === "feed" && $activeView.id === id;
  }
  function isActiveCategory(id: number): boolean {
    return $activeView.kind === "category" && $activeView.id === id;
  }
</script>

{#snippet feedRow(f: FeedWithCounts)}
  <div
    class="feed-row"
    class:muted={f.muted}
    class:errored={(f.error_count ?? 0) >= 3}
    class:drop-target={sameDrag(dropTarget, { kind: "feed", id: f.subscription_id, cat: f.category_id ?? 0 })}
    draggable="true"
    on:dragstart={(e) => onFeedDragStart(e, f)}
    on:dragover={(e) => onDragOver(e, { kind: "feed", id: f.subscription_id, cat: f.category_id ?? 0 })}
    on:dragleave={() => (dropTarget = null)}
    on:drop={(e) => onFeedDrop(e, f)}
    on:dragend={onDragEnd}>
    <button
      class="feed-item"
      class:active={isActiveFeed(f.id)}
      class:read={f.unread === 0}
      on:click={() => pickFeed(f.id)}
      title={f.url}
      data-testid="feed-{f.id}"
    >
      <span class="favicon" style="background:{favColor(f.id)}">{faviconLetter(f.title_override || f.title)}</span>
      <span class="ni-label">{f.title_override || f.title}</span>
      {#if (f.error_count ?? 0) >= 3}
        <span class="error-tag" aria-label="feed errored" title={`${f.error_count} consecutive errors: ${f.last_error || "unknown"}`}>!</span>
      {/if}
      {#if f.muted}<span class="muted-tag" aria-label="muted">🔕</span>{/if}
      {#if f.unread > 0 && !f.muted}<span class="badge">{f.unread}</span>{/if}
    </button>
    <button
      class="feed-actions-trigger"
      data-feed-actions-trigger
      data-testid="feed-actions-{f.id}"
      on:click={(e) => {
        e.stopPropagation();
        menuFor = menuFor === f.id ? null : f.id;
      }}
      aria-label="Feed actions"
      title="More"
    >
      <svg viewBox="0 0 24 24" width="14" fill="none" stroke="currentColor" stroke-width="2">
        <circle cx="12" cy="5" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="12" cy="19" r="1" />
      </svg>
    </button>
    {#if menuFor === f.id}
      <div class="feed-menu" data-feed-menu-for={f.id}>
        <button on:click={() => { editingFeed = f; menuFor = null; }} data-testid="feed-edit-{f.id}">
          Edit feed
        </button>
        <button on:click={() => { movingFeed = f; menuFor = null; }} data-testid="feed-move-{f.id}">
          Move to folder…
        </button>
        <button on:click={() => markFeedRead(f)} data-testid="feed-mark-read-{f.id}">
          Mark feed read
        </button>
        <button on:click={() => toggleMute(f)} data-testid="feed-mute-{f.id}">
          {f.muted ? "Unmute" : "Mute"}
        </button>
        {#if $summariesEnabled}
          <!-- Same guard as Resummarize: with summaries off nothing is
               summarized anyway, so the per-feed opt-out has nothing to act
               on. The stored flag is untouched and the entry returns when
               summaries are re-enabled.

               Four states, not a toggle: the first three are WHEN (inherit the
               server's mode, every article, or only what you mark) and the last
               is the hard WHETHER. The tick needs f.summarize as well as the
               mode, because an opted-out feed still has a stored mode that is
               simply not in effect. -->
          <button on:click={() => setFeedMode(f, "")} data-testid="feed-mode-inherit-{f.id}">
            Summaries: default{f.summarize && f.summarize_mode === "" ? " ✓" : ""}
          </button>
          <button on:click={() => setFeedMode(f, "all")} data-testid="feed-mode-all-{f.id}">
            Summaries: every article{f.summarize && f.summarize_mode === "all" ? " ✓" : ""}
          </button>
          <button on:click={() => setFeedMode(f, "on_demand")} data-testid="feed-mode-on-demand-{f.id}">
            Summaries: when I mark one{f.summarize && f.summarize_mode === "on_demand" ? " ✓" : ""}
          </button>
          <button on:click={() => toggleSummarize(f)} data-testid="feed-summarize-{f.id}">
            {f.summarize ? "Summaries: never" : "Summaries: turn back on"}
          </button>
          <button on:click={() => resummarize(f)} data-testid="feed-resummarize-{f.id}">
            Resummarize
          </button>
        {/if}
        <button class="danger" on:click={() => deleteFeed(f)} data-testid="feed-delete-{f.id}">
          Delete
        </button>
      </div>
    {/if}
    {#if movingFeed?.id === f.id}
      <div class="feed-move-menu" data-feed-move-for={f.id}>
        <button
          class:current={(f.category_id ?? 0) === 0}
          aria-current={(f.category_id ?? 0) === 0}
          on:click={() => moveFeedToFolder(f, 0)}
          data-testid="feed-move-target-{f.id}-0"
        >
          <span class="tick">{(f.category_id ?? 0) === 0 ? "✓" : ""}</span>No folder
        </button>
        {#each $categories as c (c.id)}
          <button
            class:current={(f.category_id ?? 0) === c.id}
            aria-current={(f.category_id ?? 0) === c.id}
            on:click={() => moveFeedToFolder(f, c.id)}
            data-testid="feed-move-target-{f.id}-{c.id}"
          >
            <span class="tick">{(f.category_id ?? 0) === c.id ? "✓" : ""}</span>{c.name}
          </button>
        {/each}
      </div>
    {/if}
  </div>
{/snippet}

<aside class="rail">
  <!-- Scrolling content wrapper. Lets the .summarizing footer below stay
       pinned to the bottom of the rail regardless of scroll position. -->
  <div class="rail-scroll">
  <!-- Smart views -->
  <div class="rail-section">
    <button
      class="nav-item"
      class:active={isActiveSmart("today")}
      on:click={() => pickSmart("today")}
      title="Articles published since midnight server time"
    >
      <span class="ni-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M3 9l9-7 9 7v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z" /></svg>
      </span>
      <span class="ni-label">Today</span>
    </button>
    <button class="nav-item" class:active={isActiveSmart("fresh")} on:click={() => pickSmart("fresh")} data-testid="view-fresh">
      <span class="ni-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M13 2L3 14h9l-1 8 10-12h-9z" /></svg>
      </span>
      <span class="ni-label">Fresh</span>
      {#if $smartCounts.fresh > 0}<span class="badge" data-testid="badge-fresh">{$smartCounts.fresh}</span>{/if}
    </button>
    <div class="nav-row" class:active={isActiveSmart("unread")}>
      <button class="nav-item" class:active={isActiveSmart("unread")} on:click={() => pickSmart("unread")}>
        <span class="ni-icon">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="9" /></svg>
        </span>
        <span class="ni-label">All Unread</span>
      </button>
      {#if $totalUnread > 0}
        <button
          class="nav-action-trigger"
          on:click={(e) => { e.stopPropagation(); markAllUnreadRead(); }}
          aria-label="Mark all as read"
          title="Mark all as read"
          data-testid="mark-all-unread-read"
        >
          <svg viewBox="0 0 24 24" width="14" fill="none" stroke="currentColor" stroke-width="2"><path d="M20 6L9 17l-5-5" /></svg>
        </button>
        <span class="badge">{$totalUnread}</span>
      {/if}
    </div>
    <button class="nav-item" class:active={isActiveSmart("starred")} on:click={() => pickSmart("starred")}>
      <span class="ni-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 2l3 6.3 6.9 1-5 4.9 1.2 6.8L12 17.8 5.9 21l1.2-6.8-5-4.9 6.9-1z" /></svg>
      </span>
      <span class="ni-label">Starred</span>
      {#if $smartCounts.starred > 0}<span class="badge" data-testid="badge-starred">{$smartCounts.starred}</span>{/if}
    </button>
    <button class="nav-item" class:active={isActiveSmart("later")} on:click={() => pickSmart("later")}>
      <span class="ni-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z" /></svg>
      </span>
      <span class="ni-label">Read Later</span>
      {#if $smartCounts.later > 0}<span class="badge" data-testid="badge-later">{$smartCounts.later}</span>{/if}
    </button>
    <button class="nav-item" class:active={isActiveSmart("shared")} on:click={() => pickSmart("shared")}>
      <span class="ni-icon">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="18" cy="5" r="3" /><circle cx="6" cy="12" r="3" /><circle cx="18" cy="19" r="3" /><path d="M8.6 13.5l6.8 4M15.4 6.5l-6.8 4" /></svg>
      </span>
      <span class="ni-label">Shared with me</span>
      {#if $smartCounts.shared > 0}<span class="badge" data-testid="badge-shared">{$smartCounts.shared}</span>{/if}
    </button>
  </div>

  <!-- Folders + feeds -->
  <div class="rail-section">
    <div class="rail-head">
      <h3>Folders</h3>
      <span class="rail-head-btns">
        <button
          class="head-add"
          on:click={toggleCollapseAll}
          aria-label={everythingCollapsed ? "Expand all folders" : "Collapse all folders"}
          title={everythingCollapsed ? "Expand all" : "Collapse all"}
          data-testid="toggle-collapse-all"
        >
          {#if everythingCollapsed}
            <svg viewBox="0 0 24 24" width="13" fill="none" stroke="currentColor" stroke-width="2"><path d="M7 13l5 5 5-5M7 6l5 5 5-5" /></svg>
          {:else}
            <svg viewBox="0 0 24 24" width="13" fill="none" stroke="currentColor" stroke-width="2"><path d="M7 11l5-5 5 5M7 18l5-5 5 5" /></svg>
          {/if}
        </button>
        <button class="head-add" on:click={createFolder} aria-label="New folder" title="New folder" data-testid="new-folder">+</button>
      </span>
    </div>

    {#each $categories as cat (cat.id)}
      <div
        class="folder"
        class:collapsed={collapsedCategories[cat.id]}
        class:drop-target={sameDrag(dropTarget, { kind: "folder", id: cat.id })}
        on:dragover={(e) => onFolderBodyOver(e, cat.id)}
        on:dragleave={(e) => onFolderBodyLeave(e, cat.id)}
        on:drop={(e) => onFolderBodyDrop(e, cat.id)}
      >
        <div
          class="folder-head"
          class:feed-drop={feedDropCat === cat.id}
          draggable="true"
          on:dragstart={(e) => onFolderDragStart(e, cat.id)}
          on:dragend={onDragEnd}
        >
          <button class="chev-btn" on:click={() => toggleCategory(cat.id)} aria-label="Toggle folder">
            <svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="M6 9l6 6 6-6" /></svg>
          </button>
          <span class="dot" style="background:{cat.color || dotColor(cat.id)}"></span>
          {#if renamingCategoryID === cat.id}
            <input
              class="folder-rename"
              bind:value={renameValue}
              on:keydown={(e) => {
                if (e.key === "Enter") commitRename(cat.id);
                if (e.key === "Escape") cancelRename();
              }}
              on:focus={(e) => (e.currentTarget as HTMLInputElement).select()}
              on:blur={() => commitRename(cat.id)}
              autofocus
              data-testid="folder-rename-{cat.id}"
            />
          {:else}
            <button
              class="folder-name"
              class:active={isActiveCategory(cat.id)}
              on:click={() => pickCategory(cat.id)}
              on:dblclick={() => startRenameCategory(cat.id, cat.name)}
              data-testid="folder-name-{cat.id}"
            >
              {cat.name}
            </button>
          {/if}
          {#if unreadInCategory(cat.id) > 0 && renamingCategoryID !== cat.id}
            <span class="badge">{unreadInCategory(cat.id)}</span>
          {/if}
          <button
            class="folder-actions-trigger"
            data-cat-actions-trigger
            data-testid="folder-actions-{cat.id}"
            on:click={(e) => {
              e.stopPropagation();
              categoryMenuFor = categoryMenuFor === cat.id ? null : cat.id;
              colorPickerFor = null;
            }}
            aria-label="Folder actions"
          >
            <svg viewBox="0 0 24 24" width="13" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="5" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="12" cy="19" r="1" /></svg>
          </button>
          {#if categoryMenuFor === cat.id}
            <div class="folder-menu" data-cat-menu-for={cat.id}>
              <button on:click={() => startRenameCategory(cat.id, cat.name)} data-testid="folder-rename-action-{cat.id}">Rename</button>
              <button on:click={() => { colorPickerFor = cat.id; categoryMenuFor = null; }} data-testid="folder-color-action-{cat.id}">Color…</button>
              <button class="danger" on:click={() => deleteCategory(cat.id, cat.name)} data-testid="folder-delete-action-{cat.id}">Delete</button>
            </div>
          {/if}
          {#if colorPickerFor === cat.id}
            <div class="folder-color-picker" data-cat-color-for={cat.id}>
              {#each CAT_PALETTE as c (c)}
                <button
                  class="swatch"
                  style="background:{c}"
                  on:click={() => pickCategoryColor(cat.id, c)}
                  aria-label={`Pick color ${c}`}
                  data-testid="folder-swatch-{cat.id}-{c}"
                ></button>
              {/each}
            </div>
          {/if}
        </div>
        <div class="feed-list">
          {#each grouped.byCat.get(cat.id) ?? [] as f (f.id)}
            {@render feedRow(f)}
          {/each}
        </div>
      </div>
    {/each}

    <!-- Shown while a feed is being dragged even when empty: it's the only way
         to take a feed back out of a folder. -->
    {#if grouped.uncat.length > 0 || drag?.kind === "feed"}
      <div
        class="folder"
        class:collapsed={collapsedUncategorized}
        on:dragover={(e) => onFolderBodyOver(e, 0)}
        on:dragleave={(e) => onFolderBodyLeave(e, 0)}
        on:drop={(e) => onFolderBodyDrop(e, 0)}
      >
        <div
          class="folder-head"
          class:feed-drop={feedDropCat === 0}
        >
          <button class="chev-btn" on:click={() => (collapsedUncategorized = !collapsedUncategorized)} aria-label="Toggle folder">
            <svg class="chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5"><path d="M6 9l6 6 6-6" /></svg>
          </button>
          <span class="dot" style="background:#8c8273"></span>
          <span class="folder-name">Uncategorized</span>
        </div>
        <div class="feed-list">
          {#each grouped.uncat as f (f.id)}
            {@render feedRow(f)}
          {/each}
        </div>
      </div>
    {/if}

    <div class="add-row">
      {#if !addFormOpen}
        <button class="add-btn" on:click={openAddFeed} data-testid="open-add-feed">
          <svg viewBox="0 0 24 24" width="14" fill="none" stroke="currentColor" stroke-width="2"><path d="M12 5v14M5 12h14" /></svg>
          Add feed
        </button>
      {:else}
        <form class="add-form" on:submit={submitAddFeed}>
          <input
            type="text"
            bind:value={newFeedURL}
            bind:this={addFeedInputEl}
            placeholder="example.com or example.com/feed.xml"
            disabled={addingFeed}
            data-testid="add-feed-input"
          />
          <label class="add-form-folder">
            <span>Folder</span>
            <select bind:value={newFeedCategory} disabled={addingFeed} data-testid="add-feed-folder">
              <option value={0}>No folder</option>
              {#each $categories as c (c.id)}
                <option value={c.id}>{c.name}</option>
              {/each}
            </select>
          </label>
          <div class="add-form-actions">
            <button type="button" class="ghost" on:click={cancelAdd}>Cancel</button>
            <button type="submit" disabled={addingFeed || !newFeedURL.trim()} data-testid="add-feed-submit">
              {addingFeed ? "Adding…" : "Add"}
            </button>
          </div>
          {#if addError}<p class="add-error">{addError}</p>{/if}
        </form>
      {/if}
    </div>
  </div>

  <!-- Saved searches -->
  <div class="rail-section">
    <div class="rail-head">
      <h3>Saved searches</h3>
      <button
        class="head-add"
        on:click={() => (newSearchFormOpen = !newSearchFormOpen)}
        aria-label="New saved search"
        title="Save a search"
        data-testid="open-add-search"
      >+</button>
    </div>

    {#if newSearchFormOpen}
      <form class="add-form add-form-board" on:submit={submitNewSavedSearch}>
        <input
          type="text"
          bind:value={newSearchName}
          placeholder="Name (e.g. 'rust news')"
          disabled={creatingSearch}
          data-testid="add-search-name"
        />
        <input
          type="text"
          bind:value={newSearchQuery}
          placeholder="Query — FTS5 syntax"
          disabled={creatingSearch}
          data-testid="add-search-query"
        />
        <div class="add-form-actions">
          <button type="button" class="ghost" on:click={() => { newSearchFormOpen = false; newSearchName = ""; newSearchQuery = ""; }}>
            Cancel
          </button>
          <button type="submit" disabled={creatingSearch || !newSearchName.trim() || !newSearchQuery.trim()} data-testid="add-search-submit">
            {creatingSearch ? "…" : "Save"}
          </button>
        </div>
      </form>
    {/if}

    {#each $savedSearches as ss (ss.id)}
      <div class="feed-row board-row">
        <button
          class="nav-item board-item"
          class:active={isActiveSavedSearch(ss.id)}
          on:click={() => pickSavedSearch(ss.id, ss.query)}
          data-testid="saved-search-{ss.id}"
        >
          <span class="ni-icon">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7" /><path d="M21 21l-4-4" /></svg>
          </span>
          <span class="ni-label">{ss.name}</span>
        </button>
        <button
          class="board-delete"
          on:click={() => deleteSavedSearch(ss.id, ss.name)}
          aria-label="Delete saved search"
          title="Delete saved search"
          data-testid="saved-search-delete-{ss.id}"
        >
          ×
        </button>
      </div>
    {/each}
  </div>

  <!-- Boards -->
  <div class="rail-section">
    <div class="rail-head">
      <h3>Boards</h3>
      <button
        class="head-add"
        on:click={() => (newBoardFormOpen = !newBoardFormOpen)}
        aria-label="New board"
        title="New board"
        data-testid="open-add-board"
      >+</button>
    </div>

    {#if newBoardFormOpen}
      <form class="add-form add-form-board" on:submit={submitNewBoard}>
        <input
          type="text"
          bind:value={newBoardName}
          placeholder="Board name"
          disabled={creatingBoard}
          data-testid="add-board-input"
        />
        <div class="add-form-actions">
          <button type="button" class="ghost" on:click={() => { newBoardFormOpen = false; newBoardName = ""; }}>
            Cancel
          </button>
          <button type="submit" disabled={creatingBoard || !newBoardName.trim()} data-testid="add-board-submit">
            {creatingBoard ? "…" : "Add"}
          </button>
        </div>
      </form>
    {/if}

    {#each $boards as b (b.id)}
      <!-- The extra right padding is conditional because .board-row is shared
           with the saved-search rows, which have only the one trailing
           control and would otherwise lose label width for nothing. -->
      <div class="feed-row board-row" class:board-row-wide={$summariesEnabled}>
        <button
          class="nav-item board-item"
          class:active={isActiveBoard(b.id)}
          on:click={() => pickBoard(b.id)}
          data-testid="board-{b.id}"
        >
          <span class="ni-icon">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="3" width="7" height="7" rx="1" /><rect x="14" y="3" width="7" height="7" rx="1" /><rect x="3" y="14" width="7" height="7" rx="1" /></svg>
          </span>
          <span class="ni-label">{b.name}</span>
        </button>
        <!-- Only meaningful while summaries exist at all: with them off,
             pinning triggers nothing to opt out of. Same guard as the per-feed
             entries; the stored flag is untouched and the control comes back
             when summaries are re-enabled. -->
        {#if $summariesEnabled}
          <button
            class="board-summarize"
            class:off={!b.summarize}
            on:click={() => toggleBoardSummarize(b)}
            aria-pressed={b.summarize}
            aria-label="Summarize what I pin here"
            title={b.summarize ? "Summarize what I pin here" : "Don't summarize what I pin here"}
            data-testid="board-summarize-{b.id}"
          >
            ✨
          </button>
        {/if}
        <button
          class="board-delete"
          on:click={() => deleteBoard(b.id, b.name)}
          aria-label="Delete board"
          title="Delete board"
          data-testid="board-delete-{b.id}"
        >
          ×
        </button>
      </div>
    {/each}
  </div>
  </div><!-- /.rail-scroll -->

  <!-- Summarizer status footer: pinned to the bottom of the rail (outside
       .rail-scroll) so it stays visible regardless of scroll position.
       Shown only while the poller's summary worker has articles to chew
       through. Updates piggyback on refreshSidebar() (login, polling tick,
       navigation refresh) so the count stays roughly live. Gated on
       summariesEnabled like the Resummarize action above: with no summarizer
       wired up the pending tally is just "articles nothing ever stamped" and
       no worker exists to drain it, so the indicator would never clear. -->
  {#if $summariesEnabled && $smartCounts.pending_summary > 0}
    <div class="summarizing" data-testid="sidebar-summarizing">
      <span class="summarizing-dot" aria-hidden="true"></span>
      <span class="summarizing-label">
        Summarizing {$smartCounts.pending_summary}
        {$smartCounts.pending_summary === 1 ? "article" : "articles"}…
      </span>
    </div>
  {/if}
</aside>

{#if confirmReq}
  <ConfirmDialog
    title={confirmReq.title}
    message={confirmReq.message}
    confirmLabel={confirmReq.confirmLabel ?? "Confirm"}
    destructive={confirmReq.destructive ?? false}
    busy={confirmBusy}
    onConfirm={runConfirm}
    onCancel={() => (confirmReq = null)}
  />
{/if}

{#if pickerFeeds}
  <FeedPickerModal
    feeds={pickerFeeds}
    onAdd={addPickedFeeds}
    onClose={() => (pickerFeeds = null)}
  />
{/if}

{#if editingFeed}
  <EditFeedModal
    feed={editingFeed}
    categories={$categories}
    onSave={saveFeedEdit}
    onClose={() => (editingFeed = null)}
  />
{/if}

<style>
  .rail {
    border-right: 1px solid var(--line);
    background: var(--paper-2);
    /* Flex column so the .summarizing footer (last child) stays pinned to
       the bottom while .rail-scroll consumes remaining height + scrolls. */
    display: flex;
    flex-direction: column;
    /* Take the full available height of the layout grid track so the footer
       has a viewport to anchor to. */
    height: 100%;
    min-height: 0;
  }
  .rail-scroll {
    flex: 1 1 auto;
    overflow-y: auto;
    padding: 14px 12px 40px;
    min-height: 0;
  }
  .rail-section { margin-bottom: 22px; }
  .rail-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 10px 8px;
  }
  .rail-head h3 {
    font-size: 10.5px;
    letter-spacing: 0.1em;
    text-transform: uppercase;
    color: var(--ink-faint);
    font-weight: 700;
    margin: 0;
  }

  .nav-item {
    display: flex;
    align-items: center;
    gap: 11px;
    width: 100%;
    text-align: left;
    padding: 7px 10px;
    border-radius: 9px;
    color: var(--ink-soft);
    font-size: 13.5px;
    font-weight: 500;
    transition: background 0.12s, color 0.12s;
  }
  .nav-item:hover { background: var(--line-soft); color: var(--ink); }
  .nav-item.active { background: var(--ember-wash); color: var(--ember); }
  :global([data-theme="dark"]) .nav-item.active { color: var(--ember-soft); }
  .nav-item.active .ni-icon { color: var(--ember); }
  .ni-icon {
    width: 18px;
    height: 18px;
    flex: none;
    color: var(--ink-faint);
    display: grid;
    place-items: center;
  }
  .ni-icon svg { width: 16px; height: 16px; }
  .ni-label {
    flex: 1;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .badge {
    font-size: 10.5px;
    font-weight: 700;
    color: var(--ink-soft);
    background: var(--line);
    padding: 1px 6px;
    border-radius: 20px;
    min-width: 20px;
    text-align: center;
  }
  .nav-item.active .badge { background: var(--ember); color: #fff; }

  /* All Unread row: the count badge and the hover "mark all read" action sit
     beside the nav-item (in the flex flow), so the action lands to the LEFT of
     the count rather than overlapping it. The row owns the hover/active fill
     and the inner button is transparent, so the fill spans the whole row
     seamlessly. The button reserves its width even when hidden (opacity, not
     display) so the count doesn't shift on hover. */
  .nav-row {
    position: relative;
    display: flex;
    align-items: center;
    border-radius: 9px;
    padding-right: 8px;
  }
  .nav-row .nav-item { flex: 1 1 auto; min-width: 0; padding-right: 4px; }
  .nav-row .nav-item,
  .nav-row .nav-item:hover,
  .nav-row .nav-item.active { background: transparent; }
  .nav-row:hover { background: var(--line-soft); }
  .nav-row.active { background: var(--ember-wash); }
  .nav-row .badge { flex: none; }
  .nav-row.active .badge { background: var(--ember); color: #fff; }
  .nav-action-trigger {
    flex: none;
    width: 22px;
    height: 22px;
    margin-right: 2px;
    border-radius: 6px;
    display: grid;
    place-items: center;
    color: var(--ink-faint);
    background: transparent;
    border: none;
    cursor: pointer;
    opacity: 0;
    transition: opacity 0.12s, background 0.12s;
  }
  .nav-row:hover .nav-action-trigger { opacity: 1; }
  .nav-action-trigger:hover { background: var(--line); color: var(--ink); }
  .nav-action-trigger:focus-visible { opacity: 1; outline: none; }

  .folder { margin-bottom: 2px; }
  .folder.drop-target > .folder-head {
    box-shadow: 0 -2px 0 var(--ember) inset;
  }
  /* Highlight a folder header while a feed is dragged onto it (incl. empty
     folders, which are just their header). */
  .folder-head.feed-drop {
    background: var(--ember-wash);
    box-shadow: 0 0 0 1.5px var(--ember) inset;
    border-radius: 9px;
  }
  .rail-head-btns { display: flex; align-items: center; gap: 2px; }
  .folder-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    border-radius: 9px;
    transition: background 0.12s;
    position: relative;
    cursor: grab;
  }
  .folder-head:active { cursor: grabbing; }
  .folder-head:hover { background: var(--line-soft); }
  .folder-head:hover .folder-actions-trigger { opacity: 1; }
  .folder-rename {
    flex: 1;
    padding: 3px 7px;
    border: 1px solid var(--ember);
    border-radius: 5px;
    font: inherit;
    font-size: 12.5px;
    background: var(--card);
    color: var(--ink);
    outline: none;
  }
  .folder-actions-trigger {
    width: 20px;
    height: 20px;
    border-radius: 5px;
    display: grid;
    place-items: center;
    color: var(--ink-faint);
    background: transparent;
    border: none;
    cursor: pointer;
    opacity: 0;
    transition: opacity 0.12s, background 0.12s;
    margin-left: auto;
  }
  .folder-actions-trigger:hover { background: var(--line); color: var(--ink); }
  .folder-actions-trigger:focus-visible { opacity: 1; outline: none; }
  .folder-menu {
    position: absolute;
    right: 4px;
    top: calc(100% + 2px);
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: 8px;
    box-shadow: var(--shadow-pane);
    padding: 4px;
    z-index: 30;
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 120px;
  }
  .folder-menu button {
    padding: 6px 10px;
    border-radius: 6px;
    font-size: 12px;
    color: var(--ink);
    text-align: left;
    background: transparent;
    border: none;
    cursor: pointer;
  }
  .folder-menu button:hover { background: var(--line-soft); }
  .folder-menu button.danger { color: #b91c1c; }
  .folder-menu button.danger:hover { background: #fef2f2; }
  .folder-color-picker {
    position: absolute;
    right: 4px;
    top: calc(100% + 2px);
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: 8px;
    box-shadow: var(--shadow-pane);
    padding: 6px;
    z-index: 30;
    display: grid;
    grid-template-columns: repeat(4, 22px);
    gap: 4px;
  }
  .folder-color-picker .swatch {
    width: 22px;
    height: 22px;
    border-radius: 5px;
    border: 1px solid var(--line);
    cursor: pointer;
    padding: 0;
  }
  .folder-color-picker .swatch:hover { transform: scale(1.1); }
  .chev-btn {
    width: 14px;
    height: 14px;
    display: grid;
    place-items: center;
    transition: transform 0.18s;
    color: var(--ink-faint);
  }
  .chev { width: 14px; height: 14px; transition: transform 0.18s; }
  .folder.collapsed .chev { transform: rotate(-90deg); }
  .folder.collapsed .feed-list { display: none; }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 3px;
    flex: none;
  }
  .folder-name {
    flex: 1;
    text-align: left;
    font-size: 12.5px;
    font-weight: 600;
    color: var(--ink);
  }
  .folder-name.active { color: var(--ember); }

  .feed-list { padding-left: 14px; margin: 2px 0 6px; }
  .feed-row {
    position: relative;
    display: flex;
    align-items: center;
    border-radius: 8px;
    cursor: grab;
  }
  .feed-row:active { cursor: grabbing; }
  .feed-row.drop-target {
    box-shadow: 0 -2px 0 var(--ember) inset;
  }
  .feed-row.muted .ni-label { color: var(--ink-faint); font-style: italic; }
  .feed-row.errored .ni-label { color: var(--ink-faint); }
  .error-tag {
    width: 16px;
    height: 16px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-weight: 800;
    font-size: 11px;
    border-radius: 50%;
    background: #b3261e;
    color: #fff;
    cursor: help;
  }
  .feed-row:hover .feed-actions-trigger { opacity: 1; }
  .feed-item {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: 1;
    min-width: 0;
    text-align: left;
    padding: 5px 10px;
    border-radius: 8px;
    color: var(--ink-soft);
    font-size: 12.5px;
    transition: background 0.12s, color 0.12s;
  }
  .feed-item:hover { background: var(--line-soft); color: var(--ink); }
  .feed-item.active { background: var(--ember-wash); color: var(--ember); }
  .feed-item.read .ni-label { color: var(--ink-faint); }
  .feed-item.active .badge { background: var(--ember); color: #fff; }
  .feed-item .badge { background: transparent; }
  .muted-tag {
    margin-left: auto;
    font-size: 12px;
    opacity: 0.7;
  }
  .feed-actions-trigger {
    position: absolute;
    right: 4px;
    top: 50%;
    transform: translateY(-50%);
    width: 22px;
    height: 22px;
    border-radius: 6px;
    display: grid;
    place-items: center;
    color: var(--ink-faint);
    opacity: 0;
    transition: opacity 0.12s, background 0.12s;
    background: var(--paper-2);
    border: none;
    cursor: pointer;
  }
  .feed-actions-trigger:hover { background: var(--line); color: var(--ink); }
  .feed-actions-trigger:focus-visible { opacity: 1; outline: none; }
  .feed-menu {
    position: absolute;
    right: 4px;
    top: calc(100% + 2px);
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: 8px;
    box-shadow: var(--shadow-pane);
    padding: 4px;
    z-index: 30;
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 120px;
  }
  .feed-menu button {
    padding: 6px 10px;
    border-radius: 6px;
    font-size: 12px;
    color: var(--ink);
    text-align: left;
    background: transparent;
    border: none;
    cursor: pointer;
  }
  .feed-menu button:hover { background: var(--line-soft); }
  .feed-menu button.danger { color: #b91c1c; }
  .feed-menu button.danger:hover { background: #fef2f2; }
  /* Folder list swapped in for the menu, same anchor — mirrors the folder
     colour picker. Capped so a long folder list scrolls instead of running off
     the bottom of the rail. */
  .feed-move-menu {
    position: absolute;
    right: 4px;
    top: calc(100% + 2px);
    background: var(--card);
    border: 1px solid var(--line);
    border-radius: 8px;
    box-shadow: var(--shadow-pane);
    padding: 4px;
    z-index: 30;
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 150px;
    max-height: 244px;
    overflow-y: auto;
  }
  .feed-move-menu button {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 6px 10px;
    border-radius: 6px;
    font-size: 12px;
    color: var(--ink);
    text-align: left;
    background: transparent;
    border: none;
    cursor: pointer;
    white-space: nowrap;
  }
  .feed-move-menu button:hover { background: var(--line-soft); }
  .feed-move-menu button.current { color: var(--ember); font-weight: 600; }
  .feed-move-menu .tick { width: 10px; flex: none; font-size: 10px; }
  .favicon {
    width: 18px;
    height: 18px;
    border-radius: 5px;
    flex: none;
    display: grid;
    place-items: center;
    font-size: 9.5px;
    font-weight: 800;
    color: #fff;
  }

  .add-row { margin-top: 6px; padding: 0 4px; }
  .add-btn {
    display: flex;
    align-items: center;
    gap: 9px;
    width: 100%;
    padding: 8px 10px;
    border-radius: 9px;
    border: 1px dashed var(--line);
    color: var(--ink-faint);
    font-size: 12.5px;
    font-weight: 600;
    transition: all 0.12s;
    background: transparent;
  }
  .add-btn:hover {
    border-color: var(--ember);
    color: var(--ember);
    background: var(--ember-wash);
  }
  .add-form { display: flex; flex-direction: column; gap: 6px; }
  .add-form input {
    padding: 7px 10px;
    border: 1px solid var(--line);
    border-radius: 8px;
    font-family: var(--font-ui);
    font-size: 12.5px;
    background: var(--card);
    color: var(--ink);
  }
  .add-form input:focus { outline: none; border-color: var(--ember); }
  .add-form-folder { display: flex; align-items: center; gap: 8px; }
  .add-form-folder span {
    color: var(--ink-faint);
    font-size: 11.5px;
    font-weight: 600;
  }
  .add-form-folder select {
    flex: 1;
    min-width: 0;
    padding: 6px 8px;
    border: 1px solid var(--line);
    border-radius: 8px;
    font-family: var(--font-ui);
    font-size: 12.5px;
    background: var(--card);
    color: var(--ink);
  }
  .add-form-folder select:focus { outline: none; border-color: var(--ember); }
  .add-form-actions { display: flex; gap: 6px; justify-content: flex-end; }
  .add-form-actions button {
    padding: 5px 11px;
    border-radius: 6px;
    font-size: 12px;
    font-weight: 600;
    background: var(--ember);
    color: #fff;
    border: none;
  }
  .add-form-actions button.ghost {
    background: transparent;
    color: var(--ink-soft);
    border: 1px solid var(--line);
  }
  .add-form-actions button:disabled { opacity: 0.5; cursor: not-allowed; }
  .add-error { color: #b91c1c; font-size: 11px; margin: 0; }

  .head-add {
    background: transparent;
    border: none;
    color: var(--ink-faint);
    font-size: 18px;
    line-height: 1;
    width: 20px;
    height: 20px;
    border-radius: 6px;
    cursor: pointer;
  }
  .head-add:hover { background: var(--line-soft); color: var(--ember); }
  .add-form-board { padding: 0 10px 4px; }
  .board-row { padding-right: 28px; }
  .board-item { padding-right: 4px; }
  .board-delete {
    position: absolute;
    right: 6px;
    top: 50%;
    transform: translateY(-50%);
    width: 18px;
    height: 18px;
    border-radius: 4px;
    background: transparent;
    border: none;
    color: var(--ink-faint);
    opacity: 0.5;
    cursor: pointer;
    line-height: 1;
    font-size: 14px;
  }
  .board-row:hover .board-delete { opacity: 1; }
  .board-delete:hover { background: var(--line); color: #b91c1c; }
  .board-row-wide { padding-right: 48px; }
  .board-summarize {
    position: absolute;
    right: 26px;
    top: 50%;
    transform: translateY(-50%);
    width: 18px;
    height: 18px;
    border-radius: 4px;
    background: transparent;
    border: none;
    opacity: 0;
    cursor: pointer;
    line-height: 1;
    font-size: 11px;
  }
  .board-row:hover .board-summarize { opacity: 0.75; }
  .board-summarize:hover { background: var(--line); opacity: 1; }
  /* An opted-out board shows its state without waiting for a hover: the
     difference matters exactly when someone is wondering why pinning here
     stopped producing summaries. */
  .board-summarize.off { opacity: 0.45; filter: grayscale(1); }
  .board-row:hover .board-summarize.off { opacity: 0.8; }

  /* Summarizer status footer. Sits OUTSIDE .rail-scroll so it stays
     pinned to the bottom of the rail viewport regardless of scroll
     position. Full-width footer band with a top border to separate
     visually from the scrolling list. Hidden when nothing is pending
     (no DOM, not visibility:hidden). */
  .summarizing {
    flex: 0 0 auto;
    padding: 10px 14px;
    background: var(--ember-wash);
    border-top: 1px solid var(--line-soft);
    color: var(--ink-soft);
    font-size: 12.5px;
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .summarizing-dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--ember);
    animation: pulse 1.6s ease-in-out infinite;
    flex: 0 0 auto;
  }
  @keyframes pulse {
    0%, 100% { opacity: 0.4; transform: scale(0.85); }
    50%      { opacity: 1;   transform: scale(1.1); }
  }
  .summarizing-label {
    line-height: 1.3;
  }
</style>
