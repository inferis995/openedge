import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RadioTower, RefreshCw } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { formatBytes, formatLag, utilityApi, type RemoteGateway } from '@/api/utility';
import { PageHeader } from '@/components/ui/page-header';

const STATUS_TONE: Record<RemoteGateway['status'], StatusTone> = {
    ok: 'good', degraded: 'warning', down: 'critical', unknown: 'neutral', disabled: 'neutral',
};

function when(ts: string | null, locale: string): string {
    if (!ts) return '—';
    return new Date(ts).toLocaleString(locale);
}

export default function RemoteSitesPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const { data, isLoading, error, refetch, isFetching } = useQuery({
        queryKey: ['remote-sites', selectedOrgId],
        queryFn: utilityApi.sites,
        enabled: !!selectedOrgId,
        refetchInterval: 15_000,
    });
    if (!selectedOrgId) {
        return <div className="text-sm text-muted-foreground p-6">{t('utility.select_org')}</div>;
    }
    const status = (s: RemoteGateway['status']) => (
        <StatusBadge tone={STATUS_TONE[s]} pulse={s === 'down'}>{t(`utility.sites.status.${s}`)}</StatusBadge>
    );
    const sites = data?.sites ?? [];
    const count = (st: RemoteGateway['status']) => sites.filter((x) => x.status === st).length;
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('utility.sites.title')}
                icon={RadioTower}
                description={t('utility.sites.subtitle')}
                actions={<>
                <Button variant="outline" size="sm" onClick={() => refetch()} disabled={isFetching}>
                    <RefreshCw className={cn('size-4 mr-1', isFetching && 'animate-spin')} />{t('utility.refresh')}
                </Button>
                </>}
            />
            {isLoading ? <PageSkeleton variant="cards" rows={3} /> : error && !data ? <ErrorState error={error} onRetry={() => void refetch()} /> : sites.length === 0 ? (
                <EmptyState icon={RadioTower} title={t('utility.sites.none')} description={t('vx.remote.empty_hint')} />
            ) : (
                <KpiGrid className="xl:grid-cols-5">
                    <KpiTile label={t('vx.remote.sites')} value={String(sites.length)} />
                    <KpiTile label={t('utility.sites.status.ok')} value={String(count('ok'))} tone="good" />
                    <KpiTile label={t('utility.sites.status.degraded')} value={String(count('degraded'))} tone={count('degraded') ? 'warning' : undefined} help={t('vx.remote.degraded_help')} />
                    <KpiTile label={t('utility.sites.status.down')} value={String(count('down'))} tone={count('down') ? 'critical' : undefined} help={t('vx.remote.down_help')} />
                    <KpiTile label={t('vx.remote.backlog_total')} value={formatBytes(sites.reduce((n, x) => n + x.backlog_bytes, 0))} help={t('vx.remote.backlog_help')} />
                </KpiGrid>
            )}
            {sites.map(site => (
                <Card key={site.id}>
                    <CardHeader className="pb-2">
                        <CardTitle className="text-base flex flex-wrap items-center gap-3">
                            {site.name} {status(site.status)}
                            <span className="text-xs font-normal text-muted-foreground">
                                {t('utility.sites.last_contact')}: {when(site.last_contact, i18n.language)}
                                {' · '}{t('utility.sites.quality')}: {site.quality.good}/{site.quality.uncertain}/{site.quality.bad}
                                {' · '}{t('utility.sites.max_lag')}: {formatLag(site.max_lag_ms)}
                                {' · '}{t('utility.sites.backlog')}: {formatBytes(site.backlog_bytes)}
                            </span>
                        </CardTitle>
                    </CardHeader>
                    <CardContent className="p-0 overflow-x-auto">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('utility.sites.gateway')}</TableHead>
                                    <TableHead>{t('utility.sites.state')}</TableHead>
                                    <TableHead>{t('utility.sites.last_contact')}</TableHead>
                                    <TableHead className="text-right">{t('utility.sites.good_unc_bad')}</TableHead>
                                    <TableHead>{t('utility.sites.source_time')}</TableHead>
                                    <TableHead className="text-right">{t('utility.sites.lag')}</TableHead>
                                    <TableHead className="text-right">{t('utility.sites.backlog')}</TableHead>
                                    <TableHead>{t('utility.sites.link')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {site.gateways.map(g => (
                                    <TableRow key={g.id}>
                                        <TableCell className="font-medium">{g.name}<div className="text-xs text-muted-foreground">{g.driver_type}</div></TableCell>
                                        <TableCell>{status(g.status)}</TableCell>
                                        <TableCell className="text-xs">{when(g.last_contact, i18n.language)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{g.quality.good} / {g.quality.uncertain} / {g.quality.bad}
                                            {g.quality.none > 0 && <span className="text-muted-foreground"> (+{g.quality.none})</span>}</TableCell>
                                        <TableCell className="text-xs">{when(g.last_source_time, i18n.language)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{formatLag(g.lag_ms)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{formatBytes(g.backlog_bytes)}</TableCell>
                                        <TableCell className="text-xs">
                                            {g.link ? (
                                                <span>{g.link.connected ? t('utility.sites.connected_to', { address: g.link.address }) : t('utility.sites.disconnected')}
                                                    {' · '}{t('utility.sites.events', { count: g.link.events })}</span>
                                            ) : '—'}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </CardContent>
                </Card>
            ))}
        </div>
    );
}
