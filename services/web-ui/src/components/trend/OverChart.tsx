import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import type { OtherPeriod } from '@/hooks/useTrendData';
import { formatApiError } from '@/lib/api-error-handler';
import { formatWindow } from '@/lib/trendFormat';
import { whatIsThere } from './readingsThere';

const ACTION = 'font-medium text-primary underline-offset-4 hover:underline max-sm:min-h-11 pointer-coarse:min-h-11';

/** A line between the bar and the chart. */
function Line({ children, action, onAction, failed }: { children: ReactNode; action?: string; onAction?: () => void; failed?: boolean }) {
    return (
        <p className="flex shrink-0 flex-wrap items-center gap-x-3 border-b px-4 py-1.5 text-xs text-muted-foreground" role={failed ? 'alert' : undefined}>
            <span className={failed ? 'text-status-warning' : undefined}>{children}</span>
            {action && <button type="button" className={ACTION} onClick={onAction}>{action}</button>}
        </p>
    );
}

/** Pens whose tags are not stored: what is seen of them, and where to change it. */
export function NotStored({ names }: { names: string[] }) {
    const { t } = useTranslation();
    if (!names.length) return null;
    return (
        <Line>
            {t('trendPage.not_stored_long', { count: names.length, names: names.slice(0, 3).join(', ') + (names.length > 3 ? '…' : '') })}{' '}
            <Link to="/history-storage" className={ACTION}>{t('trendPage.storage_settings')}</Link>
        </Line>
    );
}

/** Which period the thin curves are of, or why there are none. */
export function ComparedWith({ other, ids, tz, onOff }: { other: OtherPeriod | null; ids: number[]; tz: string; onOff: () => void }) {
    const { t, i18n } = useTranslation();
    if (!other) return null;
    if (other.error && !other.window) return <Line failed action={t('common.retry')} onAction={other.refetch}>{t('trendPage.compared_failed')} {formatApiError(other.error).message}</Line>;
    if (other.window === undefined) return null;
    const period = other.window && formatWindow(other.window.from, other.window.to, tz, i18n.language);
    return (
        <Line action={t('trendPage.compared_off')} onAction={onOff}>
            {period === null ? t('trendPage.compared_same') : t(whatIsThere(other.answer, ids).value ? 'trendPage.compared_over' : 'trendPage.compared_none', { period })}
        </Line>
    );
}

/** What is missing around the curves, when they are there. */
export function Incomplete({ what, onRetry }: { what: 'marks' | 'figures'; onRetry: () => void }) {
    const { t } = useTranslation();
    return <Line failed action={t('common.retry')} onAction={onRetry}>{t(`trendPage.${what}_failed`)}</Line>;
}
