import { Fragment, useMemo, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Check, ChevronRight, CircleCheck, RefreshCw, X, type IconType } from '@/components/icons';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Table, TableBody, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { cn } from '@/lib/utils';
import { scanRunning, shortTime, type NoticeState, type ScanInfo } from './discoveryState';

// The panel where a gateway's points are found and made into tags. One for
// every protocol: the scan and its result, the sources that answered, each
// with its points, and what the last action came to at the bottom.

/** The dialog: name and gateway on top, the content scrolls, the outcome stays in sight. */
export function DiscoveryDialog({ title, gatewayName, open, onClose, state, footer, children }: {
    title: string;
    gatewayName: string;
    open: boolean;
    onClose: () => void;
    state: NoticeState;
    /** Pinned under the content: the selection and its button. */
    footer?: ReactNode;
    children: ReactNode;
}) {
    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="flex max-w-5xl flex-col gap-0 overflow-hidden p-0 max-sm:p-0! sm:min-h-[min(34rem,90dvh)]">
                <DialogHeader className="border-b px-6 py-4 pr-14 max-sm:px-4">
                    <DialogTitle>{title}</DialogTitle>
                    <DialogDescription>{gatewayName}</DialogDescription>
                </DialogHeader>
                <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-6 py-5 max-sm:px-4 max-sm:py-4">{children}</div>
                <NoticeStrip state={state} />
                {footer}
            </DialogContent>
        </Dialog>
    );
}

function NoticeStrip({ state: { notice, clear } }: { state: NoticeState }) {
    const { t } = useTranslation();
    if (!notice) return null;
    const Icon = notice.ok ? CircleCheck : AlertTriangle;
    return (
        <div role={notice.ok ? 'status' : 'alert'} className="flex items-start gap-2.5 border-t px-6 py-3 text-sm max-sm:px-4">
            <Icon size={20} className={cn('shrink-0', notice.ok ? 'text-status-good' : 'text-status-critical')} aria-hidden />
            <p className="min-w-0 flex-1 break-words">{notice.text}</p>
            <IconButton size="sm" icon={X} label={t('updateBanner.dismiss')} onClick={clear} className="-my-1.5" />
        </div>
    );
}

/** What is selected and the button that uses it, along the bottom edge. */
export function SelectionBar({ label, children, className }: { label: ReactNode; children: ReactNode; className?: string }) {
    return (
        <div className={cn('flex flex-wrap items-center justify-between gap-3 border-t bg-card px-6 py-3 max-sm:px-4', className)}>
            <span className="text-sm text-muted-foreground" aria-live="polite">{label}</span>
            <div className="flex gap-2 max-sm:w-full max-sm:[&>*]:flex-1">{children}</div>
        </div>
    );
}

interface ScanPanelProps {
    query: { data?: unknown; isLoading: boolean; isFetching: boolean; error: unknown; refetch: () => unknown };
    /** The last scan. A driver that only listens has none. */
    scan?: ScanInfo | null;
    /** How many sources there are to show. */
    count: number;
    icon: IconType;
    text: {
        /** "3 contatori": what is in the list. */
        summary: string;
        /** Under the count, instead of when the scan ended. */
        note?: string;
        /** Nothing was looked for yet, or nothing was heard. */
        never: string;
        /** The scan ended and nobody answered. */
        none?: string;
        /** What the scan does, or how the list fills by itself. */
        hint: string;
        running?: string;
        runningHint?: string;
        failed?: string;
    };
    /** The button that starts the scan: only for who may. */
    action?: { label: string; run: () => void; pending: boolean } | false;
    /** Next to it. */
    secondary?: ReactNode;
    /** Off where the list renews itself every few seconds. */
    refreshable?: boolean;
    /** Who answers there: product, serial number, state of the link. */
    facts?: ReactNode;
    children: ReactNode;
}

/** The scan: its state in words, its button, and what to show while there is nothing yet. */
export function ScanPanel({ query, scan, count, icon, text, action, secondary, refreshable = true, facts, children }: ScanPanelProps) {
    const { t, i18n } = useTranslation();
    const busy = scanRunning(scan?.status);
    const failed = scan?.status === 'error';
    if (query.isLoading) return <PageSkeleton rows={4} />;
    if (query.error && !query.data) return <ErrorState error={query.error} onRetry={() => void query.refetch()} />;

    // With a list to work on, scanning again is no longer the main thing to do.
    const start = action && (
        <Button variant={count > 0 && !failed ? 'outline' : 'default'} onClick={action.run} disabled={action.pending || busy}>{action.label}</Button>
    );
    if (!scan && count === 0) {
        return (
            <div className="space-y-4">
                {facts}
                <EmptyState icon={icon} title={text.never} description={text.hint} action={start || (
                    <Button variant="outline" onClick={() => void query.refetch()} disabled={query.isFetching}>{t('common.refresh')}</Button>
                )} />
            </div>
        );
    }
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                <div className="min-w-0 flex-1 basis-60" role="status">
                    <p className="flex items-center gap-2 font-semibold">
                        {busy && <RefreshCw size={16} className="animate-spin text-muted-foreground" aria-hidden />}
                        {busy ? text.running : text.summary}
                    </p>
                    <p className="text-sm text-muted-foreground">
                        {busy ? text.runningHint : text.note ?? (!failed && scan?.finished_at && t('gatewaysPage.scan.last', { time: shortTime(scan.finished_at, i18n.language) }))}
                    </p>
                </div>
                <div className={cn('flex items-center gap-2', (start || secondary) && 'max-sm:w-full max-sm:flex-wrap max-sm:[&>button:not([title])]:flex-1')}>
                    {refreshable && <IconButton icon={RefreshCw} variant="outline" label={t('common.refresh')} onClick={() => void query.refetch()} disabled={query.isFetching} />}
                    {secondary}
                    {start}
                </div>
            </div>
            {failed && (
                <Alert variant="destructive">
                    <AlertTriangle aria-hidden />
                    <AlertTitle>{text.failed}</AlertTitle>
                    {scan?.error && <AlertDescription className="break-words">{scan.error}</AlertDescription>}
                </Alert>
            )}
            {facts}
            {count > 0 ? children
                : busy ? <PageSkeleton rows={3} />
                    : !failed && <EmptyState icon={icon} title={text.none ?? text.never} description={text.hint} />}
        </div>
    );
}

/** Name over value, side by side: the plate of the device that answers. */
export function Facts({ items }: { items: ([label: string, value: ReactNode] | false | null | undefined)[] }) {
    const shown = items.filter((x): x is [string, ReactNode] => !!x && x[1] !== null && x[1] !== undefined && x[1] !== '');
    if (shown.length === 0) return null;
    return (
        <dl className="flex flex-wrap gap-x-10 gap-y-3 rounded-lg border px-4 py-3 text-sm max-sm:grid max-sm:grid-cols-2 max-sm:gap-x-4">
            {shown.map(([label, value]) => (
                <div key={label} className={cn('min-w-0', typeof value === 'string' && value.length > 24 && 'max-sm:col-span-2')}>
                    <dt className="text-xs text-muted-foreground">{label}</dt>
                    <dd className="break-words font-medium">{value}</dd>
                </div>
            ))}
        </dl>
    );
}

/**
 * What answered (devices, meters, structures, groups of objects): one panel
 * divided by lines, each opening on its points. Searched and paged here.
 */
export function SourceList<T>({ items, idOf, textOf, search, initiallyOpen = false, children }: {
    items: T[];
    idOf: (item: T) => string;
    /** Where the search looks. */
    textOf: (item: T) => string;
    /** The placeholder of the search field: what one can write in it. */
    search?: string;
    initiallyOpen?: boolean | ((item: T) => boolean);
    children: (item: T, row: { open: boolean; onToggle: () => void }) => ReactNode;
}) {
    const { t } = useTranslation();
    const [q, setQ] = useState('');
    const [toggled, setToggled] = useState<Record<string, boolean>>({});
    const shown = useMemo(() => {
        const f = q.trim().toLowerCase();
        return f ? items.filter((x) => textOf(x).toLowerCase().includes(f)) : items;
        // eslint-disable-next-line react-hooks/exhaustive-deps -- textOf is written inline by the callers
    }, [items, q]);
    const pager = usePagination(shown);
    return (
        <div className="space-y-3">
            {search && (items.length > 5 || q) && (
                <Toolbar><SearchInput value={q} onValueChange={(v) => { setQ(v); pager.setPage(0); }} placeholder={search} className="sm:w-80" /></Toolbar>
            )}
            {shown.length === 0
                ? <p className="rounded-lg border px-4 py-8 text-center text-sm text-muted-foreground">{t('empty.no_match')}</p>
                : (
                    <div className="divide-y overflow-clip rounded-lg border">
                        {pager.visible.map((x) => {
                            const id = idOf(x);
                            const open = toggled[id] ?? (typeof initiallyOpen === 'function' ? initiallyOpen(x) : initiallyOpen);
                            return <Fragment key={id}>{children(x, { open, onToggle: () => setToggled((s) => ({ ...s, [id]: !open })) })}</Fragment>;
                        })}
                    </div>
                )}
            <DataTablePagination {...pager} />
        </div>
    );
}

/** One of them: its name, what it is, how many points, the button that takes them all. */
export function SourceRow({ name, code, detail, error, state, count, actions, open, onToggle, children }: {
    name: ReactNode;
    /** The name is an identifier: a tag of the controller, a serial number. */
    code?: boolean;
    detail?: ReactNode;
    error?: string | null;
    state?: ReactNode;
    count?: ReactNode;
    actions?: ReactNode;
    open: boolean;
    onToggle: () => void;
    children: ReactNode;
}) {
    return (
        <div>
            <div className="flex flex-wrap items-center gap-x-4 pr-4 hover:bg-muted/60">
                <button type="button" aria-expanded={open} onClick={onToggle}
                    className="flex min-w-0 flex-1 basis-72 items-center gap-3 py-2.5 pl-4 text-left focus-visible:-outline-offset-2 max-sm:min-h-12">
                    <ChevronRight size={16} className={cn('shrink-0 text-muted-foreground transition-transform', open && 'rotate-90')} aria-hidden />
                    <span className="min-w-0 flex-1">
                        <span className={cn('block break-words font-medium', code && 'font-mono')}>{name}</span>
                        {detail && <span className="block text-xs text-muted-foreground">{detail}</span>}
                        {count && <span className="block text-xs text-muted-foreground sm:hidden">{count}</span>}
                        {state && <span className="mt-1 block sm:hidden">{state}</span>}
                        {error && <span className="block break-words text-xs text-status-critical">{error}</span>}
                    </span>
                    {state && <span className="shrink-0 max-sm:hidden">{state}</span>}
                    {count && <span className="shrink-0 text-right text-sm text-muted-foreground max-sm:hidden">{count}</span>}
                </button>
                {actions && <div className="flex shrink-0 items-center gap-1 max-sm:w-full max-sm:pb-3 max-sm:pl-11 max-sm:[&>button:first-child]:flex-1 [&>button[aria-haspopup]]:size-8 max-sm:[&>button[aria-haspopup]]:size-10">{actions}</div>}
            </div>
            {open && <div className="border-t bg-muted/30">{children}</div>}
        </div>
    );
}

/** A line of text where the points would be. */
export function SourceNote({ children }: { children: ReactNode }) {
    return <p className="py-3 pl-11 pr-4 text-sm text-muted-foreground">{children}</p>;
}

interface Head {
    label: string;
    right?: boolean;
    /** Said, not written: the column of the buttons. */
    silent?: boolean;
    className?: string;
}

/** The points. `nested` lines them up under the name of their source; alone, it draws its own box. */
export function PointTable({ heads, nested, children }: { heads: (Head | false | null | undefined)[]; nested?: boolean; children: ReactNode }) {
    const table = (
        <Table className={cn(nested && 'sm:[&_td:first-child]:pl-11 sm:[&_th:first-child]:pl-11')}>
            <TableHeader>
                <TableRow>
                    {heads.map((h) => h && (
                        <TableHead key={h.label} className={cn(h.right && 'text-right', h.className)} aria-label={h.silent ? h.label : undefined}>
                            {h.silent ? null : h.label}
                        </TableHead>
                    ))}
                </TableRow>
            </TableHeader>
            <TableBody>{children}</TableBody>
        </Table>
    );
    return nested ? <div className="max-sm:p-3">{table}</div> : <div className="overflow-x-auto rounded-lg border">{table}</div>;
}

/** A value as the device last gave it, its unit next to it and lighter. */
export function Reading({ value, unit }: { value: number | string | boolean | null | undefined; unit?: string | null }) {
    const { i18n } = useTranslation();
    if (value === null || value === undefined || value === '') return <span className="text-muted-foreground">–</span>;
    const text = typeof value === 'number' ? value.toLocaleString(i18n.language, { maximumFractionDigits: 6 }) : String(value);
    return <span className="break-words">{text}{unit && <span className="text-muted-foreground"> {unit}</span>}</span>;
}

/** Whether a point is a tag already, or the button that makes it one. */
export function TagCell({ imported, can, busy, onMake, name }: { imported: boolean; can: boolean; busy: boolean; onMake: () => void; name: string }) {
    const { t } = useTranslation();
    if (imported) {
        return <span className="inline-flex items-center gap-1.5 whitespace-nowrap text-muted-foreground"><Check size={16} aria-hidden /> {t('gatewaysPage.scan.is_tag')}</span>;
    }
    if (!can) return null;
    return (
        <Button size="sm" variant="ghost" className="-my-1 text-primary sm:-mr-3" onClick={onMake} disabled={busy} aria-label={`${t('gatewaysPage.scan.make_tag')}: ${name}`}>
            {t('gatewaysPage.scan.make_tag')}
        </Button>
    );
}
