// What the service worker decides, as pure functions: which requests it may
// answer from its cache, how a push becomes a notification, where a tap on
// one leads. Kept apart from sw.ts so vitest can check them (docs/modules/MOBILE.md).

/** One file of the app shell, as the build lists it. */
export interface PrecacheEntry {
    url: string;
    /** Content hash: a file whose revision did not change is not downloaded again. */
    revision: string;
}

/**
 * Paths the service worker never answers: the API and everything core-api
 * serves behind the proxy. They always go to the network, so no API data is
 * ever served stale from a cache, and no response carrying a session is
 * stored.
 */
const NETWORK_ONLY_PREFIXES = [
    '/api/', '/oauth/', '/.well-known/', '/mqtt', '/swagger', '/metrics', '/health', '/ready', '/nginx-health',
    // The frame of the imported HTML widgets: a page of its own, not the app.
    '/widget-frame.html',
];

export function isNetworkOnly(pathname: string): boolean {
    return NETWORK_ONLY_PREFIXES.some((p) => pathname === p.replace(/\/$/, '') || pathname.startsWith(p));
}

export type RouteDecision = 'shell' | 'precache' | 'network';

/**
 * How the service worker treats a request: a page navigation gets the app
 * shell (index.html), a file of the shell comes from the precache, anything
 * else — the API first of all — goes to the network untouched. So does the app
 * inside another site's page: which sites may show it is in the headers of the
 * server's answer (FRAME_ANCESTORS), not in those of the day it was cached.
 */
export function routeRequest(
    req: { method: string; url: string; mode?: string; destination?: string; headers?: { has(name: string): boolean } },
    origin: string,
    precached: ReadonlySet<string>,
): RouteDecision {
    if (req.method !== 'GET') return 'network';
    let u: URL;
    try {
        u = new URL(req.url);
    } catch {
        return 'network';
    }
    if (u.origin !== origin) return 'network';
    if (isNetworkOnly(u.pathname)) return 'network';
    // A request with credentials is never served from or stored in a cache.
    if (req.headers?.has('authorization')) return 'network';
    if (req.mode === 'navigate') return req.destination && req.destination !== 'document' ? 'network' : 'shell';
    if (precached.has(u.pathname)) return 'precache';
    return 'network';
}

/** The payload core-api sends (internal/push/payload.go). */
export interface PushPayload {
    title?: string;
    body?: string;
    tag?: string;
    url?: string;
    alarm_id?: number;
    severity?: string;
    status?: string;
    ts?: number;
    test?: boolean;
}

export interface NotificationSpec {
    title: string;
    options: {
        body: string;
        tag: string;
        icon: string;
        badge: string;
        timestamp: number;
        renotify: boolean;
        requireInteraction: boolean;
        data: { url: string; alarm_id?: number };
        lang?: string;
    };
}

/**
 * The notification a push becomes. Something is always shown — a browser
 * that receives a push and shows nothing may revoke the permission (Safari
 * does) — so a payload that cannot be read still gives a generic alarm.
 */
export function notificationFromPush(data: unknown): NotificationSpec {
    const p: PushPayload = data && typeof data === 'object' ? (data as PushPayload) : {};
    const critical = (p.severity ?? '').toLowerCase() === 'critical' && (p.status ?? 'ACTIVE') !== 'CLEARED';
    const url = safeTarget(p.url);
    return {
        title: typeof p.title === 'string' && p.title ? p.title.slice(0, 120) : 'OpenEdge',
        options: {
            body: typeof p.body === 'string' ? p.body.slice(0, 600) : '',
            tag: typeof p.tag === 'string' && p.tag ? p.tag.slice(0, 64) : 'openedge',
            icon: '/icons/icon-192.png',
            badge: '/icons/badge-96.png',
            timestamp: typeof p.ts === 'number' ? p.ts : Date.now(),
            // A newer push about the same alarm replaces the older one; a
            // critical one makes the phone ring again and stays until seen.
            renotify: critical,
            requireInteraction: critical,
            data: { url, alarm_id: typeof p.alarm_id === 'number' ? p.alarm_id : undefined },
        },
    };
}

/**
 * Where a tap on a notification may lead: a path of this application only.
 * Anything else ("//evil.example", "https://…", "javascript:") opens the
 * alarm list instead.
 */
export function safeTarget(url: unknown): string {
    if (typeof url !== 'string') return '/alarms';
    if (!url.startsWith('/') || url.startsWith('//') || url.includes('\\')) return '/alarms';
    return url.slice(0, 512);
}

/** The cache of one version of the app shell. */
export const SHELL_CACHE_PREFIX = 'openedge-shell-';

export function shellCacheName(version: string): string {
    return SHELL_CACHE_PREFIX + version;
}

/** Caches of other versions, to delete once this one is active. */
export function staleCaches(names: readonly string[], current: string): string[] {
    return names.filter((n) => n.startsWith(SHELL_CACHE_PREFIX) && n !== current);
}
