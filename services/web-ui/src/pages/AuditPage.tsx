import { Fragment, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { auditApi, type AuditFilters, type AuditLog } from '@/api/audit';
import { ChevronDown, ChevronRight, RefreshCw, ScrollText } from '@/components/icons';
import { auditName } from '@/components/compliance/auditRecord';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { DataTablePagination } from '@/components/ui/data-table';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';

const RANGES = [1, 6, 24, 168, 720] as const;
// What the server returns at most for one question.
const LIMIT = 500;

const None = () => <span className="text-muted-foreground">–</span>;

/** A list of words reads as a list; anything deeper keeps its shape, aligned to the left. */
function Value({ value }: { value: unknown }) {
    if (typeof value === 'string') return <>{value}</>;
    if (Array.isArray(value) && value.every((v) => v === null || typeof v !== 'object')) return value.length ? <>{value.join(', ')}</> : <None />;
    if (value && typeof value === 'object') return <code className="inline-block text-left font-mono text-xs">{JSON.stringify(value, null, 2)}</code>;
    return <>{JSON.stringify(value)}</>;
}

/** What the server wrote about the action, field by field, with its own names. */
function Details({ log }: { log: AuditLog }) {
    const { t } = useTranslation();
    const fields = Object.entries(log.details ?? {});
    return (
        <DetailList className="max-w-3xl">
            <DetailItem label={t('auditPage.code')}><code className="break-all font-mono text-xs">{log.action}</code></DetailItem>
            {fields.map(([k, v]) => (
                <DetailItem key={k} label={<code className="font-mono text-xs">{k}</code>}>
                    <span className="whitespace-pre-wrap font-normal [overflow-wrap:anywhere]"><Value value={v} /></span>
                </DetailItem>
            ))}
            {log.ip_address && <DetailItem label={t('auditPage.col_ip')}><code className="font-mono text-xs">{log.ip_address}</code></DetailItem>}
            {log.user_agent && <DetailItem label={t('auditPage.user_agent')}><span className="break-all font-normal">{log.user_agent}</span></DetailItem>}
        </DetailList>
    );
}

export default function AuditPage() {
    const { t, i18n } = useTranslation();
    const [rangeHours, setRangeHours] = useState<number>(24);
    const [actionFilter, setActionFilter] = useState('');
    const [successFilter, setSuccessFilter] = useState<'' | 'true' | 'false'>('');
    const [search, setSearch] = useState('');
    const [open, setOpen] = useState<number | null>(null);

    const { data, isLoading, isFetching, error, refetch } = useQuery<AuditLog[]>({
        queryKey: ['audit-logs', rangeHours, actionFilter, successFilter],
        queryFn: () => {
            const f: AuditFilters = { start: new Date(Date.now() - rangeHours * 3600 * 1000).toISOString(), limit: LIMIT };
            if (actionFilter) f.action = actionFilter;
            if (successFilter) f.success = successFilter;
            return auditApi.getLogs(f);
        },
        refetchInterval: 30_000,
    });
    const { data: actions = [] } = useQuery<string[]>({
        queryKey: ['audit-actions'],
        queryFn: () => auditApi.getActions(),
        staleTime: 5 * 60_000,
    });

    // Two codes can read the same: then the code tells them apart.
    const options = useMemo(() => {
        const named = actions.map((code) => ({ code, name: auditName(code, t) }));
        const seen = new Map<string, number>();
        named.forEach((o) => seen.set(o.name, (seen.get(o.name) ?? 0) + 1));
        return named
            .map((o) => ({ ...o, twin: (seen.get(o.name) ?? 0) > 1 }))
            .sort((a, b) => a.name.localeCompare(b.name, i18n.language));
    }, [actions, t, i18n.language]);

    const logs = useMemo(() => data ?? [], [data]);
    const shown = useMemo(() => {
        const q = search.trim().toLowerCase();
        if (!q) return logs;
        return logs.filter((l) => [l.username, l.action, auditName(l.action, t), l.ip_address].some((v) => (v ?? '').toLowerCase().includes(q)));
    }, [logs, search, t]);
    const pager = usePagination(shown, 50);
    const failed = logs.filter((l) => !l.success).length;
    const time = (iso: string) => new Date(iso).toLocaleString(i18n.language, { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' });

    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('auditPage.title')} description={t('auditPage.subtitle')} />

            <div className="space-y-3">
                <Toolbar>
                    <SearchInput value={search} onValueChange={setSearch} placeholder={t('auditPage.search')} className="sm:w-48" />
                    <Segmented label={t('auditPage.period')} value={rangeHours} onValueChange={setRangeHours}
                        options={RANGES.map((h) => ({ value: h as number, label: t(`auditPage.short_${h}`), title: t(`auditPage.range_${h}`) }))} />
                    <Select value={actionFilter || 'all'} onValueChange={(v) => setActionFilter(v === 'all' ? '' : v)}>
                        <SelectTrigger className="w-44 max-sm:w-full" aria-label={t('auditPage.col_action')}><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('auditPage.all_actions')}</SelectItem>
                            {options.map((o) => <SelectItem key={o.code} value={o.code}>{o.twin ? `${o.name} (${o.code})` : o.name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    <Segmented label={t('auditPage.col_result')} value={successFilter} onValueChange={setSuccessFilter} options={[
                        { value: '', label: t('auditPage.outcome_all') },
                        { value: 'true', label: t('auditPage.outcome_done') },
                        { value: 'false', label: failed > 0 ? `${t('auditPage.outcome_failed')} (${failed})` : t('auditPage.outcome_failed') },
                    ]} />
                    <IconButton icon={RefreshCw} variant="outline" label={t('common.refresh')} spin={isFetching} disabled={isFetching} onClick={() => void refetch()} className="ml-auto" />
                </Toolbar>

                <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()} errorTitle={t('auditPage.load_failed')}>
                    <div className="rounded-lg border bg-card">
                        {shown.length === 0 && <EmptyState icon={ScrollText} title={t('auditPage.empty')} description={t('auditPage.empty_desc')} />}

                        {/* On a phone a log is read line by line: two short lines each, not a card of labels. */}
                        <ul className="divide-y sm:hidden">
                            {pager.visible.map((log) => {
                                const isOpen = open === log.id;
                                const Chevron = isOpen ? ChevronDown : ChevronRight;
                                return (
                                    <li key={log.id}>
                                        <button type="button" aria-expanded={isOpen} onClick={() => setOpen(isOpen ? null : log.id)} className="flex min-h-14 w-full items-center gap-3 px-4 py-2 text-left">
                                            <span className="min-w-0 flex-1">
                                                <span className="flex items-center gap-2 text-sm">
                                                    <span className="min-w-0 truncate font-medium">{auditName(log.action, t)}</span>
                                                    {!log.success && <StatusBadge tone="critical">{t('auditPage.fail')}</StatusBadge>}
                                                </span>
                                                <span className="flex justify-between gap-3 text-xs text-muted-foreground">
                                                    <span className="truncate">{log.username || t('auditPage.system')}</span>
                                                    <span className="shrink-0">{time(log.created_at)}</span>
                                                </span>
                                            </span>
                                            <Chevron className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                                        </button>
                                        {isOpen && <div className="bg-muted/30 px-4 py-3"><Details log={log} /></div>}
                                    </li>
                                );
                            })}
                        </ul>

                        {shown.length > 0 && (
                            <div className="max-sm:hidden">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead className="w-0"><span className="sr-only">{t('auditPage.col_details')}</span></TableHead>
                                            <TableHead>{t('auditPage.col_time')}</TableHead>
                                            <TableHead>{t('auditPage.col_user')}</TableHead>
                                            <TableHead>{t('auditPage.col_action')}</TableHead>
                                            <TableHead>{t('auditPage.col_result')}</TableHead>
                                            <TableHead>{t('auditPage.col_ip')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {pager.visible.map((log) => {
                                            const name = auditName(log.action, t);
                                            const isOpen = open === log.id;
                                            return (
                                                <Fragment key={log.id}>
                                                    <TableRow className="[&>td]:py-1.5">
                                                        <TableCell className="pr-0">
                                                            <IconButton icon={isOpen ? ChevronDown : ChevronRight} size="sm" aria-expanded={isOpen}
                                                                label={isOpen ? t('auditPage.hide') : t('auditPage.show')} onClick={() => setOpen(isOpen ? null : log.id)} />
                                                        </TableCell>
                                                        <TableCell className="whitespace-nowrap">{time(log.created_at)}</TableCell>
                                                        <TableCell className="max-w-40 truncate font-medium" title={log.username}>
                                                            {log.username || <span className="font-normal text-muted-foreground">{t('auditPage.system')}</span>}
                                                        </TableCell>
                                                        <TableCell title={log.action}>{name !== log.action ? name : <code className="break-all font-mono text-xs">{name}</code>}</TableCell>
                                                        <TableCell>
                                                            {log.success
                                                                ? <span className="text-muted-foreground">{t('auditPage.ok')}</span>
                                                                : <StatusBadge tone="critical">{t('auditPage.fail')}</StatusBadge>}
                                                        </TableCell>
                                                        <TableCell className="text-muted-foreground">{log.ip_address ? <code className="font-mono text-xs">{log.ip_address}</code> : <None />}</TableCell>
                                                    </TableRow>
                                                    {isOpen && (
                                                        <TableRow className="hover:bg-transparent">
                                                            <TableCell colSpan={6} className="bg-muted/30 sm:pl-14"><div className="w-full"><Details log={log} /></div></TableCell>
                                                        </TableRow>
                                                    )}
                                                </Fragment>
                                            );
                                        })}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </div>
                    <DataTablePagination page={pager.page} pages={pager.pages} setPage={pager.setPage} total={pager.total} pageSize={pager.pageSize} />
                    {logs.length === LIMIT && <p className="text-sm text-muted-foreground">{t('auditPage.limit', { count: LIMIT })}</p>}
                </QueryState>
            </div>
        </div>
    );
}
