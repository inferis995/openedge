import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import type { Scene } from './chart/scene';

/** The box of a chart: how many values it can show, and the scales it last drew. */
export function useChartBox() {
    const [points, setPoints] = useState(0);
    const watch = useRef<ResizeObserver | null>(null);
    const scene = useRef<Scene | null>(null);
    const ref = useCallback((el: HTMLElement | null) => {
        watch.current?.disconnect();
        if (!el || typeof ResizeObserver === 'undefined') return;
        // By steps: a panel opened beside it is not another question.
        const fit = () => { if (el.clientWidth > 0) setPoints(Math.min(2000, Math.max(400, Math.ceil(el.clientWidth / 200) * 200))); };
        watch.current = new ResizeObserver(fit);
        watch.current.observe(el);
        fit();
    }, []);
    return { ref, points, scene: useCallback(() => scene.current, []), onScene: useCallback((s: Scene | null) => { scene.current = s; }, []) };
}

function media(query: string) {
    return {
        subscribe: (f: () => void) => {
            const q = window.matchMedia(query);
            q.addEventListener?.('change', f);
            return () => q.removeEventListener?.('change', f);
        },
        matches: () => window.matchMedia(query).matches,
    };
}
const wide = media('(min-width: 1024px)');
/** There is room for the list of tags beside the chart. */
export const useWide = () => useSyncExternalStore(wide.subscribe, wide.matches, () => true);
const coarse = media('(pointer: coarse)');
/** Touched with a finger: what is pressed is bigger. */
export const useCoarse = () => useSyncExternalStore(coarse.subscribe, coarse.matches, () => false);

type Wide<T> = T extends number ? number : boolean;
/** A preference of this browser: how the page is arranged. */
export function useKept<T extends number | boolean>(key: string, first: T): [Wide<T>, (v: Wide<T>) => void] {
    const [value, setValue] = useState<Wide<T>>(() => {
        try {
            const v = JSON.parse(localStorage.getItem(key) ?? 'null') as unknown;
            return (typeof v === typeof first ? v : first) as Wide<T>;
        } catch { return first as Wide<T>; }
    });
    const keep = useCallback((v: Wide<T>) => {
        setValue(v);
        try { localStorage.setItem(key, JSON.stringify(v)); } catch { /* only for this time, then */ }
    }, [key]);
    return [value, keep];
}

/** The chart alone on the screen, also where the browser refuses the real full screen (inside a frame). */
export function useFullscreen(): [boolean, () => void] {
    const [on, setOn] = useState(false);
    useEffect(() => {
        if (!on) return;
        const left = () => { if (!document.fullscreenElement) setOn(false); };
        const key = (e: KeyboardEvent) => { if (e.key === 'Escape' && !e.defaultPrevented && !document.fullscreenElement && !document.querySelector('[role=dialog]')) setOn(false); };
        document.addEventListener('fullscreenchange', left);
        window.addEventListener('keydown', key);
        return () => {
            document.removeEventListener('fullscreenchange', left);
            window.removeEventListener('keydown', key);
            if (document.fullscreenElement) void document.exitFullscreen();
        };
    }, [on]);
    const toggle = useCallback(() => {
        setOn(v => {
            if (!v) document.documentElement.requestFullscreen?.().catch(() => { /* then only over the page */ });
            return !v;
        });
    }, []);
    return [on, toggle];
}
