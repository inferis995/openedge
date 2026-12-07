// Registers the service worker (src/pwa/sw.ts) and tells the page when a new
// release is ready. The new version waits; the user chooses when to reload
// (UpdatePrompt), so a form being filled in is never thrown away by an update.
import { create } from 'zustand';

interface PwaState {
    /** A new release is installed and waits for the user's go-ahead. */
    updateReady: boolean;
    registration: ServiceWorkerRegistration | null;
    /** Activates the waiting release; the page reloads when it takes over. */
    applyUpdate: () => void;
}

let userAskedToReload = false;

export const usePwaStore = create<PwaState>((_set, get) => ({
    updateReady: false,
    registration: null,
    applyUpdate: () => {
        const waiting = get().registration?.waiting;
        userAskedToReload = true;
        if (waiting) {
            waiting.postMessage({ type: 'SKIP_WAITING' });
        } else {
            window.location.reload();
        }
    },
}));

/** Whether the app runs installed (from the home screen), not in a browser tab. */
export function isStandalone(): boolean {
    const nav = navigator as Navigator & { standalone?: boolean };
    return window.matchMedia?.('(display-mode: standalone)').matches || nav.standalone === true;
}

/** Events the service worker sends the page (a tap on a notification). */
export const OPEN_URL_EVENT = 'openedge:open-url';

const UPDATE_CHECK_MS = 60 * 60 * 1000;

export function registerServiceWorker(): void {
    if (!('serviceWorker' in navigator) || !import.meta.env.PROD) return;
    const sw = navigator.serviceWorker;

    // Reload once the new release controls the page — only when the user
    // asked for it: the very first install also changes the controller.
    sw.addEventListener('controllerchange', () => {
        if (userAskedToReload) {
            userAskedToReload = false;
            window.location.reload();
        }
    });
    sw.addEventListener('message', (e: MessageEvent) => {
        const msg = e.data as { type?: string; url?: string } | undefined;
        if (msg?.type === 'OPEN_URL' && typeof msg.url === 'string') {
            window.dispatchEvent(new CustomEvent(OPEN_URL_EVENT, { detail: msg.url }));
        }
    });

    const start = async () => {
        try {
            const reg = await sw.register('/sw.js', { scope: '/' });
            usePwaStore.setState({ registration: reg });
            const ready = () => usePwaStore.setState({ updateReady: true });
            if (reg.waiting && sw.controller) ready();
            reg.addEventListener('updatefound', () => {
                const w = reg.installing;
                w?.addEventListener('statechange', () => {
                    // "installed" with a controller: an update, not the first install.
                    if (w.state === 'installed' && sw.controller) ready();
                });
            });
            // A phone keeps the app open for days: look for a new release
            // every hour and whenever it comes back to the foreground.
            const check = () => {
                if (navigator.onLine) reg.update().catch(() => undefined);
            };
            setInterval(check, UPDATE_CHECK_MS);
            document.addEventListener('visibilitychange', () => {
                if (document.visibilityState === 'visible') check();
            });
        } catch (err) {
            console.warn('[PWA] service worker not registered', err);
        }
    };
    if (document.readyState === 'complete') void start();
    else window.addEventListener('load', () => void start(), { once: true });
}
