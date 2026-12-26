import type { StorageChange, TagStorage } from '@/api/history';
import { buildChange, changesOf, storageErrors, type StorageDraft, type StorageError, type StorageValue } from '@/lib/storageSettings';

/** What PUT /history/storage takes at once. */
export const MAX_AT_ONCE = 1000;

/** Tags that go from the same settings to the same settings. */
export interface ChangeGroup {
    key: string;
    tags: TagStorage[];
    before: string;
    after: string;
}

export interface BulkPreview {
    /** The tags that would be different. */
    changed: TagStorage[];
    same: number;
    /** The most numerous first. */
    groups: ChangeGroup[];
    /** Why the change cannot be made, and in how many tags. */
    errors: { error: StorageError; tags: TagStorage[] }[];
}

/** What a change would do to each of some tags, told in the words of `words`. */
export function previewOf(tags: TagStorage[], draft: StorageDraft, words: (v: StorageValue, tag: TagStorage) => string): BulkPreview {
    const changed: TagStorage[] = [];
    const groups = new Map<string, ChangeGroup>();
    const errors = new Map<StorageError, TagStorage[]>();
    for (const tag of tags) {
        const change = changesOf(tag, draft);
        if (Object.keys(change).length === 0) continue;
        const after = { ...tag, ...change };
        changed.push(tag);
        const from = words(tag, tag), to = words(after, tag);
        const key = `${from}\n${to}`;
        const group = groups.get(key);
        if (group) group.tags.push(tag);
        else groups.set(key, { key, tags: [tag], before: from, after: to });
        // What is not stored has no interval to be wrong about, but the server still refuses to save it.
        const wrong = new Set(Object.values(storageErrors(after)));
        for (const e of wrong) {
            if (!after.historize && e !== 'interval_missing') continue;
            errors.set(e, [...(errors.get(e) ?? []), tag]);
        }
    }
    return {
        changed,
        same: tags.length - changed.length,
        groups: [...groups.values()].sort((a, b) => b.tags.length - a.tags.length),
        errors: [...errors].map(([error, of]) => ({ error, tags: of })),
    };
}

/** The requests that make a change: each one is taken whole or not at all. */
export function requestsFor(tags: { id: number }[], draft: StorageDraft): StorageChange[] {
    const out: StorageChange[] = [];
    for (let i = 0; i < tags.length; i += MAX_AT_ONCE) out.push(buildChange(tags.slice(i, i + MAX_AT_ONCE).map((t) => t.id), draft));
    return out;
}
