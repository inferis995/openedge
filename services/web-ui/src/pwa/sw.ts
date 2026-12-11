// The service worker of the installable web UI (docs/modules/MOBILE.md).
//
// Built on its own by vite-sw-plugin.ts into dist/sw.js, with the list of
// the app shell's files (__PRECACHE_MANIFEST__) and a version made of their
// hashes (__SW_VERSION__). It:
//   - keeps the app shell (index.html, scripts, styles, icons) so the app
//     opens without network and opens fast;
//   - never touches the API: /api and the other server paths go to the
//     network, so no API data is served from a cache and no response with a
//     session in it is stored (the token lives in the page, never here);
//   - shows alarm push notifications and opens the alarm on a tap;
//   - waits, when a new version is installed, until the page asks it to take
//     over (the "new version, reload" prompt), so a page never runs on a mix
//     of two releases.
import {
    notificationFromPush, routeRequest, safeTarget, shellCacheName, staleCaches, type PrecacheEntry,
} from './swCore';

declare const __PRECACHE_MANIFEST__: PrecacheEntry[];
declare const __SW_VERSION__: string;

// The few service-worker types this file uses (the project compiles against
// the DOM library, which has no ServiceWorkerGlobalScope).
interface ExtendableEvent extends Event {
    waitUntil(p: Promise<unknown>): void;
}
interface FetchEvent extends ExtendableEvent {
    request: Request;
    respondWith(r: Response | Promise<Response>): void;
}
interface PushEvent extends ExtendableEvent {
    data: { json(): unknown; text(): string } | null;
}
interface NotificationEvent extends ExtendableEvent {
    notification: Notification & { data?: { url?: string } };
}
interface WindowClientLike {
    url: string;
    focused: boolean;
    focus(): Promise<WindowClientLike>;
    navigate?(url: string): Promise<WindowClientLike | null>;
    postMessage(msg: unknown): void;
}
interface SWScope {
    location: Location;
    registration: ServiceWorkerRegistration;
    clients: {
        matchAll(o: { type: 'window'; includeUncontrolled: boolean }): Promise<WindowClientLike[]>;
        openWindow(url: string): Promise<WindowClientLike | null>;
        claim(): Promise<void>;
    };
    skipWaiting(): Promise<void>;
    addEventListener(type: string, fn: (e: never) => void): void;
}

const sw = self as unknown as SWScope;
const MANIFEST = __PRECACHE_MANIFEST__;
const CACHE = shellCacheName(__SW_VERSION__);
const PRECACHED = new Set(MANIFEST.map((e) => e.url));
const REVISION_HEADER = 'x-openedge-revision';

/** Stores one file in the new cache, reusing an older cache's copy when its revision is the same. */
async function precacheOne(cache: Cache, entry: PrecacheEntry): Promise<void> {
    const old = await caches.match(entry.url);
    if (old && old.headers.get(REVISION_HEADER) === entry.revision) {
        await cache.put(entry.url, old);
        return;
    }
    const res = await fetch(entry.url, { cache: 'reload', credentials: 'same-origin' });
    if (!res.ok) throw new Error(`precache ${entry.url}: ${res.status}`);
    const headers = new Headers(res.headers);
    headers.set(REVISION_HEADER, entry.revision);
    await cache.put(entry.url, new Response(await res.blob(), { status: res.status, statusText: res.statusText, headers }));
}

sw.addEventListener('install', (e: ExtendableEvent) => {
    // No skipWaiting here: the new version waits for the page's go-ahead.
    e.waitUntil(caches.open(CACHE).then((cache) => Promise.all(MANIFEST.map((m) => precacheOne(cache, m)))));
});

sw.addEventListener('activate', (e: ExtendableEvent) => {
    e.waitUntil(
        caches.keys()
            .then((names) => Promise.all(staleCaches(names, CACHE).map((n) => caches.delete(n))))
            .then(() => sw.clients.claim()),
    );
});

sw.addEventListener('message', (e: MessageEvent) => {
    if (e.data && (e.data as { type?: string }).type === 'SKIP_WAITING') {
        void sw.skipWaiting();
    }
});

sw.addEventListener('fetch', (e: FetchEvent) => {
    const decision = routeRequest(e.request, sw.location.origin, PRECACHED);
    if (decision === 'network') return; // the browser's own fetch, no cache involved
    if (decision === 'shell') {
        // Every page of the single-page app is index.html; from the cache, so
        // it opens offline, and from the same release as the scripts cached
        // with it. The network only when the cache has none (first visit).
        e.respondWith(
            caches.open(CACHE).then(async (cache) => (await cache.match('/index.html')) ?? fetch(e.request)),
        );
        return;
    }
    e.respondWith(
        caches.open(CACHE).then(async (cache) => {
            const url = new URL(e.request.url);
            return (await cache.match(url.pathname)) ?? fetch(e.request);
        }),
    );
});

sw.addEventListener('push', (e: PushEvent) => {
    const read = (): unknown => {
        try {
            return e.data ? e.data.json() : null;
        } catch {
            return null;
        }
    };
    const n = notificationFromPush(read());
    e.waitUntil(sw.registration.showNotification(n.title, n.options as NotificationOptions));
});

sw.addEventListener('notificationclick', (e: NotificationEvent) => {
    e.notification.close();
    const target = safeTarget(e.notification.data?.url);
    e.waitUntil((async () => {
        const wins = await sw.clients.matchAll({ type: 'window', includeUncontrolled: true });
        const own = wins.find((w) => new URL(w.url).origin === sw.location.origin);
        if (own) {
            // The open app goes to the alarm itself (the router, no reload);
            // the sign-in page, if that is where it is, keeps it for after.
            own.postMessage({ type: 'OPEN_URL', url: target });
            await own.focus();
            return;
        }
        await sw.clients.openWindow(target);
    })());
});
