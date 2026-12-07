import { useCallback, useMemo, useState } from 'react';
import type { CustomEntity, CustomFieldDef, CustomQuery } from '@/api/customFields';
import { useCustomFields } from '@/hooks/useCustomFields';
import type { ColumnOption } from '@/hooks/useDataTable';
import { fieldLabel } from '@/lib/customFields';

/** One filter on a custom field: op eq (one of, "a|b"), min, max, has. */
export interface CustomFilter {
    key: string;
    op: 'eq' | 'min' | 'max' | 'has';
    value: string;
}

/**
 * The custom-field side of a list page: its fields as columns (hidden until
 * chosen), the filters and the sort the server applies (cf.<key>=…,
 * sort=cf.<key>), and the query they make for the list's request.
 */
export function useCustomList(entity: CustomEntity, enabled = true) {
    const { defs, role, lang } = useCustomFields(entity, enabled);
    const [filters, setFilters] = useState<CustomFilter[]>([]);
    const [sort, setSort] = useState<{ key: string; desc: boolean } | null>(null);

    const query: CustomQuery = useMemo(() => {
        const q: CustomQuery = {};
        for (const f of filters) {
            const name = f.op === 'eq' ? `cf.${f.key}` : `cf.${f.key}.${f.op}`;
            q[name] = f.value;
        }
        if (sort && defs.some((d) => d.key === sort.key)) q.sort = `${sort.desc ? '-' : ''}cf.${sort.key}`;
        return q;
    }, [filters, sort, defs]);

    const setFilter = useCallback((key: string, op: CustomFilter['op'], value: string) => {
        setFilters((prev) => {
            const rest = prev.filter((f) => !(f.key === key && f.op === op));
            return value === '' ? rest : [...rest, { key, op, value }];
        });
    }, []);
    const clearFilters = useCallback(() => setFilters([]), []);

    /** Click on a column's header: ascending, descending, off. */
    const toggleSort = useCallback((key: string) => {
        setSort((s) => (!s || s.key !== key ? { key, desc: false } : !s.desc ? { key, desc: true } : null));
    }, []);

    const columns: ColumnOption[] = useMemo(() => defs.map((d) => ({ id: `cf.${d.key}`, label: fieldLabel(d, lang) })), [defs, lang]);
    const byColumn = useMemo(() => new Map<string, CustomFieldDef>(defs.map((d) => [`cf.${d.key}`, d])), [defs]);

    return { defs, role, lang, filters, setFilter, clearFilters, sort, toggleSort, query, columns, byColumn, active: filters.length > 0 };
}
