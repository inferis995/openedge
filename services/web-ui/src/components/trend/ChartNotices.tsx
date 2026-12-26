import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { HistoryAnswer } from '@/api/history';
import { Loader2 } from '@/components/icons';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ErrorState } from '@/components/ui/page-state';
import { renewal } from '@/hooks/useTrendData';
import { formatApiError } from '@/lib/api-error-handler';
import { formatInstant, formatSpan } from '@/lib/trendFormat';
import type { Stage } from './chart/stage';
import { useStage } from './chart/useStage';
import { cameLive, nearest, useSpan, whatIsThere } from './readingsThere';

/** What the chart has to say instead of a curve, or over it. */
export function ChartNotices({ orgId, stage, ids, answer, error, loading, settled, fetching, offline, tz, onRetry, onGo }: {
    orgId: number;
    stage: Stage;
    /** The pens on screen. */
    ids: number[];
    answer: HistoryAnswer | undefined;
    error: unknown;
    loading: boolean;
    /** The answer is to the period asked for: until then the curves are of the one before. */
    settled: boolean;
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
                        {settled ? t('trendPage.renew_failed', { time: formatInstant(answer.now, tz, i18n.language) }) : `${t('trendPage.load_failed')}. ${formatApiError(error).message}`}
                        <Button size="sm" variant="outline" onClick={onRetry}>{t('common.retry')}</Button>
                    </AlertDescription>
                </Alert>
            )}
            {/* Beside the name of the first lane, where there is no curve. */}
            <div className="pointer-events-none absolute right-2 top-0.5 z-10 flex max-w-[70%] flex-col items-end gap-1 text-xs *:pointer-events-auto *:rounded-md *:border *:bg-card *:px-2 *:py-0.5">
                {!error && !loading && !settled && <Late><p className="flex items-center gap-1.5 text-muted-foreground" role="status"><Loader2 size={16} className="animate-spin" />{t('trendPage.loading')}</p></Late>}
                {!error && offline && <p className="border-status-warning/35 text-status-warning" role="status">{t('trendPage.live_lost', { every: formatSpan(renewal(answer ? answer.end - answer.start : 0), i18n.language) })}</p>}
                {unread && there.value && <Until stage={stage} ids={ids}><p role="status">{text}{go('ml-2 font-medium text-primary underline-offset-4 hover:underline max-sm:min-h-11 pointer-coarse:min-h-11')}</p></Until>}
            </div>
            {unread && !there.value && (
                <Until stage={stage} ids={ids}>
                    <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-4">
                        <div className="pointer-events-auto flex max-w-3xl flex-wrap items-center justify-center gap-3 rounded-lg border bg-popover px-4 py-2 text-sm text-popover-foreground" role="status">
                            {text}
                            {near && <Button size="sm" variant="outline" onClick={() => onGo(near.at)}>{t('trendPage.go_to_reading')}</Button>}
                        </div>
                    </div>
                </Until>
            )}
        </>
    );
}

/** Only what takes long enough to be noticed. */
function Late({ children }: { children: ReactNode }) {
    const [late, setLate] = useState(false);
    useEffect(() => {
        const id = setTimeout(() => setLate(true), 400);
        return () => clearTimeout(id);
    }, []);
    return late ? children : null;
}

/** There was nothing to read, until something comes live. */
function Until({ stage, ids, children }: { stage: Stage; ids: number[]; children: ReactNode }) {
    useStage(stage, false, 1000);
    return cameLive(stage, ids) ? null : children;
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
