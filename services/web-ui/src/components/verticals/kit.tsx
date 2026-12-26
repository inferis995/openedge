// The pieces the vertical pages (production, energy, utility, buildings,
// maintenance, compliance) and the mobile pages share: a KPI tile
// with its unit, period and formula, a help bubble, the connection banner.
import type { IconType } from '@/components/icons';
import type { ReactNode } from 'react';
import { Info, ServerOff, WifiOff } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Skeleton } from '@/components/ui/skeleton';
import { TableCell, TableRow } from '@/components/ui/table';
import { ErrorState } from '@/components/ui/page-state';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { connectionState } from '@/lib/connection';
import { coverageText, isPartial } from '@/lib/coverage';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';

/**
 * A small "i" that opens a short explanation: how a KPI is computed, what a
 * field means. A popover rather than a hover tooltip, so it works with a
 * finger on a tablet as well as with a mouse.
 */
export function InfoTip({ children, label, className }: { children: ReactNode; label?: string; className?: string }) {
    const { t } = useTranslation();
    return (
        <Popover>
            <PopoverTrigger asChild>
                <button type="button" aria-label={label ?? t('vx.how_computed')}
                    className={cn('inline-flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground', className)}>
                    <Info className="size-4" aria-hidden />
                </button>
            </PopoverTrigger>
            <PopoverContent className="w-80 text-sm leading-relaxed" align="start">{children}</PopoverContent>
        </Popover>
    );
}

const TONE_TEXT: Record<StatusTone, string> = {
    good: '', // on target is the normal state: the figure stays black
    warning: 'text-status-warning',
    critical: 'text-status-critical',
    info: 'text-status-info',
    neutral: '',
};

/**
 * A KPI: what it is, the figure with its unit, the period it covers, and —
 * behind the "i" — the formula. The tone colours the figure only when it
 * means something (scrap above zero, a fault, a target missed).
 */
export function KpiTile({ label, value, unit, period, help, tone, className, size = 'md' }: {
    label: ReactNode;
    value: ReactNode;
    unit?: ReactNode;
    /** "ultimi 7 giorni", "turno corrente", "dicembre 2026". */
    period?: ReactNode;
    /** The formula or the meaning, shown in a popover. */
    help?: ReactNode;
    tone?: StatusTone;
    /** Accepted and not drawn: the name says what it is, and a row of six little drawings says nothing. */
    icon?: IconType;
    className?: string;
    /** 'lg' for the operator panel and the phone: bigger figure. */
    size?: 'md' | 'lg';
}) {
    return (
        <div className={cn('min-w-0 flex flex-col rounded-lg border bg-card px-4 py-3', className)} data-slot="kpi-tile">
            <div className="flex min-h-5 items-start gap-1">
                <div className="min-w-0 flex-1 text-sm leading-5 text-muted-foreground">{label}</div>
                {help && <InfoTip className="-my-1 -mr-1">{help}</InfoTip>}
            </div>
            <div className={cn('mt-auto pt-1 font-semibold leading-tight', size === 'lg' ? 'text-3xl' : 'text-2xl', tone && TONE_TEXT[tone], value === '–' && 'text-muted-foreground')}>
                <span className="break-words">{value}</span>
                {/* In a narrow tile a long unit goes under its figure. */}
                {unit && <span className="text-sm font-medium text-muted-foreground"> {unit}</span>}
            </div>
            {period && <div className="mt-0.5 text-xs text-muted-foreground">{period}</div>}
        </div>
    );
}

/** Under a figure that is of part of the time only: how much of it. Nothing under one that stands for the whole. */
export function PartNote({ coverage }: { coverage: number | null | undefined }) {
    const { t, i18n } = useTranslation();
    if (!isPartial(coverage)) return null;
    return <span className="block text-xs font-normal text-status-warning">{t('vx.data_for', { value: coverageText(coverage, i18n.language) })}</span>;
}

/**
 * The row a table shows while its data loads (skeleton bars where the
 * cells will be) or when it failed (what failed and a retry button).
 */
export function TableStateRow({ colSpan, loading, error, onRetry, rows = 3 }: {
    colSpan: number;
    loading: boolean;
    error?: unknown;
    onRetry?: () => void;
    rows?: number;
}) {
    if (loading) {
        return (
            <>
                {Array.from({ length: rows }).map((_, i) => (
                    <TableRow key={i} aria-busy="true">
                        <TableCell colSpan={colSpan}><Skeleton className="h-5 w-full" /></TableCell>
                    </TableRow>
                ))}
            </>
        );
    }
    return (
        <TableRow>
            <TableCell colSpan={colSpan} className="p-3"><ErrorState error={error} onRetry={onRetry} className="py-6" /></TableCell>
        </TableRow>
    );
}

/**
 * The KPIs of a page as one strip of gauges, divided by thin lines, not as
 * loose cards. It wraps on narrow screens; `className` sets how many per row.
 * Name, figure and period of a row share their lines: a tile without a period
 * or with a longer name does not put its figure at another height.
 */
export function KpiGrid({ children, className }: { children: ReactNode; className?: string }) {
    return <div className={cn('grid grid-cols-2 overflow-hidden rounded-lg border bg-card *:-ml-px *:-mt-px *:rounded-none *:border-0 *:border-l *:border-t *:row-span-3 *:data-[slot=kpi-tile]:grid *:data-[slot=kpi-tile]:grid-rows-subgrid *:data-[slot=kpi-tile]:gap-0 md:grid-cols-3 xl:grid-cols-6', className)}>{children}</div>;
}

/** A titled block of a page: overview, lists, configuration. */
export function Section({ title, description, actions, children, className }: {
    title: ReactNode;
    description?: ReactNode;
    actions?: ReactNode;
    children: ReactNode;
    className?: string;
}) {
    return (
        <section className={cn('space-y-3', className)}>
            <div className="flex flex-wrap items-end justify-between gap-2">
                <div className="min-w-0">
                    <h2 className="text-base font-semibold">{title}</h2>
                    {description && <p className="text-sm text-muted-foreground">{description}</p>}
                </div>
                {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
            </div>
            {children}
        </section>
    );
}

/**
 * The connection, said in the page, for who works at a machine or on a
 * phone: offline (the browser has no network) or the server not answering
 * (requests failing without an answer). The figures on screen are the last
 * that arrived and actions will not be recorded until it comes back.
 */
export function ConnectionBanner({ errors = [], lastUpdate, className }: {
    /** The errors of the page's queries: a request without answer means the server is unreachable. */
    errors?: unknown[];
    /** When the data on screen arrived (ms), to say how old it is. */
    lastUpdate?: number;
    className?: string;
}) {
    const { t, i18n } = useTranslation();
    const online = useOnlineStatus();
    const state = connectionState(online, errors);
    if (state === 'online') return null;
    const Icon = state === 'offline' ? WifiOff : ServerOff;
    const at = lastUpdate ? new Date(lastUpdate).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }) : null;
    return (
        <div role="alert" data-testid="connection-banner" data-state={state}
            className={cn('flex items-start gap-3 rounded-lg border border-status-warning/40 bg-status-warning/10 px-4 py-3 text-sm', className)}>
            <Icon className="mt-0.5 size-5 shrink-0 text-status-warning" aria-hidden />
            <div className="min-w-0">
                <p className="font-semibold">{state === 'offline' ? t('vx.conn.offline') : t('vx.conn.unreachable')}</p>
                <p className="text-muted-foreground">
                    {at ? t('vx.conn.last_data', { at }) : t('vx.conn.stale')} {t('vx.conn.actions')}
                </p>
            </div>
        </div>
    );
}
