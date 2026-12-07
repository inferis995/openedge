import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RadioTower, RefreshCw } from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Skeleton } from '@/components/ui/skeleton';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { formatBytes, formatLag, utilityApi, type RemoteGateway } from '@/api/utility';

const STATUS_CLASS: Record<RemoteGateway['status'], string> = {
    ok: 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border-emerald-500/30',
    degraded: 'bg-amber-500/15 text-amber-700 dark:text-amber-300 border-amber-500/30',
    down: 'bg-red-500/15 text-red-700 dark:text-red-300 border-red-500/30',
    unknown: 'bg-slate-500/15 text-slate-600 dark:text-slate-300 border-slate-500/30',
    disabled: 'bg-slate-500/10 text-slate-500 border-slate-500/20',
};

function when(ts: string | null, locale: string): string {
    if (!ts) return '—';
    return new Date(ts).toLocaleString(locale);
}

export default function RemoteSitesPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const { data, isLoading, refetch, isFetching } = useQuery({
        queryKey: ['remote-sites', selectedOrgId],
        queryFn: utilityApi.sites,
        enabled: !!selectedOrgId,
        refetchInterval: 15_000,
    });
    if (!selectedOrgId) {
        return <div className="text-sm text-muted-foreground p-6">{t('utility.select_org')}</div>;
    }
    const status = (s: RemoteGateway['status']) => (
        <Badge variant="outline" className={cn('font-medium', STATUS_CLASS[s])}>{t(`utility.sites.status.${s}`)}</Badge>
    );
    return (
        <div className="space-y-6">
            <div className="flex items-start justify-between gap-3">
                <div>
                    <h1 className="text-2xl font-semibold tracking-tight flex items-center gap-2"><RadioTower className="h-6 w-6" />{t('utility.sites.title')}</h1>
                    <p className="text-sm text-muted-foreground">{t('utility.sites.subtitle')}</p>
                </div>
                <Button variant="outline" size="sm" onClick={() => refetch()} disabled={isFetching}>
                    <RefreshCw className={cn('h-4 w-4 mr-1', isFetching && 'animate-spin')} />{t('utility.refresh')}
                </Button>
            </div>
            {isLoading && <Skeleton className="h-40 w-full" />}
            {data && data.sites.length === 0 && <div className="text-sm text-muted-foreground">{t('utility.sites.none')}</div>}
            {data?.sites.map(site => (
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
                                        <TableCell className="font-medium">{g.name}<div className="text-[11px] text-muted-foreground">{g.driver_type}</div></TableCell>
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
