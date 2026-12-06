import { describe, expect, it } from 'vitest';
import type { ModuleCatalog } from '@/api/modules';
import { dependenciesOf, dependentsOf, isPathEnabled, localName, moduleForPath } from './modules';

const n = (s: string) => ({ it: s, en: s });
const catalog: ModuleCatalog = {
    packs: [
        { key: 'core', name: n('Core'), description: n(''), core: true },
        { key: 'production', name: n('Produzione'), description: n(''), core: false },
    ],
    modules: [
        { key: 'platform', name: n('P'), description: n(''), pack: 'core', core: true, requires: [], nav_paths: ['/', '/system'], api_prefixes: [] },
        { key: 'synoptics', name: n('S'), description: n(''), pack: 'core', core: true, requires: [], nav_paths: ['/synoptics'], api_prefixes: [] },
        { key: 'oee', name: { it: 'OEE it', en: 'OEE en' }, description: n(''), pack: 'production', core: false, requires: ['shifts'], nav_paths: ['/oee-profiles'], api_prefixes: [] },
        { key: 'shifts', name: n('Turni'), description: n(''), pack: 'production', core: false, requires: [], nav_paths: ['/shifts'], api_prefixes: [] },
        { key: 'equipment', name: n('E'), description: n(''), pack: 'buildings', core: false, requires: [], nav_paths: [], api_prefixes: [] },
    ],
};

describe('module catalog', () => {
    it('finds the module of a page and of its detail pages', () => {
        expect(moduleForPath(catalog, '/oee-profiles')).toBe('oee');
        expect(moduleForPath(catalog, '/oee-profiles/4')).toBe('oee');
        expect(moduleForPath(catalog, '/')).toBe('platform');
        expect(moduleForPath(catalog, '/tags')).toBeNull();
        expect(moduleForPath(catalog, '/shiftsx')).toBeNull();
        expect(moduleForPath(null, '/shifts')).toBeNull();
    });

    it('hides only the pages of switched-off vertical modules', () => {
        const enabled = new Set(['platform', 'shifts']);
        expect(isPathEnabled(catalog, enabled, '/oee-profiles')).toBe(false);
        expect(isPathEnabled(catalog, enabled, '/shifts')).toBe(true);
        // Core is on even when the set (wrongly) leaves it out.
        expect(isPathEnabled(catalog, enabled, '/synoptics/3')).toBe(true);
        expect(isPathEnabled(catalog, null, '/oee-profiles')).toBe(true);
    });

    it('follows dependencies both ways', () => {
        expect(dependenciesOf(catalog, 'oee')).toEqual(['shifts']);
        expect(dependentsOf(catalog, 'shifts')).toEqual(['oee']);
        expect(dependentsOf(catalog, 'oee')).toEqual([]);
    });

    it('names in the interface language', () => {
        expect(localName({ it: 'OEE it', en: 'OEE en' }, 'it-IT')).toBe('OEE it');
        expect(localName({ it: 'OEE it', en: 'OEE en' }, 'en')).toBe('OEE en');
    });
});
