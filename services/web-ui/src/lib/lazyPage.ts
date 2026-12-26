import { createElement, lazy, type ComponentType } from 'react';

const RELOADED_AT = 'openedge.chunk-reload';
const RELOAD_EVERY_MS = 60_000;
/** Long enough for the error to be on screen before the next attempt is ready. */
const NEXT_ATTEMPT_MS = 1000;

/** Whether the page can be loaded again. A reload without the server ends on
 *  the browser's own error page, and on a panel without a keyboard it stays
 *  there: the application that is open is worth more. */
async function serverAnswers(): Promise<boolean> {
    if (!navigator.onLine) return false;
    try {
        return (await fetch('/index.html', { cache: 'no-store' })).ok;
    } catch {
        return false;
    }
}

/** Loads a part of the application. A part that is not there any more, from a
 *  server that answers, means that it was updated while this page was open: the
 *  page is loaded again, once a minute at most, so that it does not reload for
 *  ever. Otherwise it is the error, with its retry. */
export async function loadPart<T>(load: () => Promise<T>, reload: () => void = () => window.location.reload()): Promise<T> {
    try {
        return await load();
    } catch (err) {
        if (!await serverAnswers()) throw err;
        const now = Date.now();
        try {
            const last = Number(sessionStorage.getItem(RELOADED_AT)) || 0;
            if (now - last < RELOAD_EVERY_MS) throw err;
            sessionStorage.setItem(RELOADED_AT, String(now));
        } catch {
            throw err; // also without storage: nothing would stop a second reload
        }
        reload();
        return new Promise<T>(() => { /* the page is going away */ });
    }
}

/** A page in a file of its own, downloaded when it is first opened: the
 *  file's default export, or the one named. After a download that failed,
 *  PageErrorBoundary's retry downloads it again. */
export function lazyPage<M extends { default: unknown }>(load: () => Promise<M>): M['default'];
export function lazyPage<M, K extends keyof M>(load: () => Promise<M>, name: K): M[K];
export function lazyPage(load: () => Promise<Record<string, unknown>>, name = 'default'): unknown {
    const attempt = () => lazy(async () => {
        try {
            return { default: (await loadPart(load))[name] as ComponentType };
        } catch (err) {
            // Not at once: React draws this page again to find out how it
            // ended, and would start another download instead of showing the
            // error.
            setTimeout(() => { page = attempt(); }, NEXT_ATTEMPT_MS);
            throw err;
        }
    });
    let page = attempt();
    return function LazyPage(props: object) {
        return createElement(page, props);
    };
}
