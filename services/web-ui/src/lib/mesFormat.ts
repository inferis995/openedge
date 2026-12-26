// Formatting and small hooks the MES pages share (kept apart from the
// components so that fast refresh keeps working).
import i18n from 'i18next';
import { useQuery } from '@tanstack/react-query';
import { mesApi, type OrderAction, type OrderStatus } from '@/api/mes';

export function useMachines() {
    return useQuery({ queryKey: ['mes-machines'], queryFn: mesApi.machines, staleTime: 30_000 });
}

/** The language on screen, for dates and figures; the browser's before it is known. */
const lang = () => i18n.language || undefined;
const missing = (v?: number | null): v is undefined | null => v === undefined || v === null;

export const pct = (v?: number | null) => (missing(v) ? '–' : v.toLocaleString(lang(), { minimumFractionDigits: 1, maximumFractionDigits: 1 }));
export const fmtNum = (v?: number | null, d = 0) => (missing(v) ? '–' : v.toLocaleString(lang(), { maximumFractionDigits: d }));
export const fmtTime = (iso?: string) => (iso ? new Date(iso).toLocaleString(lang()) : '–');

/** Day, month, hour and minute (and the year when it is not this one): a list of recent events. */
export const fmtWhen = (iso?: string | number | null) => {
    if (!iso) return '–';
    const d = new Date(iso);
    const year = d.getFullYear() === new Date().getFullYear() ? undefined : 'numeric';
    return d.toLocaleString(lang(), { day: '2-digit', month: 'short', year, hour: '2-digit', minute: '2-digit' });
};

/** A date alone ("2026-12-24"), written as the language does. */
export const fmtDay = (day?: string | null) => (day ? new Date(`${day.slice(0, 10)}T00:00:00`).toLocaleDateString(lang(), { day: '2-digit', month: 'short', year: 'numeric' }) : '–');

/** The one action of an order (or of an operation) that is drawn as the main button. */
export const MAIN_ACTION: Partial<Record<OrderStatus | 'ready', OrderAction>> = {
    planned: 'start', released: 'start', ready: 'start', running: 'complete', paused: 'resume', completed: 'close',
};

/** datetime-local value ↔ ISO. */
export const toLocalInput = (d: Date) => {
    const p = (n: number) => `${n}`.padStart(2, '0');
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
};
export const fromLocalInput = (s: string) => (s ? new Date(s).toISOString() : undefined);
