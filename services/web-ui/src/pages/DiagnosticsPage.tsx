import { useQuery } from '@tanstack/react-query';
import { Activity, CheckCircle, Cpu, Database, HardDrive, MemoryStick, Network as NetIcon, ServerCog, XCircle } from '@/components/icons';

import { diagnosticsApi, DiskInfo, NetworkIfInfo, ServiceHealth } from '@/api/diagnostics';
import { healthApi, SystemHealth } from '@/api/health';
import { Badge } from '@/components/ui/badge';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';
import {
    Table, TableBody, TableCell, TableHead, TableHeader, TableRow,
} from '@/components/ui/table';
import { SelfCheckSection } from '@/components/settings/SelfCheckSection';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import SchemaCard from '@/components/system/SchemaCard';
import { useAuthStore } from '@/stores/useAuthStore';

const REFRESH_INTERVAL = 5_000;
const HEALTH_REFRESH_INTERVAL = 30_000;

const formatBytes = (n: number): string => {
    if (n < 1024) return `${n} B`;
    const units = ['KB', 'MB', 'GB', 'TB'];
    let v = n / 1024, i = 0;
    while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
    return `${v.toFixed(1)} ${units[i]}`;
};

const formatDuration = (sec: number): string => {
    if (!sec || sec < 0) return '—';
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    if (d > 0) return i18n.t('diagnosticsPage.dur_dh', { d, h });
    if (h > 0) return i18n.t('diagnosticsPage.dur_hm', { h, m });
    return i18n.t('diagnosticsPage.dur_m', { m });
};

const usageBarColour = (pct: number): string => {
    if (pct >= 90) return 'bg-status-critical';
    if (pct >= 75) return 'bg-status-warning';
    return 'bg-status-good';
};

const HealthDot = ({ h }: { h: ServiceHealth }) => {
    const { t } = useTranslation();
    return (
        <span
            className={`inline-block w-2.5 h-2.5 rounded-full mr-2 ${h.ok ? 'bg-status-good' : 'bg-status-critical'}`}
            title={h.message ?? (h.ok ? t('diagnosticsPage.healthy') : t('diagnosticsPage.down'))}
        />
    );
};

const UsageBar = ({ pct }: { pct: number }) => (
    <div className="w-full h-2 bg-muted rounded">
        <div className={`h-2 rounded ${usageBarColour(pct)}`} style={{ width: `${Math.min(100, pct).toFixed(0)}%` }} />
    </div>
);

const Card = ({ icon, title, children }: { icon: React.ReactNode; title: string; children: React.ReactNode }) => (
    <div className="rounded-md border bg-card p-4 space-y-3">
        <div className="flex items-center gap-2 text-sm font-semibold text-muted-foreground">
            {icon} <span>{title}</span>
        </div>
        {children}
    </div>
);

const StatusIcon = ({ ok }: { ok: boolean }) =>
    ok ? <CheckCircle size={16} className="text-status-good" /> : <XCircle size={16} className="text-status-critical" />;

const SystemHealthSection = ({ health }: { health: SystemHealth }) => {
    const { t } = useTranslation();
    return (
    <div className="space-y-2">
        <h3 className="text-sm font-semibold text-muted-foreground">{t('diagnosticsPage.health')}</h3>
        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 gap-3">
            <div className="rounded-md border bg-card p-3 flex flex-col gap-1">
                <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <Database size={16} /> {t('diagnosticsPage.db')}
                </div>
                <div className="flex items-center gap-1">
                    <StatusIcon ok={health.db.ok} />
                    <span className="text-sm font-medium">{health.db.latency_ms} ms</span>
                </div>
                <span className="text-xs text-muted-foreground">{t('diagnosticsPage.conns', { count: health.db.open_connections })}</span>
            </div>

            <div className="rounded-md border bg-card p-3 flex flex-col gap-1">
                <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <Database size={16} /> Redis
                </div>
                {health.redis ? (
                    <>
                        <div className="flex items-center gap-1">
                            <StatusIcon ok={health.redis.ok} />
                            <span className="text-sm font-medium">{health.redis.latency_ms} ms</span>
                        </div>
                        <span className="text-xs text-muted-foreground">{health.redis.ok ? t('diagnosticsPage.connected') : t('diagnosticsPage.disconnected')}</span>
                    </>
                ) : (
                    <span className="text-xs text-muted-foreground">{t('diagnosticsPage.not_configured')}</span>
                )}
            </div>

            <div className="rounded-md border bg-card p-3 flex flex-col gap-1">
                <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <MemoryStick size={16} /> {t('diagnosticsPage.memory')}
                </div>
                <span className="text-sm font-medium">{health.memory.alloc_mb.toFixed(1)} MB</span>
                <span className="text-xs text-muted-foreground">{t('diagnosticsPage.gc_runs', { n: health.memory.num_gc })}</span>
            </div>

            <div className="rounded-md border bg-card p-3 flex flex-col gap-1">
                <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <Activity size={16} /> {t('diagnosticsPage.goroutines')}
                </div>
                <span className="text-sm font-medium">{health.goroutines}</span>
                <span className="text-xs text-muted-foreground">{t('diagnosticsPage.active')}</span>
            </div>

            <div className="rounded-md border bg-card p-3 flex flex-col gap-1">
                <div className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <ServerCog size={16} /> {t('diagnosticsPage.uptime')}
                </div>
                <span className="text-sm font-medium">{formatDuration(health.uptime_seconds)}</span>
                <span className="text-xs text-muted-foreground">{t('diagnosticsPage.api_process')}</span>
            </div>
        </div>
    </div>
    );
};

const DiagnosticsPage = () => {
    const { t } = useTranslation();
    const isGlobalAdmin = useAuthStore((s) => s.isGlobalAdmin());
    const { data, isLoading, isError, error } = useQuery({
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

    if (isLoading) return <div className="p-8 text-muted-foreground">{t('common.loading')}</div>;
    if (isError) return <div className="p-8 text-status-critical">{t('diagnosticsPage.load_failed', { reason: (error as Error)?.message })}</div>;
    if (!data) return null;

    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('diagnosticsPage.title')}
                icon={Activity}
                description={t('diagnosticsPage.subtitle', { s: REFRESH_INTERVAL / 1000 })}
            />

            {isGlobalAdmin && <SelfCheckSection />}

            {health && <SystemHealthSection health={health} />}

            {schema && <SchemaCard info={schema} />}

            <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">

                <Card icon={<ServerCog size={16} />} title={t('diagnosticsPage.host')}>
                    <div className="space-y-1 text-sm">
                        <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.hostname')}</span><span className="font-mono">{data.host.hostname}</span></div>
                        <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.os')}</span><span>{data.host.os} {data.host.arch}</span></div>
                        {data.host.kernel && (
                            <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.kernel')}</span><span className="font-mono text-xs">{data.host.kernel}</span></div>
                        )}
                        <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.host_uptime')}</span><span>{formatDuration(data.host.uptime_sec ?? 0)}</span></div>
                        <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.api_uptime')}</span><span>{formatDuration(data.host.api_uptime_sec)}</span></div>
                        {data.host.load_average && (
                            <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.load')}</span>
                                <span className="font-mono text-xs">{data.host.load_average.map((x) => x.toFixed(2)).join(' / ')}</span>
                            </div>
                        )}
                    </div>
                </Card>

                {data.cpu && (
                    <Card icon={<Cpu size={16} />} title="CPU">
                        <div className="space-y-2 text-sm">
                            <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.cores')}</span><span>{data.cpu.cores}</span></div>
                            {data.cpu.model_name && (
                                <div className="flex justify-between gap-2">
                                    <span className="text-muted-foreground shrink-0">{t('diagnosticsPage.model')}</span>
                                    <span className="text-xs text-right truncate" title={data.cpu.model_name}>{data.cpu.model_name}</span>
                                </div>
                            )}
                            {data.cpu.usage_pct !== undefined && (
                                <div className="space-y-1">
                                    <div className="flex justify-between text-xs"><span>{t('diagnosticsPage.usage')}</span><span>{data.cpu.usage_pct.toFixed(0)}%</span></div>
                                    <UsageBar pct={data.cpu.usage_pct} />
                                </div>
                            )}
                        </div>
                    </Card>
                )}

                {data.memory && (
                    <Card icon={<MemoryStick size={16} />} title={t('diagnosticsPage.memory')}>
                        <div className="space-y-2 text-sm">
                            <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.total')}</span><span>{formatBytes(data.memory.total_bytes)}</span></div>
                            <div className="flex justify-between"><span className="text-muted-foreground">{t('diagnosticsPage.available')}</span><span>{formatBytes(data.memory.available_bytes)}</span></div>
                            <div className="space-y-1">
                                <div className="flex justify-between text-xs"><span>{t('diagnosticsPage.used')}</span><span>{data.memory.used_pct.toFixed(0)}%</span></div>
                                <UsageBar pct={data.memory.used_pct} />
                            </div>
                        </div>
                    </Card>
                )}

                <Card icon={<HardDrive size={16} />} title={t('diagnosticsPage.disk')}>
                    {(data.disk?.length ?? 0) === 0
                        ? <p className="text-sm text-muted-foreground">{t('diagnosticsPage.no_mounts')}</p>
                        : (
                            <div className="space-y-3 text-sm">
                                {(data.disk ?? []).map((d: DiskInfo) => (
                                    <div key={d.path} className="space-y-1">
                                        <div className="flex justify-between text-xs">
                                            <span className="font-mono">{d.path}</span>
                                            <span>{formatBytes(d.used_bytes)} / {formatBytes(d.total_bytes)} ({d.used_pct.toFixed(0)}%)</span>
                                        </div>
                                        <UsageBar pct={d.used_pct} />
                                    </div>
                                ))}
                            </div>
                        )}
                </Card>

                <Card icon={<NetIcon size={16} />} title={t('diagnosticsPage.network')}>
                    {(data.network?.length ?? 0) === 0
                        ? <p className="text-sm text-muted-foreground">{t('diagnosticsPage.no_ifaces')}</p>
                        : (
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('diagnosticsPage.iface')}</TableHead>
                                        <TableHead>{t('diagnosticsPage.link')}</TableHead>
                                        <TableHead>RX</TableHead>
                                        <TableHead>TX</TableHead>
                                        <TableHead>{t('diagnosticsPage.errors')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {(data.network ?? []).map((n: NetworkIfInfo) => (
                                        <TableRow key={n.name}>
                                            <TableCell className="font-mono text-xs">{n.name}</TableCell>
                                            <TableCell>
                                                <Badge className={n.link_up
                                                    ? 'bg-status-good/10 text-status-good border-none'
                                                    : 'bg-status-critical/10 text-status-critical border-none'}>
                                                    {n.link_up ? t('diagnosticsPage.link_up') : t('diagnosticsPage.link_down')}
                                                </Badge>
                                            </TableCell>
                                            <TableCell className="text-xs">{formatBytes(n.rx_bytes)}</TableCell>
                                            <TableCell className="text-xs">{formatBytes(n.tx_bytes)}</TableCell>
                                            <TableCell className="text-xs">{n.rx_errors + n.tx_errors}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                </Card>

                <Card icon={<Activity size={16} />} title={t('diagnosticsPage.services')}>
                    <div className="space-y-2 text-sm">
                        {Object.entries(data.services).map(([name, h]) => (
                            <div key={name} className="flex items-center justify-between">
                                <span className="flex items-center"><HealthDot h={h} /><span className="font-mono">{name}</span></span>
                                <span className="text-xs text-muted-foreground">
                                    {h.ok ? (h.latency_ms ? `${h.latency_ms} ms` : t('diagnosticsPage.ok')) : (h.message ?? t('diagnosticsPage.down'))}
                                </span>
                            </div>
                        ))}
                    </div>
                </Card>

            </div>
        </div>
    );
};

export default DiagnosticsPage;
