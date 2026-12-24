import { describe, expect, it } from 'vitest';
import en from './en';
import type { Tree } from './merge';

const sources = import.meta.glob<string>(['../**/*.{ts,tsx}', '!../**/*.test.{ts,tsx}'], {
    query: '?raw', import: 'default', eager: true,
});

const PLURALS = ['', '_zero', '_one', '_two', '_few', '_many', '_other'];

function has(tree: Tree, key: string): boolean {
    const parts = key.split('.');
    const last = parts.pop() as string;
    let at: string | Tree | undefined = tree;
    for (const p of parts) {
        at = typeof at === 'object' ? at[p] : undefined;
    }
    if (typeof at !== 'object') return false;
    const parent: Tree = at;
    return PLURALS.some((s) => typeof parent[last + s] === 'string' || (s === '' && typeof parent[last] === 'object'));
}

describe('the strings of the pages', () => {
    // A key that is missing is shown as it is, in the middle of the page.
    it('are all in the locales', () => {
        const missing: string[] = [];
        for (const [file, text] of Object.entries(sources)) {
            // t('a.b') and i18n.t('a.b'), not t('a.b', 'a text of its own').
            for (const m of text.matchAll(/(?:\bi18n\.|[^\w.])t\(\s*'([a-zA-Z_]\w*(?:\.\w+)+)'\s*([,)])(\s*['"`]|\s*\{\s*defaultValue)?/g)) {
                if (!m[3] && !has(en, m[1])) missing.push(`${m[1]} (${file})`);
            }
        }
        expect(missing).toEqual([]);
    });
});
