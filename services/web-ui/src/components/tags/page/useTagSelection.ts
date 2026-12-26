import { useState } from 'react';
import { MAX_BULK_TAGS, tagsApi, type TagQuery } from '@/api/tags';
import type { Tag } from '@/types';

/** As many as the server gives in one page. */
const CHUNK = 1000;

/** The tags chosen for a change of many, across the pages of the list. onScreen are the ones of the page shown. */
export function useTagSelection(onScreen: Tag[]) {
    const [chosen, setChosen] = useState<ReadonlyMap<number, Tag>>(new Map());
    const [loading, setLoading] = useState(false);
    // A tag changed after it was chosen: the bulk change says what each one
    // holds now. Adjusted during render rather than in an effect.
    const [seen, setSeen] = useState(onScreen);
    if (seen !== onScreen) {
        setSeen(onScreen);
        const fresh = onScreen.filter((t) => chosen.has(t.id));
        if (fresh.length > 0) setChosen(new Map([...chosen, ...fresh.map((t) => [t.id, t] as const)]));
    }
    return {
        chosen, loading,
        toggle: (tag: Tag) => setChosen((prev) => {
            const next = new Map(prev);
            if (!next.delete(tag.id)) next.set(tag.id, tag);
            return next;
        }),
        /** All of the rows on screen, or none of them when they all were. */
        togglePage: (tags: Tag[]) => setChosen((prev) => {
            const next = new Map(prev);
            const all = tags.every((t) => next.has(t.id));
            for (const t of tags) if (all) next.delete(t.id); else next.set(t.id, t);
            return next;
        }),
        /** Every tag the filters leave, also on the pages not seen. */
        chooseAll: async (query: TagQuery, total: number) => {
            setLoading(true);
            try {
                const next = new Map<number, Tag>();
                for (let at = 0; at < Math.min(total, MAX_BULK_TAGS); at += CHUNK) {
                    for (const t of (await tagsApi.getPage(query, CHUNK, at)).tags) next.set(t.id, t);
                }
                setChosen(next);
            } finally {
                setLoading(false);
            }
        },
        /** Tags that are no longer there. */
        drop: (ids: number[]) => setChosen((prev) => {
            const next = new Map(prev);
            for (const id of ids) next.delete(id);
            return next;
        }),
        clear: () => setChosen(new Map()),
    };
}
