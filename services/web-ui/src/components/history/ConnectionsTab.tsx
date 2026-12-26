import { useMemo, useState } from 'react';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { historyApi } from '@/api/history';
import { PlugZap } from '@/components/icons';
import { Instant } from '@/components/trend/panels/StoredReadings';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { connectionChanges, type ConnectionChange } from '@/lib/historyConnections';
import { saveList } from '@/lib/historyCsv';
import { formatDuration, formatInstant, formatNumber } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** As many as the server gives at once: when there are more, the most recent. */
const MOST = 5000;

/** When each gateway came and went. */
export function ConnectionsTab({ span, now, tz }: {
    span: { from: number; to: number };
    /** The period goes on until now. */
    now: boolean;
    tz: string;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const { data, error, isPlaceholderData, refetch } = useQuery({
        queryKey: ['history', 'connections', orgId, span.from, span.to],
        queryFn: ({ signal }) => historyApi.events({ start: span.from, end: span.to }, signal),
        placeholderData: keepPreviousData, staleTime: 30_000, retry: 1,
    });
    const [gateway, setGateway] = useState('');
    const [lost, setLost] = useState(false);
    const changes = useMemo(() => connectionChanges(data ?? []), [data]);
    const gateways = useMemo(() => [...new Map(changes.map((c) => [c.gatewayId, c.gateway]))].sort((a, b) => a[1].localeCompare(b[1])), [changes]);
    const ofGateway = changes.filter((c) => !gateway || c.gatewayId === Number(gateway));
    const rows = lost ? ofGateway.filter((c) => !c.online) : ofGateway;
    const pager = usePagination(rows, 50);

    if (error) return <ErrorState title={t('historyPage.connections_failed')} error={error} onRetry={() => void refetch()} />;
    if (!data) return <PageSkeleton rows={8} />;

    const state = (c: ConnectionChange) => t(c.online ? 'historyPage.connected' : 'historyPage.lost');
    const lasted = (c: ConnectionChange) => {
        const length = formatDuration(((c.until ?? span.to) - c.time) / 1000, lang);
        return c.until !== null ? length : t(now ? 'historyPage.still' : 'historyPage.at_least', { length });
    };
    const save = () => saveList(t('historyPage.connections_file'), [
        [`${t('historyPage.when')} (${tz})`, t('historyPage.gateway'), t('historyPage.state'), t('historyPage.lasted')],
        ...rows.map((c) => [formatInstant(c.time, tz, lang, 'second'), c.gateway, state(c), lasted(c)]),
    ], lang, tz);

    if (changes.length === 0) {
        return <div className="rounded-lg border bg-card"><EmptyState icon={PlugZap} title={t('historyPage.connections_none')} description={t('historyPage.connections_none_help')} /></div>;
    }
    return (
        <div className={cn('grid grid-cols-[minmax(0,1fr)] gap-3 transition-opacity', isPlaceholderData && 'opacity-60')} aria-busy={isPlaceholderData}>
            <Toolbar>
                {gateways.length > 1 && (
                    <NativeSelect value={gateway} onChange={(e) => { setGateway(e.target.value); pager.setPage(0); }} aria-label={t('historyPage.gateway')} className="sm:max-w-64 max-sm:w-full">
                        <option value="">{t('historyPage.all_gateways')}</option>
                        {gateways.map(([id, name]) => <option key={id} value={id}>{name}</option>)}
                    </NativeSelect>
                )}
                <FilterChip pressed={lost} onPressedChange={(v) => { setLost(v); pager.setPage(0); }} count={ofGateway.filter((c) => !c.online).length}>{t('historyPage.only_lost')}</FilterChip>
                <Button variant="outline" className="ml-auto" disabled={rows.length === 0} onClick={save}>{t('historyPage.save_csv')}</Button>
            </Toolbar>
            {data.length >= MOST && <p className="text-sm text-status-warning">{t('historyPage.too_many', { n: formatNumber(MOST, 0, lang) })}</p>}
            {rows.length === 0 ? <p className="rounded-lg border bg-card px-4 py-10 text-center text-sm text-muted-foreground">{t('historyPage.none_lost')}</p> : (
                <div className="overflow-hidden rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('historyPage.when')}</TableHead>
                                <TableHead>{t('historyPage.gateway')}</TableHead>
                                <TableHead>{t('historyPage.state')}</TableHead>
                                <TableHead>{t('historyPage.lasted')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {pager.visible.map((c) => (
                                <TableRow key={`${c.gatewayId}-${c.time}`}>
                                    <TableCell className="whitespace-nowrap tabular-nums"><Instant ms={c.time} tz={tz} /></TableCell>
                                    <TableCell className="font-medium">{c.gateway}</TableCell>
                                    <TableCell><StatusBadge tone={c.online ? 'good' : 'critical'}>{state(c)}</StatusBadge></TableCell>
                                    <TableCell className="whitespace-nowrap tabular-nums text-muted-foreground">{lasted(c)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            )}
            <DataTablePagination {...pager} />
        </div>
    );
}
