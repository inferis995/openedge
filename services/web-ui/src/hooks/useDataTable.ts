import { useMemo, useState } from 'react';

// The state of a list page's table (components/ui/data-table): which
// columns show, which page of rows.

export interface ColumnOption {
    id: string;
    label: string;
    /** Columns that cannot be hidden (the name). */
    locked?: boolean;
}

/**
 * Which columns a table shows, remembered per table on this browser.
 * `defaultHidden`: the columns hidden until the user picks otherwise.
 */
export function useColumnVisibility(tableId: string, columns: ColumnOption[], defaultHidden: string[] = []) {
    const storageKey = `openedge.table.${tableId}.hidden`;
    const [hidden, setHidden] = useState<string[]>(() => {
        try {
            const saved = localStorage.getItem(storageKey);
            return saved ? (JSON.parse(saved) as string[]) : defaultHidden;
        } catch {
            return defaultHidden;
        }
    });
    const toggle = (id: string) => {
        setHidden((prev) => {
            const next = prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id];
            try { localStorage.setItem(storageKey, JSON.stringify(next)); } catch { /* storage blocked */ }
            return next;
        });
    };
    const isVisible = (id: string) => !hidden.includes(id) || !!columns.find((c) => c.id === id)?.locked;
    return { columns, isVisible, toggle };
}

/** A page of rows out of a list, reset to the first page when the list changes length. */
export function usePagination<T>(rows: T[], pageSize = 25) {
    const [page, setPage] = useState(0);
    const pages = Math.max(1, Math.ceil(rows.length / pageSize));
    const current = Math.min(page, pages - 1);
    const visible = useMemo(() => rows.slice(current * pageSize, (current + 1) * pageSize), [rows, current, pageSize]);
    return { page: current, pages, setPage, visible, total: rows.length, pageSize };
}

