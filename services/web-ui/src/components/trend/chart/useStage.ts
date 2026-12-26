import { useEffect, useState } from 'react';
import type { Stage } from './stage';

/** Draws a figure again when the readings or the cursor change; readings, a few times a second at most. */
export function useStage(stage: Stage, cursor = true, every = 250): Stage {
    const [, again] = useState(0);
    useEffect(() => {
        let timer: ReturnType<typeof setTimeout> | undefined;
        let frame = 0;
        const next = () => again(n => n + 1);
        const offData = stage.subscribe('data', () => { timer ??= setTimeout(() => { timer = undefined; next(); }, every); });
        const offCursor = cursor ? stage.subscribe('cursor', () => { frame ||= requestAnimationFrame(() => { frame = 0; next(); }); }) : undefined;
        return () => { offData(); offCursor?.(); clearTimeout(timer); cancelAnimationFrame(frame); };
    }, [stage, cursor, every]);
    return stage;
}
