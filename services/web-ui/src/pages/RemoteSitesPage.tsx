import { Fragment } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RadioTower, RefreshCw } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { driverLabel, gatewayName } from '@/lib/gatewayDrivers';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type QualityCount, type RemoteGateway } from '@/api/utility';
import { formatBytes, formatLag } from '@/lib/format';
import { livePoll } from '@/lib/livePoll';
import { PageHeader } from '@/components/ui/page-header';

type SiteStatus = RemoteGateway['status'];

const STATUS_TONE: Record<SiteStatus, StatusTone> = {
    ok: 'good', degraded: 'warning', down: 'critical', unknown: 'neutral', disabled: 'neutral',
};
/** What needs somebody comes first. */
const RANK: Record<SiteStatus, number> = { down: 0, degraded: 1, unknown: 2, ok: 3, disabled: 4 };

/** Today: the time alone. Before: the day too. */
function When({ ts }: { ts: string | null }) {
    const { i18n } = useTranslation();
    if (!ts) return <span className="text-muted-foreground">–</span>;
    const d = new Date(ts);
    const today = d.toDateString() === new Date().toDateString();
    return (
        <span className="whitespace-nowrap" title={d.toLocaleString(i18n.language)}>
            {today ? d.toLocaleTimeString(i18n.language)
                : d.toLocaleString(i18n.language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}
        </span>
    );
}

/** How many values are good, and only when there are some, the ones that are not. */
function Quality({ q }: { q: QualityCount }) {
    const { t } = useTranslation();
    const parts = [
        { n: q.good, key: 'good', className: '' },
        { n: q.uncertain, key: 'uncertain', className: 'font-medium text-status-warning' },
        { n: q.bad, key: 'bad', className: 'font-medium text-status-critical' },
        { n: q.none, key: 'none', className: 'text-muted-foreground' },
    ].filter((p) => p.n > 0 || p.key === 'good');
    return (
        <span className="inline-flex flex-wrap gap-x-2">
            {parts.map((p) => <span key={p.key} className={cn('whitespace-nowrap', p.className)}>{t(`utility.sites.q_${p.key}`, { count: p.n })}</span>)}
        </span>
    );
}

export default function RemoteSitesPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const { data, isLoading, error, refetch, isFetching } = useQuery({
        queryKey: ['remote-sites', selectedOrgId],
        queryFn: utilityApi.sites,
        enabled: !!selectedOrgId,
        refetchInterval: livePoll(15_000),
    });
    const header = (
        <PageHeader
            title={t('utility.sites.title')}
            description={t('utility.sites.subtitle')}
            actions={selectedOrgId ? (
                <Button variant="outline" onClick={() => refetch()} disabled={isFetching}>
                    <RefreshCw className={cn('size-4', isFetching && 'animate-spin')} />{t('utility.refresh')}
                </Button>
            ) : undefined}
        />
    );
    if (!selectedOrgId) {
        return <div className="space-y-6">{header}<EmptyState className="rounded-lg border bg-card" icon={RadioTower} title={t('utility.select_org')} /></div>;
    }
    const status = (s: SiteStatus) => (
        <StatusBadge tone={STATUS_TONE[s]} pulse={s === 'down'}>{t(`utility.sites.status.${s}`)}</StatusBadge>
    );
    const sites = [...(data?.sites ?? [])].sort((a, b) => RANK[a.status] - RANK[b.status] || a.name.localeCompare(b.name));
    const count = (st: SiteStatus) => sites.filter((x) => x.status === st).length;
    const hasLinks = sites.some((s) => s.gateways.some((g) => g.link));
    return (
        <div className="space-y-6">
            {header}
            {isLoading ? <PageSkeleton /> : error && !data ? <ErrorState title={t('utility.sites.load_failed')} error={error} onRetry={() => void refetch()} /> : sites.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={RadioTower} title={t('utility.sites.none')} description={t('vx.remote.empty_hint')} />
                </div>
            ) : (<>
                <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                    <KpiTile label={t('vx.remote.sites_online')} value={t('vx.remote.n_of', { n: count('ok'), total: sites.length })} />
                    <KpiTile label={t('utility.sites.status.degraded')} value={String(count('degraded'))} tone={count('degraded') ? 'warning' : undefined} help={t('vx.remote.degraded_help')} />
                    <KpiTile label={t('utility.sites.status.down')} value={String(count('down'))} tone={count('down') ? 'critical' : undefined} help={t('vx.remote.down_help')} />
                    <KpiTile label={t('vx.remote.backlog_total')} value={formatBytes(sites.reduce((n, x) => n + x.backlog_bytes, 0))} help={t('vx.remote.backlog_help')} />
                </KpiGrid>
                {/* One table for all the sites: the site's row carries the totals of
                    its gateways in the same columns, so two sites compare by eye. */}
                <div className="overflow-hidden rounded-lg border bg-card">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('utility.sites.site_gateway')}</TableHead>
                                <TableHead>{t('utility.sites.state')}</TableHead>
                                <TableHead>{t('utility.sites.data')}</TableHead>
                                <TableHead className="text-right">{t('utility.sites.last_contact')}</TableHead>
                                <TableHead className="text-right">{t('utility.sites.source_time')}</TableHead>
                                <TableHead className="text-right">{t('utility.sites.lag')}</TableHead>
                                <TableHead className="text-right">{t('utility.sites.backlog')}</TableHead>
                                {hasLinks && <TableHead>{t('utility.sites.link')}</TableHead>}
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {sites.map((site) => (
                                <Fragment key={site.id}>
                                    <TableRow className="bg-muted/50 font-semibold max-sm:bg-muted!">
                                        <TableCell>{site.name}</TableCell>
                                        <TableCell>{status(site.status)}</TableCell>
                                        <TableCell className="font-normal"><Quality q={site.quality} /></TableCell>
                                        <TableCell className="text-right font-normal"><When ts={site.last_contact} /></TableCell>
                                        <TableCell />
                                        <TableCell className="whitespace-nowrap text-right font-normal">{formatLag(site.max_lag_ms)}</TableCell>
                                        <TableCell className="whitespace-nowrap text-right font-normal">{formatBytes(site.backlog_bytes)}</TableCell>
                                        {hasLinks && <TableCell />}
                                    </TableRow>
                                    {site.gateways.map((g) => (
                                        <TableRow key={g.id}>
                                            <TableCell className="sm:pl-8">
                                                <span className="block">{gatewayName({ name: g.name, driver_type: g.driver_type as Gateway['driver_type'] })}
                                                    <span className="block text-xs text-muted-foreground">{driverLabel(g.driver_type)}</span></span>
                                            </TableCell>
                                            <TableCell>{status(g.status)}</TableCell>
                                            <TableCell><Quality q={g.quality} /></TableCell>
                                            <TableCell className="text-right"><When ts={g.last_contact} /></TableCell>
                                            <TableCell className="text-right"><When ts={g.last_source_time} /></TableCell>
                                            <TableCell className="whitespace-nowrap text-right">{formatLag(g.lag_ms)}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right">{formatBytes(g.backlog_bytes)}</TableCell>
                                            {hasLinks && (
                                                <TableCell>
                                                    {g.link ? (
                                                        <span className="block">
                                                            {g.link.connected ? t('utility.sites.connected_to', { address: g.link.address }) : t('utility.sites.disconnected')}
                                                            <span className="block text-xs text-muted-foreground">{t('utility.sites.events', { count: g.link.events })}</span>
                                                        </span>
                                                    ) : <span className="text-muted-foreground">–</span>}
                                                </TableCell>
                                            )}
                                        </TableRow>
                                    ))}
                                </Fragment>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            </>)}
        </div>
    );
}
