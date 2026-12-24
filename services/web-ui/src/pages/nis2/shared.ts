// What the tabs of the NIS2 registers share: the texts of the catalog in the
// page's language, plain days, the writes.
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { Text } from '@/api/incidents';
import type { Day, Meta } from '@/api/nis2Registers';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

const SELECT_BASE = 'h-9 rounded-md border border-input bg-background px-2 text-sm disabled:opacity-60';
export const SELECT = `${SELECT_BASE} w-full`;
/** A select among the filters of a list. */
export const SELECT_FILTER = `${SELECT_BASE} max-w-full`;

/**
 * What every tab works with. open is the record shown in a dialog ('new' for
 * one being added), kept in the address so that a deadline or a reminder can
 * link to it.
 */
export interface TabProps { org: number; manager: boolean; meta: Meta; open: string; setOpen: (id: string | number) => void }

export function useLang(): 'it' | 'en' {
    const { i18n } = useTranslation();
    return i18n.language.startsWith('en') ? 'en' : 'it';
}

/** A text of the catalog in the page's language. */
export function useText() {
    const lang = useLang();
    return (x: Text | undefined) => (x ? x[lang] || x.it || x.en : '');
}

/** A plain day, written the reader's way. Not through UTC: it would slip by one. */
export function useDay() {
    const { i18n } = useTranslation();
    return (d: Day | undefined) => (d ? new Date(`${d.slice(0, 10)}T12:00:00`).toLocaleDateString(i18n.language) : '—');
}

export function today(): Day {
    const d = new Date();
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
}

export function daysTo(day: Day): number {
    return Math.round((new Date(`${day}T12:00:00`).getTime() - new Date(`${today()}T12:00:00`).getTime()) / 86_400_000);
}

/** Who may do what and the catalog do not change with a write. */
const FIXED = ['me', 'meta'];

/** A write to the registers: every list is read again, an error is shown. */
export function useWrite<A = void, R = unknown>(fn: (a: A) => Promise<R>, onDone?: (r: R, a: A) => void) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    return useMutation({
        mutationFn: fn,
        onSuccess: (r, a) => { void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === 'nis2reg' && !FIXED.includes(String(q.queryKey[1])) }); showApiSuccess(t('nis2reg.saved')); onDone?.(r, a); },
        onError: (e) => showApiError(e, t('nis2reg.save_failed')),
    });
}
