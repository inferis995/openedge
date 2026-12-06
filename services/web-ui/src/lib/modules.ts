// What the module catalog (GET /api/modules/catalog) says about pages and
// dependencies. Pure functions over the catalog, so the menu filter, the route
// guard and the Modules page share one reading of it — and a new pack on the
// server needs nothing here.
import type { ModuleCatalog, ModuleName } from '@/api/modules';

/**
 * The module owning a page, or null when no module claims it. Detail pages
 * (/oee-profiles/4) belong to their section; the dashboard ("/") only to
 * itself, since every path starts with "/".
 */
export function moduleForPath(catalog: ModuleCatalog | null | undefined, path: string): string | null {
    if (!catalog) return null;
    let best: string | null = null;
    let bestLen = -1;
    for (const m of catalog.modules) {
        for (const p of m.nav_paths) {
            const hit = p === '/' ? path === '/' : path === p || path.startsWith(p + '/');
            if (hit && p.length > bestLen) {
                best = m.key;
                bestLen = p.length;
            }
        }
    }
    return best;
}

/**
 * Whether a page may be shown: its module is core or enabled. Null enabled
 * (loading, or a global admin who sees everything) allows every page.
 */
export function isPathEnabled(
    catalog: ModuleCatalog | null | undefined,
    enabled: Set<string> | null | undefined,
    path: string,
): boolean {
    if (!catalog || !enabled) return true;
    const key = moduleForPath(catalog, path);
    if (!key) return true;
    const mod = catalog.modules.find((m) => m.key === key);
    return !!mod?.core || enabled.has(key);
}

function closure(catalog: ModuleCatalog, key: string, next: (k: string) => string[]): string[] {
    const seen = new Set<string>();
    const walk = (k: string) => {
        for (const n of next(k)) {
            if (!seen.has(n)) {
                seen.add(n);
                walk(n);
            }
        }
    };
    walk(key);
    // Catalog order, so lists read the same everywhere.
    return catalog.modules.map((m) => m.key).filter((k) => seen.has(k));
}

/** Every module key needs, directly or through others. */
export function dependenciesOf(catalog: ModuleCatalog, key: string): string[] {
    return closure(catalog, key, (k) => catalog.modules.find((m) => m.key === k)?.requires ?? []);
}

/** Every module that needs key, directly or through others. */
export function dependentsOf(catalog: ModuleCatalog, key: string): string[] {
    return closure(catalog, key, (k) => catalog.modules.filter((m) => m.requires.includes(k)).map((m) => m.key));
}

/** A catalog label in the interface language (Italian or English). */
export function localName(name: ModuleName | undefined, lang: string | undefined): string {
    if (!name) return '';
    return (lang ?? '').toLowerCase().startsWith('it') ? name.it || name.en : name.en || name.it;
}
