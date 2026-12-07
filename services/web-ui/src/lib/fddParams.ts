// The parameters of an FDD rule on a unit (internal/fdd/library.go): the
// library gives each one a default and a unit; the unit stores only the
// values that differ from it.
import type { FddParam } from '@/api/buildings';

/** The value the rule uses: the unit's own, else the library's default. */
export function effectiveParams(defs: FddParam[], overrides: Record<string, number> | undefined): Record<string, number> {
    const out: Record<string, number> = {};
    for (const d of defs) out[d.key] = overrides?.[d.key] ?? d.default;
    return out;
}

/** What to store: the values that differ from the default (blank or invalid fields fall back to it). */
export function paramOverrides(defs: FddParam[], values: Record<string, string | number>): Record<string, number> {
    const out: Record<string, number> = {};
    for (const d of defs) {
        const raw = values[d.key];
        const v = typeof raw === 'number' ? raw : Number(String(raw ?? '').replace(',', '.'));
        if (raw === '' || raw === undefined || !Number.isFinite(v)) continue;
        if (v !== d.default) out[d.key] = v;
    }
    return out;
}

/** Seconds as the persistence field shows them: whole minutes when they are, else seconds. */
export function persistenceParts(s: number): { value: number; unit: 's' | 'min' } {
    return s > 0 && s % 60 === 0 ? { value: s / 60, unit: 'min' } : { value: s, unit: 's' };
}
