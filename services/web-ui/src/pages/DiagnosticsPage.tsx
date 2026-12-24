import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { diagnosticsApi, type ServiceHealth } from '@/api/diagnostics';
import { healthApi } from '@/api/health';
import { Activity, Network } from '@/components/icons';
import { SelfCheckSection } from '@/components/settings/SelfCheckSection';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import SchemaCard from '@/components/system/SchemaCard';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, Section } from '@/components/verticals/kit';
import i18n from '@/i18n';
import { formatBytes } from '@/lib/format';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

const REFRESH_INTERVAL = 5_000;
const HEALTH_REFRESH_INTERVAL = 30_000;

const formatDuration = (sec: number): string | null => {
    if (!sec || sec < 0) return null;
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return i18n.t('diagnosticsPage.dur_dh', { d, h });
    if (h > 0) return i18n.t('diagnosticsPage.dur_hm', { h, m });
    return i18n.t('diagnosticsPage.dur_m', { m });
};

const SERVICE_NAMES: Record<string, string> = { api: 'API', postgres: 'PostgreSQL', redis: 'Redis' };

const usageTone = (pct: number) => (pct >= 90 ? 'critical' as const : pct >= 75 ? 'warning' as const : 'neutral' as const);

/** How full one resource of the server is: grey until it is worth a look. */
const Meter = ({ label, pct, note }: { label: ReactNode; pct: number; note: ReactNode }) => {
    const tone = usageTone(pct);
    return (
        <div className="min-w-0 bg-card px-4 py-3">
            <div className="truncate text-sm text-muted-foreground">{label}</div>
            <div className={cn('pt-1 text-2xl font-semibold leading-tight', tone === 'critical' && 'text-status-critical', tone === 'warning' && 'text-status-warning')}>
                {pct.toFixed(0)}<span className="ml-1 text-sm font-medium text-muted-foreground">%</span>
            </div>
            <RangeBar value={pct} tone={tone} className="mt-2" />
            <div className="mt-1.5 text-xs text-muted-foreground">{note}</div>
        </div>
    );
};

const ServiceState = ({ service, latency }: { service: ServiceHealth; latency?: number }) => {
    const { t } = useTranslation();
    const ms = service.latency_ms || latency;
    return (
        <span className="inline-flex flex-wrap items-center justify-end gap-x-3 font-normal">
            {service.ok
                ? !!ms && <span className="text-xs text-muted-foreground">{ms} ms</span>
                : service.message && <span className="text-xs text-muted-foreground">{service.message}</span>}
            <StatusBadge tone={service.ok ? 'good' : 'critical'}>{t(service.ok ? 'diagnosticsPage.healthy' : 'diagnosticsPage.down')}</StatusBadge>
        </span>
    );
};

const DiagnosticsPage = () => {
    const { t } = useTranslation();
    const isGlobalAdmin = useAuthStore((s) => s.isGlobalAdmin());
    const { data, isLoading, isError, error, refetch } = useQuery({
        queryKey: ['diagnostics'],
        queryFn: diagnosticsApi.get,
        refetchInterval: REFRESH_INTERVAL,
    });

    const { data: health } = useQuery({
        queryKey: ['health-detailed'],
        queryFn: healthApi.detailed,
        refetchInterval: HEALTH_REFRESH_INTERVAL,
    });

    const { data: schema } = useQuery({
        queryKey: ['schema-status'],
        queryFn: diagnosticsApi.schema,
        refetchInterval: REFRESH_INTERVAL,
        enabled: isGlobalAdmin,
    });

    const decimals = (v: number, digits: number) => v.toLocaleString(i18n.language, { minimumFractionDigits: digits, maximumFractionDigits: digits });
    const freeOf = (free: number, total: number) => t('diagnosticsPage.free_of', { free: formatBytes(free), total: formatBytes(total) });
    const disks = data?.disk ?? [];
    const network = data?.network ?? [];

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('diagnosticsPage.title')}
                icon={Activity}
                description={t('diagnosticsPage.subtitle', { s: REFRESH_INTERVAL / 1000 })}
            />

            {isGlobalAdmin && <SelfCheckSection />}

            {isLoading && <PageSkeleton rows={8} />}
            {isError && <ErrorState title={t('diagnosticsPage.load_failed')} error={error} onRetry={() => void refetch()} className={data ? 'py-4' : undefined} />}

            {data && (
                <>
                    {(data.cpu?.usage_pct !== undefined || data.memory || disks.length > 0) && (
                        <Section title={t('diagnosticsPage.resources')}>
                            <KpiGrid className="grid-cols-1 sm:grid-cols-3 md:grid-cols-3 xl:grid-cols-3">
                                {data.cpu?.usage_pct !== undefined && (
                                    <Meter label="CPU" pct={data.cpu.usage_pct} note={t('diagnosticsPage.cores_n', { count: data.cpu.cores })} />
                                )}
                                {data.memory && (
                                    <Meter label={t('diagnosticsPage.memory')} pct={data.memory.used_pct} note={freeOf(data.memory.available_bytes, data.memory.total_bytes)} />
                                )}
                                {disks.map((d) => (
                                    <Meter key={d.path} pct={d.used_pct} note={freeOf(d.total_bytes - d.used_bytes, d.total_bytes)}
                                        label={<>{t('diagnosticsPage.disk')} <span className="font-mono text-xs">{d.path}</span></>} />
                                ))}
                            </KpiGrid>
                            {disks.length === 0 && <p className="text-sm text-muted-foreground">{t('diagnosticsPage.no_mounts')}</p>}
                        </Section>
                    )}

                    <div className="grid items-start gap-6 lg:grid-cols-2">
                        <SettingsCard title={t('diagnosticsPage.host')}>
                            <DetailList>
                                <DetailItem label={t('diagnosticsPage.hostname')}><span className="break-all">{data.host.hostname}</span></DetailItem>
                                <DetailItem label={t('diagnosticsPage.os')}>{data.host.os} {data.host.arch}</DetailItem>
                                {data.host.kernel && <DetailItem label={t('diagnosticsPage.kernel')}>{data.host.kernel}</DetailItem>}
                                {data.cpu && <DetailItem label={t('diagnosticsPage.cores')}>{data.cpu.cores}</DetailItem>}
                                {data.cpu?.model_name && <DetailItem label={t('diagnosticsPage.model')}>{data.cpu.model_name}</DetailItem>}
                                {data.host.load_average && (
                                    <DetailItem label={t('diagnosticsPage.load')}>
                                        <span className="inline-flex gap-3">{data.host.load_average.map((x, i) => <span key={i}>{decimals(x, 2)}</span>)}</span>
                                    </DetailItem>
                                )}
                                <DetailItem label={t('diagnosticsPage.uptime')}>{formatDuration(data.host.uptime_sec ?? 0)}</DetailItem>
                            </DetailList>
                        </SettingsCard>

                        <SettingsCard title={t('diagnosticsPage.services')}>
                            <DetailList>
                                {Object.entries(data.services).map(([name, h]) => (
                                    <DetailItem key={name} label={SERVICE_NAMES[name] ?? name}>
                                        <ServiceState service={h} latency={name === 'postgres' ? health?.db.latency_ms : name === 'redis' ? health?.redis?.latency_ms : undefined} />
                                    </DetailItem>
                                ))}
                            </DetailList>
                            <h3 className="mb-1 mt-5 text-sm font-semibold">{t('diagnosticsPage.api_process')}</h3>
                            <DetailList>
                                <DetailItem label={t('diagnosticsPage.uptime')}>{formatDuration(data.host.api_uptime_sec)}</DetailItem>
                                {health && (
                                    <>
                                        <DetailItem label={t('diagnosticsPage.memory')}>{decimals(health.memory.alloc_mb, 1)} MB</DetailItem>
                                        <DetailItem label={t('diagnosticsPage.db_connections')}>{health.db.open_connections}</DetailItem>
                                        <DetailItem label={t('diagnosticsPage.goroutines')}>{health.goroutines}</DetailItem>
                                        <DetailItem label={t('diagnosticsPage.gc_runs')}>{health.memory.num_gc}</DetailItem>
                                    </>
                                )}
                            </DetailList>
                        </SettingsCard>
                    </div>

                    {schema && <SchemaCard info={schema} />}

                    <Section title={t('diagnosticsPage.network')}>
                        {network.length === 0 ? (
                            <EmptyState icon={Network} title={t('diagnosticsPage.no_ifaces')} className="rounded-lg border bg-card" />
                        ) : (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('diagnosticsPage.iface')}</TableHead>
                                            <TableHead>{t('diagnosticsPage.link')}</TableHead>
                                            <TableHead className="text-right">{t('diagnosticsPage.received')}</TableHead>
                                            <TableHead className="text-right">{t('diagnosticsPage.sent')}</TableHead>
                                            <TableHead className="text-right">{t('diagnosticsPage.errors')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {network.map((n) => {
                                            const errors = n.rx_errors + n.tx_errors;
                                            return (
                                                <TableRow key={n.name}>
                                                    <TableCell className="font-medium">{n.name}</TableCell>
                                                    <TableCell>
                                                        <StatusBadge tone={n.link_up ? 'good' : 'neutral'}>{t(n.link_up ? 'diagnosticsPage.link_up' : 'diagnosticsPage.link_down')}</StatusBadge>
                                                    </TableCell>
                                                    <TableCell className="text-right">{formatBytes(n.rx_bytes)}</TableCell>
                                                    <TableCell className="text-right">{formatBytes(n.tx_bytes)}</TableCell>
                                                    <TableCell className="text-right">
                                                        <span className={errors > 0 ? 'text-status-warning' : undefined}>{errors}</span>
                                                    </TableCell>
                                                </TableRow>
                                            );
                                        })}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </Section>
                </>
            )}
        </div>
    );
};

export default DiagnosticsPage;
