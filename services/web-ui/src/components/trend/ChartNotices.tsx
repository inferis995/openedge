import { useMemo } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { historyApi, type HistoryAnswer, type HistorySpan } from '@/api/history';
import { Loader2 } from '@/components/icons';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ErrorState } from '@/components/ui/page-state';
import type { Window } from './chart/stage';
import { formatInstant } from '@/lib/trendFormat';

/** Since when and until when there are readings of these tags. */
export function useSpan(orgId: number, ids: number[]) {
    const who = [...ids].sort((a, b) => a - b);
    return useQuery({
        queryKey: ['trend-span', orgId, who], queryFn: ({ signal }) => historyApi.range(who, signal),
        enabled: ids.length > 0, staleTime: 60_000,
    });
}

/** The nearest reading outside a window in which there is none. */
export function nearest(span: HistorySpan | undefined, ids: number[], w: Window): { at: number; which: 'last' | 'first' } | null {
    const tags = (span?.tags ?? []).filter(x => ids.includes(x.tag_id));
    const before = Math.max(...tags.flatMap(x => (x.last && x.last.time < w.from ? [x.last.time] : [])));
    if (Number.isFinite(before)) return { at: before, which: 'last' };
    const after = Math.min(...tags.flatMap(x => (x.first !== null && x.first > w.to ? [x.first] : [])));
    return Number.isFinite(after) ? { at: after, which: 'first' } : null;
}

/** Whether something was read, and whether there is a value at all, for the pens on screen. */
export function whatIsThere(answer: HistoryAnswer | undefined, ids: number[]): { read: boolean; value: boolean } {
    const shown = (answer?.series ?? []).filter(s => ids.includes(s.id));
    return {
        read: !shown.length || shown.some(s => (s.mode === 'raw' ? s.times.length > 0 : s.columns.value?.some(v => v !== null))),
        value: !shown.length || shown.some(s => s.columns.value?.some(v => v !== null) || (s.before && s.before.value !== null)),
    };
}

/** What the chart has to say instead of a curve, or over it. */
export function ChartNotices({ orgId, ids, answer, error, loading, fetching, offline, tz, onRetry, onGo }: {
    orgId: number;
    /** The pens on screen. */
    ids: number[];
    answer: HistoryAnswer | undefined;
    error: unknown;
    loading: boolean;
    fetching: boolean;
    /** Live, and nothing arrives. */
    offline: boolean;
    tz: string;
    onRetry: () => void;
    /** Shows the readings around an instant. */
    onGo: (at: number) => void;
}) {
    const { t, i18n } = useTranslation();
    const there = useMemo(() => whatIsThere(answer, ids), [answer, ids]);
    const span = useSpan(orgId, ids);
    const near = answer && !there.read && !fetching ? nearest(span.data, ids, { from: answer.start, to: answer.end }) : null;
    const unread = !!answer && !there.read && !error && (near !== null || !there.value);
    const text = near
        ? t(near.which === 'last' ? (there.value ? 'trendPage.unread_held' : 'trendPage.unread_last') : 'trendPage.unread_first', { time: formatInstant(near.at, tz, i18n.language) })
        : t('trendPage.unread_never');
    const go = (className: string) => near && <button type="button" className={className} onClick={() => onGo(near.at)}>{t('trendPage.go_to_reading')}</button>;
    return (
        <>
            {loading && (
                <div className="absolute inset-0 flex items-center justify-center text-sm text-muted-foreground" role="status">
                    <Loader2 size={20} className="mr-2 animate-spin" />{t('trendPage.loading')}
                </div>
            )}
            {!!error && !answer && <div className="absolute inset-0 overflow-auto bg-card p-4"><ErrorState title={t('trendPage.load_failed')} error={error} onRetry={onRetry} /></div>}
            {!!error && !!answer && (
                <Alert variant="warning" className="absolute inset-x-3 top-2 z-10 mx-auto flex w-auto max-w-2xl items-center gap-3 py-2">
                    <AlertDescription className="flex flex-1 flex-wrap items-center justify-between gap-2">
                        {t('trendPage.renew_failed', { time: formatInstant(answer.now, tz, i18n.language) })}
                        <Button size="sm" variant="outline" onClick={onRetry}>{t('common.retry')}</Button>
                    </AlertDescription>
                </Alert>
            )}
            {/* Beside the name of the first lane, where there is no curve. */}
            <div className="pointer-events-none absolute right-2 top-0.5 z-10 flex max-w-[70%] flex-col items-end gap-1 text-xs *:pointer-events-auto *:rounded-md *:border *:bg-card *:px-2 *:py-0.5">
                {!error && offline && <p className="border-status-warning/35 text-status-warning" role="status">{t('trendPage.live_lost')}</p>}
                {unread && there.value && <p role="status">{text}{go('ml-2 font-medium text-primary underline-offset-4 hover:underline max-sm:min-h-11')}</p>}
            </div>
            {unread && !there.value && (
                <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
                    <div className="pointer-events-auto flex max-w-3xl flex-wrap items-center justify-center gap-3 rounded-lg border bg-popover px-4 py-2 text-sm text-popover-foreground" role="status">
                        {text}
                        {near && <Button size="sm" variant="outline" onClick={() => onGo(near.at)}>{t('trendPage.go_to_reading')}</Button>}
                    </div>
                </div>
            )}
        </>
    );
}

/** Pens whose tags are not stored: what is seen of them, and where to change it. */
export function NotStored({ names }: { names: string[] }) {
    const { t } = useTranslation();
    if (!names.length) return null;
    return (
        <p className="border-b px-3 py-1.5 text-xs text-muted-foreground">
            {t('trendPage.not_stored_long', { count: names.length, names: names.slice(0, 3).join(', ') + (names.length > 3 ? '…' : '') })}{' '}
            <Link to="/history-storage" className="font-medium text-primary underline-offset-4 hover:underline">{t('trendPage.storage_settings')}</Link>
        </p>
    );
}
