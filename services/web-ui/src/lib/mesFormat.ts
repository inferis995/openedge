// Formatting and small hooks the MES pages share (kept apart from the
// components so that fast refresh keeps working).
import { useQuery } from '@tanstack/react-query';
import { mesApi } from '@/api/mes';

export const selectClass = 'flex h-10 w-full rounded-md border border-input bg-background px-3 py-2 text-sm disabled:cursor-not-allowed disabled:opacity-50';

export function useMachines() {
    return useQuery({ queryKey: ['mes-machines'], queryFn: mesApi.machines, staleTime: 30_000 });
}

export const pct = (v?: number | null) => (v === undefined || v === null ? '—' : `${v.toFixed(1)}`);
export const fmtNum = (v?: number | null, d = 0) => (v === undefined || v === null ? '—' : v.toLocaleString(undefined, { maximumFractionDigits: d }));
export const fmtTime = (iso?: string) => (iso ? new Date(iso).toLocaleString() : '—');

/** datetime-local value ↔ ISO. */
export const toLocalInput = (d: Date) => {
    const p = (n: number) => `${n}`.padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
};
export const fromLocalInput = (s: string) => (s ? new Date(s).toISOString() : undefined);
