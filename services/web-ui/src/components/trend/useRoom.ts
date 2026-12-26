import { useLayoutEffect, useState, type RefObject } from 'react';

/** As high as is left of the page under the top of an element, and no less than min: then the page scrolls. */
export function useRoom(ref: RefObject<HTMLElement | null>, min: number, deps: unknown): number {
    const [room, setRoom] = useState(min);
    useLayoutEffect(() => {
        const el = ref.current, page = document.getElementById('main-content');
        if (!el || !page || typeof ResizeObserver === 'undefined') return;
        const fit = () => {
            const style = getComputedStyle(page);
            const top = el.getBoundingClientRect().top - page.getBoundingClientRect().top + page.scrollTop;
            setRoom(Math.max(min, Math.floor(page.clientHeight - top - Math.min(24, parseFloat(style.paddingBottom) || 0))));
        };
        const watch = new ResizeObserver(fit);
        watch.observe(page);
        fit();
        return () => watch.disconnect();
    }, [ref, min, deps]);
    return room;
}
