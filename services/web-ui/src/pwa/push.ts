// Web Push on this device: whether it can, whether it is on, turning it on
// and off. The subscription is the browser's; the server keeps its endpoint
// and keys for the signed-in user (api/push.ts). No token ever reaches the
// service worker.
import { pushApi } from '@/api/push';

/** Where push stands on this device. */
export type PushSupport =
    | 'supported'
    /** No service worker / PushManager / Notification: an old browser, or iOS in a tab. */
    | 'unsupported'
    /** iOS/iPadOS: Web Push only for an app added to the home screen (16.4+). */
    | 'ios-needs-install'
    /** Served over plain http from a non-local address: browsers allow push on https only. */
    | 'insecure';

export function pushSupport(): PushSupport {
    if (typeof window === 'undefined') return 'unsupported';
    if (!window.isSecureContext) return 'insecure';
    const ua = navigator.userAgent;
    const ios = /iPad|iPhone|iPod/.test(ua) || (ua.includes('Macintosh') && navigator.maxTouchPoints > 1);
    const standalone = window.matchMedia?.('(display-mode: standalone)').matches
        || (navigator as Navigator & { standalone?: boolean }).standalone === true;
    const has = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
    if (ios && !standalone) return 'ios-needs-install';
    return has ? 'supported' : 'unsupported';
}

/** The applicationServerKey: base64url → bytes. */
export function urlBase64ToUint8Array(base64: string): Uint8Array<ArrayBuffer> {
    const padded = (base64 + '='.repeat((4 - (base64.length % 4)) % 4)).replace(/-/g, '+').replace(/_/g, '/');
    const raw = atob(padded);
    const out = new Uint8Array(new ArrayBuffer(raw.length));
    for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
    return out;
}

/** A name for this device, from its browser ("Chrome · Android"). */
export function defaultDeviceName(ua: string = navigator.userAgent): string {
    const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android'
        : /Windows/.test(ua) ? 'Windows' : /Mac OS X|Macintosh/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : '';
    const browser = /Edg\//.test(ua) ? 'Edge' : /SamsungBrowser/.test(ua) ? 'Samsung Internet'
        : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'Browser';
    return os ? `${browser} · ${os}` : browser;
}

async function registration(): Promise<ServiceWorkerRegistration> {
    const reg = await navigator.serviceWorker.getRegistration('/');
    if (reg) return reg;
    // Development has no service worker of its own; the production build
    // registers it at start (pwa/register.ts).
    return navigator.serviceWorker.ready;
}

/** This device's current subscription, if any. */
export async function currentSubscription(): Promise<PushSubscription | null> {
    if (pushSupport() !== 'supported') return null;
    const reg = await navigator.serviceWorker.getRegistration('/');
    return reg ? reg.pushManager.getSubscription() : null;
}

export class PushError extends Error {
    constructor(public code: 'denied' | 'disabled' | 'unsupported', message: string) {
        super(message);
    }
}

/**
 * Turns push on for this device: asks the permission (it must follow a tap),
 * subscribes with the server's key and hands the subscription to the server.
 * An old subscription made with another key is replaced.
 */
export async function enablePush(deviceName: string, userId?: number): Promise<void> {
    if (pushSupport() !== 'supported') throw new PushError('unsupported', 'push is not supported here');
    const cfg = await pushApi.config();
    if (!cfg.enabled) throw new PushError('disabled', cfg.reason);
    const perm = await Notification.requestPermission();
    if (perm !== 'granted') throw new PushError('denied', 'permission denied');
    const reg = await registration();
    const key = urlBase64ToUint8Array(cfg.public_key);
    let sub = await reg.pushManager.getSubscription();
    if (sub && !sameKey(sub, key)) {
        await sub.unsubscribe();
        sub = null;
    }
    if (!sub) {
        sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key });
    }
    await pushApi.subscribe(sub.toJSON(), deviceName || defaultDeviceName());
    rememberSubscription(userId, sub.endpoint);
}

function sameKey(sub: PushSubscription, key: Uint8Array): boolean {
    const own = sub.options?.applicationServerKey;
    if (!own) return true; // the browser does not say: keep it
    const a = new Uint8Array(own);
    return a.length === key.length && a.every((b, i) => b === key[i]);
}

/** Turns push off for this device, here and on the server. */
export async function disablePush(): Promise<void> {
    const sub = await currentSubscription();
    if (!sub) return;
    try {
        await pushApi.removeEndpoint(sub.endpoint);
    } finally {
        await sub.unsubscribe();
        rememberSubscription(undefined, null);
    }
}

const SUBSCRIBED_KEY = 'openedge.push.subscribed';

/** Remembers which user this device subscribed for, and with which endpoint. */
function rememberSubscription(userId: number | undefined, endpoint: string | null): void {
    try {
        if (!endpoint || userId == null) localStorage.removeItem(SUBSCRIBED_KEY);
        else localStorage.setItem(SUBSCRIBED_KEY, JSON.stringify({ userId, endpoint }));
    } catch {
        // Blocked storage: no automatic renewal, the settings page still works.
    }
}

function rememberedSubscription(): { userId: number; endpoint: string } | null {
    try {
        return JSON.parse(localStorage.getItem(SUBSCRIBED_KEY) || 'null');
    } catch {
        return null;
    }
}

/**
 * Keeps the server in step with this device: a subscription the browser
 * renewed on its own (it may, without telling the page) is sent again —
 * only for the user who turned push on here, so that another person signing
 * in on the same phone does not start receiving alarms they never asked for.
 * Called when the app starts with a session.
 */
export async function resyncPush(userId: number | undefined): Promise<void> {
    try {
        const sub = await currentSubscription();
        const known = rememberedSubscription();
        if (!sub || userId == null || !known || known.userId !== userId || known.endpoint === sub.endpoint) return;
        if (Notification.permission !== 'granted') return;
        await pushApi.subscribe(sub.toJSON(), '');
        rememberSubscription(userId, sub.endpoint);
    } catch {
        // Offline or push off on the server: the next start tries again.
    }
}

const LOGOUT_KEY = 'openedge.push.unsubscribeOnLogout';

/** Whether signing out on this device also stops its notifications. */
export function unsubscribeOnLogout(): boolean {
    try {
        return localStorage.getItem(LOGOUT_KEY) === '1';
    } catch {
        return false;
    }
}

export function setUnsubscribeOnLogout(on: boolean): void {
    try {
        localStorage.setItem(LOGOUT_KEY, on ? '1' : '0');
    } catch {
        // Blocked storage: the default (keep notifications) applies.
    }
}
