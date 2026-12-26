import type { QueryClient } from '@tanstack/react-query';

/** Reads the lots shown again: one was changed, or found changed by somebody else. */
export function rereadLots(qc: QueryClient): void {
    for (const key of ['mes-lots', 'mes-lot', 'mes-trace', 'gs1-label']) void qc.invalidateQueries({ queryKey: [key] });
}
