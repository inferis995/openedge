import type { TagStorage } from '@/api/history';
import { storageState, type StorageState } from '@/lib/storageSettings';

/** What the list can be narrowed to: what there is to look at. */
export const LOOKS = ['off', 'never', 'silent', 'many'] as const satisfies readonly StorageState[];
export type Look = (typeof LOOKS)[number];

export interface StorageSort {
    /** place: as the server lists them, by where they are. */
    by: 'place' | 'name' | 'readings' | 'last';
    down: boolean;
}

/** A click on a column: the interesting end first (the most readings, the oldest reading), then the other way. */
export const nextSort = (s: StorageSort, by: StorageSort['by']): StorageSort =>
    (s.by === by ? { by, down: !s.down } : { by, down: by === 'readings' });

interface Asked {
    q: string;
    look: Look | null;
    path: string;
    sort: StorageSort;
}

/** The tags asked for, and how many each narrowing would leave. */
export function pickRows(tags: TagStorage[], { q, look, path, sort }: Asked, now: number, defaultMaxS: number, lang: string) {
    const words = q.toLowerCase().split(/\s+/).filter(Boolean);
    const counts: Record<Look, number> = { off: 0, never: 0, silent: 0, many: 0 };
    const rows: TagStorage[] = [];
    for (const tag of tags) {
        if (path && tag.path !== path) continue;
        const text = `${tag.name} ${tag.code} ${tag.path} ${tag.unit}`.toLowerCase();
        if (!words.every((w) => text.includes(w))) continue;
        const state = storageState(tag, now, defaultMaxS);
        if (state !== 'ok') counts[state]++;
        if (!look || state === look) rows.push(tag);
    }
    const by: Record<StorageSort['by'], (a: TagStorage, b: TagStorage) => number> = {
        place: () => 0,
        name: (a, b) => a.name.localeCompare(b.name, lang, { numeric: true }),
        readings: (a, b) => a.readings_24h - b.readings_24h,
        last: (a, b) => (a.last_at ?? -1) - (b.last_at ?? -1),
    };
    rows.sort((a, b) => by[sort.by](a, b) * (sort.down ? -1 : 1));
    return { rows, counts };
}
