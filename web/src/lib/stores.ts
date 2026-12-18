import { writable, derived, get } from "svelte/store";
import type {
  ArticleView,
  Board,
  Category,
  FeedWithCounts,
  ListArticlesQuery,
  UpdateInfo,
  User,
} from "./types";
import { api, ApiError } from "./api";

// Auth ----------------------------------------------------------------------
export const user = writable<User | null>(null);
export const feverAPIKey = writable<string>("");
export const appVersion = writable<string>("");
// Server-configured Fresh-view cutoff in seconds (EMBER_FRESH_WINDOW).
// Used by ArticleList.svelte's isFresh() so the client filter matches the
// server's CountSmartViews query. 6h default until /api/me resolves.
export const freshWindowSeconds = writable<number>(6 * 3600);
// Server-computed width of the All-Unread window (reading window, widened back
// to the previous login, clamped to retention). setRead() needs it so the
// optimistic All-Unread badge adjustment only counts articles that badge
// actually included — Starred / Read Later / Shared / board lists are
// unwindowed and routinely show older items. 24h default until /api/me lands.
export const unreadWindowSeconds = writable<number>(24 * 3600);
// Whether AI summarization is configured on this server. Sidebar hides
// the per-feed Resummarize action when false (EMBER_DISABLE_SUMMARIES=1
// or no Ollama backend). Default true so existing deployments don't
// regress the action's visibility while /api/me is in flight.
export const summariesEnabled = writable<boolean>(true);
// Latest-release update check result. Populated only for admins (the server
// gates it) once the daily check has run. Null when unavailable or disabled;
// the About panel + update banner read from this.
export const updateInfo = writable<UpdateInfo | null>(null);

export async function refreshMe(): Promise<User | null> {
  try {
    const res = await api.me();
    user.set(res.data.user);
    feverAPIKey.set(res.data.fever_api_key);
    appVersion.set(res.data.version);
    if (res.data.fresh_window_seconds && res.data.fresh_window_seconds > 0) {
      freshWindowSeconds.set(res.data.fresh_window_seconds);
    }
    if (res.data.unread_window_seconds && res.data.unread_window_seconds > 0) {
      unreadWindowSeconds.set(res.data.unread_window_seconds);
    }
    summariesEnabled.set(res.data.summaries_enabled !== false);
    updateInfo.set(res.data.update ?? null);
    return res.data.user;
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      user.set(null);
      return null;
    }
    throw err;
  }
}

export async function login(username: string, password: string): Promise<void> {
  await api.login(username, password);
  // Pull the full /api/me payload so post-login state (version, fever key,
  // fresh window, summaries flag) matches a fresh page load. The login
  // response only carries the user, so without this appVersion stays empty
  // until the next reload — a blank version badge in Settings → About.
  await refreshMe();
}

export async function logout(): Promise<void> {
  try {
    await api.logout();
  } finally {
    user.set(null);
    resetSession();
  }
}

// Feeds / categories / boards -----------------------------------------------
export const feeds = writable<FeedWithCounts[]>([]);
export const categories = writable<Category[]>([]);
export const boards = writable<Board[]>([]);
export const savedSearches = writable<import("./types").SavedSearch[]>([]);

// Smart-view badge counts (Fresh / Starred / Read Later / Shared) plus the
// summarizer pending-queue count. Refreshed alongside the sidebar so the
// badges + summarizing indicator stay live.
export interface SmartCounts {
  fresh: number;
  starred: number;
  later: number;
  shared: number;
  pending_summary: number;
  // unread is the global "All Unread" badge; unread_by_category maps a category
  // id to its unread badge. Both are computed server-side with the same window,
  // summary gate, and cross-feed dedup as the article list, so a badge always
  // matches the column it summarizes. May be null on older server responses.
  unread: number;
  unread_by_category: Record<number, number> | null;
}
const EMPTY_SMART_COUNTS: SmartCounts = {
  fresh: 0, starred: 0, later: 0, shared: 0, pending_summary: 0,
  unread: 0, unread_by_category: {},
};
export const smartCounts = writable<SmartCounts>(EMPTY_SMART_COUNTS);

// Monotonic guard for the badge counts. refreshSidebar, refreshSmartCounts and
// the 15s poll all fetch /me/smart-counts independently, so a request issued
// BEFORE a mutation (e.g. Mark all read) can resolve AFTER the post-mutation
// refresh and clobber the correct counts back to stale values — the badge then
// shows e.g. "All Unread 53" over an empty column until the next poll heals it.
// Stamping each fetch and only applying the newest response keeps the latest
// authoritative count from being overwritten by an older in-flight one.
let smartCountsSeq = 0;
function applySmartCounts(seq: number, data: SmartCounts | undefined): void {
  if (seq === smartCountsSeq) smartCounts.set(data ?? EMPTY_SMART_COUNTS);
}

export async function refreshSidebar(): Promise<void> {
  const seq = ++smartCountsSeq;
  const [f, c, b, ss, sc] = await Promise.all([
    api.listFeeds(),
    api.listCategories(),
    api.listBoards(),
    api.listSavedSearches(),
    api.getSmartCounts(),
  ]);
  feeds.set(f.data ?? []);
  categories.set(c.data ?? []);
  boards.set(b.data ?? []);
  savedSearches.set(ss.data ?? []);
  applySmartCounts(seq, sc.data);
}

// refreshSmartCounts refreshes only the smart-view badge counts (incl.
// pending_summary). Cheaper than refreshSidebar and used by the poll loop to
// drive the "Summarizing N…" indicator down to zero while the summary worker
// chews through a backlog — otherwise the count only refreshes when new
// articles happen to arrive, leaving the bar stuck after summarization
// finishes.
export async function refreshSmartCounts(): Promise<void> {
  const seq = ++smartCountsSeq;
  const sc = await api.getSmartCounts();
  applySmartCounts(seq, sc.data);
}

// All-Unread badge: the server's deduped/windowed/gated count. Falls back to
// summing per-feed counts only if the server didn't provide it (older build).
// Use ?? not || so a genuine server count of 0 wins over the non-deduped
// per-feed sum — otherwise a view where every in-window unread article is a
// cross-feed dedup loser shows a badge (e.g. "3") the empty list can never
// match. Mirrors the per-category logic in Sidebar.unreadInCategory.
export const totalUnread = derived([smartCounts, feeds], ([$sc, $feeds]) =>
  $sc.unread ?? $feeds.reduce((n, f) => n + (f.unread || 0), 0),
);

// View / UI state ------------------------------------------------------------
export type ActiveView =
  | { kind: "smart"; view: "fresh" | "today" | "unread" | "starred" | "later" | "shared" }
  | { kind: "feed"; id: number }
  | { kind: "category"; id: number }
  | { kind: "board"; id: number }
  | { kind: "search"; query: string; savedID?: number };

export const activeView = writable<ActiveView>({ kind: "smart", view: "fresh" });
export const selectedArticleId = writable<number | null>(null);
// Hydrate from localStorage so theme + density persist across reloads. Guard
// for non-browser test environments (jsdom may define localStorage as a stub).
function loadPref<T extends string>(key: string, fallback: T): T {
  try {
    const v = globalThis.localStorage?.getItem(key);
    return (v as T) || fallback;
  } catch {
    return fallback;
  }
}
// Theme: "auto" follows the OS prefers-color-scheme; the rest are explicit
// presets. The DOM data-theme attribute always carries a concrete palette
// (App.svelte resolves "auto" → "light"/"dark" via matchMedia).
export type Theme = "auto" | "light" | "dark" | "solarized" | "sepia" | "nord" | "gruvbox" | "contrast" | "custom";
export const THEMES: { value: Theme; label: string; mood: "light" | "dark" }[] = [
  { value: "auto", label: "Auto (OS)", mood: "light" },
  { value: "light", label: "Light", mood: "light" },
  { value: "dark", label: "Dark", mood: "dark" },
  { value: "solarized", label: "Solarized", mood: "light" },
  { value: "sepia", label: "Sepia", mood: "light" },
  { value: "nord", label: "Nord", mood: "dark" },
  { value: "gruvbox", label: "Gruvbox", mood: "dark" },
  { value: "contrast", label: "High contrast", mood: "dark" },
  { value: "custom", label: "Custom", mood: "light" },
];
export const theme = writable<Theme>(loadPref<Theme>("ember:theme", "auto"));

// Custom theme palette — user picks paper/ink/ember/link; everything else is
// derived in App.svelte via color-mix(). Stored as JSON for simple persistence.
export interface CustomPalette {
  paper: string;
  ink: string;
  ember: string;
  // Anchor color override for the custom theme. Forward-compatible: old
  // localStorage entries that omit this fall through to DEFAULT_CUSTOM.link
  // via the spread in loadCustom().
  link: string;
}
const DEFAULT_CUSTOM: CustomPalette = { paper: "#f6f2e9", ink: "#211d18", ember: "#a93b16", link: "#a93b16" };
function loadCustom(): CustomPalette {
  try {
    const raw = globalThis.localStorage?.getItem("ember:custom");
    if (!raw) return DEFAULT_CUSTOM;
    const parsed = JSON.parse(raw) as Partial<CustomPalette>;
    return { ...DEFAULT_CUSTOM, ...parsed };
  } catch {
    return DEFAULT_CUSTOM;
  }
}
export const customPalette = writable<CustomPalette>(loadCustom());
customPalette.subscribe((p) => {
  try {
    globalThis.localStorage?.setItem("ember:custom", JSON.stringify(p));
  } catch {
    /* ignore */
  }
});

// App branding (server-wide). Loaded from /api/branding at boot; admins can
// edit via Settings → Branding. Falls back to "Ember" if the endpoint is
// unreachable.
export interface Branding {
  name: string;
  page_title: string;
  favicon_url: string;
}
// favicon_url is base-aware so it resolves under a subpath deploy (the
// /ember/demo/ demo build); BASE_URL is "/" in the normal app so this stays
// "/icon.svg" there.
const DEFAULT_BRANDING: Branding = { name: "Ember", page_title: "Ember", favicon_url: `${import.meta.env.BASE_URL}icon.svg` };
export const branding = writable<Branding>(DEFAULT_BRANDING);
export async function refreshBranding(): Promise<void> {
  try {
    const res = await fetch("/api/branding", { credentials: "include" });
    if (!res.ok) return;
    const body = (await res.json()) as { data: Partial<Branding> };
    const next = { ...DEFAULT_BRANDING, ...body.data };
    branding.set(next);
    if (typeof document !== "undefined") {
      document.title = next.page_title || next.name || "Ember";
      const link = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
      if (link && next.favicon_url) link.href = next.favicon_url;
    }
  } catch {
    /* keep defaults */
  }
}
export const density = writable<"card" | "compact">(loadPref("ember:density", "card"));
export const sidebarCollapsed = writable<boolean>(loadPref<string>("ember:sidebar", "open") === "closed");

// Display preferences: AI summary card on/off, hero/inline images on/off,
// and summary-card collapsed state. Persisted in localStorage so the choice
// survives reloads. The server-side EMBER_DISABLE_SUMMARIES flag short-
// circuits summary generation in the poller; these UI prefs just hide the
// already-stored value for the current user.
export const showSummary = writable<boolean>(loadPref<string>("ember:show-summary", "on") !== "off");
export const summaryCollapsed = writable<boolean>(loadPref<string>("ember:summary-collapsed", "open") === "closed");
function persistBool(key: string, store: { subscribe: (cb: (v: boolean) => void) => () => void }, on: string, off: string) {
  store.subscribe((v) => {
    try {
      globalThis.localStorage?.setItem(key, v ? on : off);
    } catch {
      /* ignore */
    }
  });
}
persistBool("ember:show-summary", showSummary, "on", "off");
persistBool("ember:summary-collapsed", summaryCollapsed, "closed", "open");

// Articles list --------------------------------------------------------------
export interface ArticleListState {
  items: ArticleView[];
  loading: boolean;
  // Keyset cursor for list views (set only when the last page came back full,
  // i.e. more may exist). searchOffset is the equivalent for the search view,
  // which pages by offset since FTS ranks aren't keyset-friendly. hasMore
  // drives the "Load more" button for both.
  cursor?: { pub: number; id: number };
  searchOffset?: number;
  hasMore: boolean;
  err?: string;
}

export const articles = writable<ArticleListState>({ items: [], loading: false, hasMore: false });

// Page size for the search view's "Load more" (server defaults to 25 too).
const SEARCH_PAGE_SIZE = 25;

function queryForView(view: ActiveView): ListArticlesQuery {
  switch (view.kind) {
    case "smart":
      return { view: view.view };
    case "feed":
      return { feed_id: view.id };
    case "category":
      return { category_id: view.id };
    case "board":
      return { board_id: view.id };
    case "search":
      // Search uses a different endpoint; loadArticles handles it specially.
      return {};
  }
}

// newArticleCount tracks unseen articles that have arrived since the user
// last sat at the top of the list. Drives the green favicon-dot indicator
// in App.svelte. Reset to 0 when the user is at the top of the list AND the
// tab is visible (App.svelte handles that).
export const newArticleCount = writable<number>(0);

// Backlog ledger for the Fresh / All-Unread views: ids of new articles that
// auto-poll has discovered but deliberately NOT injected into the list, so a
// user mid-scroll isn't yanked. It doubles as a dedup guard so each new
// article bumps the favicon count exactly once across repeated polls. Cleared
// (with the count) whenever the list is fully (re)loaded — e.g. mark-all-read's
// refill — at which point the held articles page in from the server naturally.
const pendingNewIds = new Set<number>();
export function clearNewArticleBacklog(): void {
  pendingNewIds.clear();
  newArticleCount.set(0);
}
export function isBacklogView(view: ActiveView): boolean {
  return view.kind === "smart" && (view.view === "fresh" || view.view === "unread");
}

// Per-article mutation stamps. A poll's top page is a snapshot taken when the
// request was sent; a star/read/later flip the user makes while it is in
// flight is newer than that snapshot, so the merge must keep the local copy
// of any article stamped after the poll started.
let mutationEpoch = 0;
const mutatedAt = new Map<number, number>();
function markMutated(ids: number[]): void {
  mutationEpoch++;
  for (const id of ids) mutatedAt.set(id, mutationEpoch);
}

// pollForNewArticles fetches the current view's top page and merges any
// articles whose id is higher than the current top into the store. Runs
// every 30s while the tab is visible; the user never has to refresh.
export async function pollForNewArticles(opts: { immediate?: boolean } = {}): Promise<number> {
  const view = get(activeView);
  // Search is a one-shot FTS lookup, not a stream — auto-refresh is
  // meaningless here and would clobber the user's results.
  if (view.kind === "search") return 0;
  if (get(articles).loading) return 0;
  const seq = articlesLoadSeq;
  const pollEpoch = mutationEpoch;
  try {
    const q = queryForView(view);
    const res = await api.listArticles({ ...q });
    // A view switch or any list load (incl. Load more) that started while this
    // request was in flight owns the list now — merging this stale top page
    // would replace another view's items or drop an appended page.
    if (seq !== articlesLoadSeq || get(activeView) !== view) return 0;
    const changedSince = (id: number) => (mutatedAt.get(id) ?? 0) > pollEpoch;
    const fresh = res.data ?? [];
    const current = get(articles);
    if (fresh.length === 0 && current.items.length === 0) return 0;

    const have = new Set(current.items.map((a) => a.id));

    // Backlog mode (Fresh / All-Unread, auto-poll only): refresh the state of
    // articles already on screen, but hold genuinely-new ones back instead of
    // injecting them — the user scrolling through cards isn't bumped to the
    // top. The new ids are remembered (dedup) and counted once; they surface
    // on the next full load (mark-all-read's refill re-queries the server).
    // `opts.immediate` (explicit "Refresh feeds now") opts out and merges now.
    if (!opts.immediate && isBacklogView(view)) {
      const freshById = new Map(fresh.map((a) => [a.id, a]));
      articles.update((s) => ({
        ...s,
        items: s.items.map((a) => (changedSince(a.id) ? a : freshById.get(a.id) ?? a)),
        loading: false,
        err: undefined,
      }));
      let added = 0;
      for (const a of fresh) {
        if (!have.has(a.id) && !pendingNewIds.has(a.id)) {
          pendingNewIds.add(a.id);
          added++;
        }
      }
      if (added > 0) {
        newArticleCount.update((n) => n + added);
        void refreshSidebar();
      }
      return added;
    }

    // Merge semantics: the server-returned top page (`fresh`) is authoritative
    // for any article whose id it contains (so read/star/dedup state flows
    // through). Existing items not in `fresh` are preserved at their natural
    // sort position — this keeps the user's scrolled-down position AND keeps
    // a currently-selected reader-pane article from disappearing when the
    // poll drops it from the top page (or the smart-view filter excludes it).
    // Sort matches the server's ORDER BY IFNULL(published_at,0) DESC, id DESC.
    const newCount = fresh.reduce((n, a) => (have.has(a.id) ? n : n + 1), 0);
    const freshIds = new Set(fresh.map((a) => a.id));
    articles.update((s) => {
      const localById = new Map(s.items.map((a) => [a.id, a]));
      const top = fresh.map((a) => (changedSince(a.id) ? localById.get(a.id) ?? a : a));
      const kept = s.items.filter((a) => !freshIds.has(a.id));
      const merged = [...top, ...kept].sort((a, b) => {
        const aPub = a.published_at ?? 0;
        const bPub = b.published_at ?? 0;
        if (bPub !== aPub) return bPub - aPub;
        return b.id - a.id;
      });
      return { ...s, items: merged, loading: false, err: undefined };
    });
    if (newCount > 0) {
      newArticleCount.update((n) => n + newCount);
      void refreshSidebar();
    }
    return newCount;
  } catch {
    return 0;
  }
}

// Monotonic guard for the article list, like smartCountsSeq: every
// loadArticles call (full load or Load-more append) stamps a sequence number
// and only the newest one may write the list, so a slow response for a view
// the user already left can't overwrite the current one. pollForNewArticles
// also checks it to drop a top page that a load overtook.
let articlesLoadSeq = 0;

// A failed Load more keeps the pages already shown. A failed full load must
// drop them: they belong to the previous view, and leaving them would render
// that view's cards under the new view's header.
function loadFailed(s: ArticleListState, append: boolean, err: unknown): ArticleListState {
  if (append) return { ...s, loading: false, err: String(err) };
  return { items: [], loading: false, hasMore: false, err: String(err) };
}

export async function loadArticles(view: ActiveView, append = false): Promise<void> {
  const seq = ++articlesLoadSeq;
  articles.update((s) => ({ ...s, loading: true, err: undefined }));
  // Search view: hit /api/search and treat the results as the article list.
  // Paged 25 at a time by offset (append=true loads the next page).
  if (view.kind === "search") {
    try {
      const offset = append ? get(articles).searchOffset ?? 0 : 0;
      const res = await api.search(view.query, SEARCH_PAGE_SIZE, offset);
      if (seq !== articlesLoadSeq) return;
      const page = (res.data ?? []) as ArticleView[];
      articles.update((s) => ({
        items: append ? [...s.items, ...page] : page,
        loading: false,
        cursor: undefined,
        searchOffset: offset + page.length,
        hasMore: page.length === SEARCH_PAGE_SIZE,
      }));
      if (!append) clearNewArticleBacklog();
    } catch (err) {
      if (seq !== articlesLoadSeq) return;
      articles.update((s) => loadFailed(s, append, err));
    }
    return;
  }
  try {
    const q = queryForView(view);
    if (append) {
      const cur = get(articles).cursor;
      if (cur) {
        q.cursor_pub = cur.pub;
        q.cursor_id = cur.id;
      }
    }
    const res = await api.listArticles(q);
    if (seq !== articlesLoadSeq) return;
    const meta = res.meta ?? {};
    // The server emits a cursor only when the page came back full, so a present
    // cursor means "Load more has something." Absent/zero → last page.
    const pub = Number(meta.next_cursor_pub ?? 0);
    const id = Number(meta.next_cursor_id ?? 0);
    const next = pub > 0 || id > 0 ? { pub, id } : undefined;
    articles.update((s) => ({
      items: append ? [...s.items, ...(res.data ?? [])] : res.data ?? [],
      loading: false,
      cursor: next,
      searchOffset: undefined,
      hasMore: !!next,
    }));
    if (!append) {
      // Switching views (or refilling after mark-all-read) resets the "new"
      // indicator and flushes the backlog ledger — the held-back articles
      // just paged in from the server, so they're no longer pending.
      clearNewArticleBacklog();
    }
  } catch (err) {
    if (seq !== articlesLoadSeq) return;
    articles.update((s) => loadFailed(s, append, err));
  }
}

// loadMore appends the next page to the current view. No-op while a load is in
// flight or when the view has no further pages. Works for both list views
// (keyset cursor) and search (offset) — loadArticles' append path picks the
// right paging mechanism.
export async function loadMore(): Promise<void> {
  const s = get(articles);
  if (s.loading || !s.hasMore) return;
  await loadArticles(get(activeView), true);
}

// After an optimistic read/unread flip we bump the All-Unread, Fresh, and
// per-folder badges client-side, but those server counts are cross-feed DEDUPED
// and WINDOWED on a cutoff the client can't reproduce (UnreadCutoff is anchored
// on the user's previous login, not just the fresh window). Marking an
// out-of-window or cross-feed-duplicate article read therefore drifts the badge,
// and the poll loop only reconciles when new articles arrive or a summary is
// pending — so a quiet session never heals. This debounced reconcile pulls the
// authoritative deduped/windowed counts back without firing a request per read.
//
// includeFeeds also re-pulls the per-feed sidebar counts: an include_siblings
// read marks cross-feed dedup copies read server-side, and those copies (often
// in other feeds, not in the loaded list) can't be counted client-side.
let countReconcileTimer: ReturnType<typeof setTimeout> | null = null;
let reconcileFeeds = false;
function scheduleCountReconcile(includeFeeds: boolean): void {
  if (countReconcileTimer) clearTimeout(countReconcileTimer);
  reconcileFeeds ||= includeFeeds;
  countReconcileTimer = setTimeout(() => {
    countReconcileTimer = null;
    if (reconcileFeeds) {
      reconcileFeeds = false;
      api.listFeeds().then((f) => feeds.set(f.data ?? []), () => {});
    }
    void refreshSmartCounts();
  }, 1000);
}

// resetSession drops everything tied to the signed-out user so the next login
// (possibly a different account on the same tab) starts clean: App.svelte
// reloads `activeView` on login, so a leftover search would replay the previous
// user's query, and their cards/badges would show until the new load landed.
// Bumping both sequence counters makes any request still in flight for the old
// session drop its response instead of writing it into the new one.
export function resetSession(): void {
  articlesLoadSeq++;
  smartCountsSeq++;
  if (countReconcileTimer) clearTimeout(countReconcileTimer);
  countReconcileTimer = null;
  reconcileFeeds = false;
  activeView.set({ kind: "smart", view: "fresh" });
  selectedArticleId.set(null);
  articles.set({ items: [], loading: false, hasMore: false });
  feeds.set([]);
  categories.set([]);
  boards.set([]);
  savedSearches.set([]);
  smartCounts.set(EMPTY_SMART_COUNTS);
  feverAPIKey.set("");
  updateInfo.set(null);
  clearNewArticleBacklog();
  mutatedAt.clear();
  clearApiCache();
}

// The service worker (public/sw.js) keeps network-first copies of
// /api/articles* and /api/feeds* in its `<version>-api` cache for offline
// reading. Those are per-user responses, so drop them when the session ends.
function clearApiCache(): void {
  const c = globalThis.caches;
  if (!c) return;
  void c
    .keys()
    .then((keys) => Promise.all(keys.filter((k) => k.endsWith("-api")).map((k) => c.delete(k))))
    .catch(() => {});
}

// Read/star toggles update the local list optimistically so the UI feels snappy.
export async function setRead(
  ids: number[],
  read: boolean,
  includeSiblings = false,
): Promise<void> {
  // Capture which items were fresh+unread BEFORE the optimistic flip so we can
  // bump smartCounts.fresh by the right delta. Fresh-eligibility is computed
  // the same way ArticleList.isFresh() does it — client-side from
  // published_at + freshWindowSeconds — so the badge tracks the visible list.
  const idSet = new Set(ids);
  const nowSec = Date.now() / 1000;
  const windowSec = get(freshWindowSeconds);
  const freshDelta = get(articles).items.reduce((n, a) => {
    if (!idSet.has(a.id)) return n;
    if (!a.published_at) return n;
    if (nowSec - a.published_at >= windowSec) return n;
    // Only count items whose is_read state is actually changing.
    if (!!a.is_read === read) return n;
    return n + 1;
  }, 0);
  // Items whose read-state actually flips AND that fall inside the All-Unread
  // window — drives the optimistic All-Unread badge update below (computed
  // pre-flip, like freshDelta).
  //
  // The window check is the point: the server counts All-Unread over a window,
  // but Starred / Read Later / Shared / board lists are unwindowed and happily
  // show articles from last week. Decrementing for one of those subtracts an
  // article the badge never counted, pushing it below the true number until
  // the debounced reconcile catches up — and that debounce keeps resetting
  // while the reader scrolls, so the wrong value can persist for as long as
  // they keep reading.
  //
  // The server's per-feed badge is windowed the same way (ListFeedsForUser), so
  // feedDelta splits the same flipped set by feed. prevRead keeps each item's
  // original state for the rollback if the request fails.
  const unreadWindowSec = get(unreadWindowSeconds);
  let flipped = 0;
  const feedDelta = new Map<number, number>();
  const prevRead = new Map<number, boolean>();
  for (const a of get(articles).items) {
    if (!idSet.has(a.id)) continue;
    prevRead.set(a.id, a.is_read);
    if (!!a.is_read === read) continue;
    if (!a.published_at) continue;
    if (nowSec - a.published_at >= unreadWindowSec) continue;
    flipped++;
    feedDelta.set(a.feed_id, (feedDelta.get(a.feed_id) ?? 0) + 1);
  }

  markMutated(ids);
  articles.update((s) => ({
    ...s,
    items: s.items.map((a) => (ids.includes(a.id) ? { ...a, is_read: read } : a)),
  }));
  if (freshDelta !== 0) {
    smartCounts.update((c) => ({
      ...c,
      fresh: Math.max(0, c.fresh + (read ? -freshDelta : freshDelta)),
    }));
  }
  try {
    await api.setRead(ids, read, includeSiblings);
  } catch (err) {
    // Roll back the optimistic read flip and the fresh-count bump; the
    // feed-unread / All-Unread updates below never ran.
    articles.update((s) => ({
      ...s,
      items: s.items.map((a) => {
        const was = prevRead.get(a.id);
        return was === undefined ? a : { ...a, is_read: was };
      }),
    }));
    if (freshDelta !== 0) {
      smartCounts.update((c) => ({
        ...c,
        fresh: Math.max(0, c.fresh + (read ? freshDelta : -freshDelta)),
      }));
    }
    throw err;
  }
  if (feedDelta.size > 0) {
    feeds.update((fs) =>
      fs.map((f) => {
        const delta = feedDelta.get(f.id);
        if (!delta) return f;
        return { ...f, unread: Math.max(0, f.unread + (read ? -delta : delta)) };
      }),
    );
  }
  // Keep the global All-Unread badge (server-computed smartCounts.unread) in
  // sync optimistically. Skip when the server omitted it (older builds, the
  // demo): totalUnread then falls back to the per-feed sum, and arithmetic on
  // undefined would yield NaN and hide the badge.
  if (flipped !== 0) {
    smartCounts.update((c) =>
      typeof c.unread === "number"
        ? { ...c, unread: Math.max(0, c.unread + (read ? -flipped : flipped)) }
        : c,
    );
  }
  // Heal any drift between the optimistic bump and the server's deduped/windowed
  // counts (All-Unread + Fresh + per-folder badges, and per-feed badges when
  // dedup siblings were swept server-side).
  scheduleCountReconcile(includeSiblings);
}

// toggleStar / toggleLater do two optimistic updates so the UI feels
// immediate:
//   1. flip the article's flag in the loaded list (already existed).
//   2. bump the sidebar's smart-count badge by ±1 (NEW — fixes the
//      reported "I have to refresh to see the count update").
// On API failure, both updates roll back to the captured prior state.
// We compute the delta from the article's PREVIOUS flag so a no-op
// toggle (same value as current) bumps by 0.

export async function toggleStar(id: number, value: boolean): Promise<void> {
  const prev = get(articles).items.find((a) => a.id === id);
  const delta = prev ? (value === !!prev.is_starred ? 0 : value ? 1 : -1) : 0;
  markMutated([id]);
  articles.update((s) => ({
    ...s,
    items: s.items.map((a) => (a.id === id ? { ...a, is_starred: value } : a)),
  }));
  if (delta !== 0) {
    // Drop any count fetch issued before this toggle: it predates the change
    // and would revert the optimistic bump. The reconcile below re-pulls.
    smartCountsSeq++;
    smartCounts.update((c) => ({ ...c, starred: Math.max(0, c.starred + delta) }));
  }
  try {
    await api.setStar(id, value);
  } catch (err) {
    // Roll back both optimistic updates.
    articles.update((s) => ({
      ...s,
      items: s.items.map((a) => (a.id === id ? { ...a, is_starred: !!prev?.is_starred } : a)),
    }));
    if (delta !== 0) {
      smartCounts.update((c) => ({ ...c, starred: Math.max(0, c.starred - delta) }));
    }
    throw err;
  }
  scheduleCountReconcile(false);
}

export async function toggleLater(id: number, value: boolean): Promise<void> {
  const prev = get(articles).items.find((a) => a.id === id);
  const delta = prev ? (value === !!prev.is_later ? 0 : value ? 1 : -1) : 0;
  markMutated([id]);
  articles.update((s) => ({
    ...s,
    items: s.items.map((a) => (a.id === id ? { ...a, is_later: value } : a)),
  }));
  if (delta !== 0) {
    // Drop any count fetch issued before this toggle: it predates the change
    // and would revert the optimistic bump. The reconcile below re-pulls.
    smartCountsSeq++;
    smartCounts.update((c) => ({ ...c, later: Math.max(0, c.later + delta) }));
  }
  try {
    await api.setLater(id, value);
  } catch (err) {
    articles.update((s) => ({
      ...s,
      items: s.items.map((a) => (a.id === id ? { ...a, is_later: !!prev?.is_later } : a)),
    }));
    if (delta !== 0) {
      smartCounts.update((c) => ({ ...c, later: Math.max(0, c.later - delta) }));
    }
    throw err;
  }
  scheduleCountReconcile(false);
}
