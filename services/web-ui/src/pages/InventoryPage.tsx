import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { ClipboardList, Download, RefreshCw } from '@/components/icons';
import { inventoryApi, InventoryDevice, InventoryResponse } from '@/api/inventory';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { driverLabel, gatewayName } from '@/lib/gatewayDrivers';
import { startLoad } from '@/lib/startLoad';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';
import type { Gateway } from '@/types';

type Health = 'offline' | 'error' | 'unknown' | 'online' | 'disabled';
const HEALTHS: Health[] = ['offline', 'error', 'unknown', 'online', 'disabled'];
const TONE: Record<Health, StatusTone> = { offline: 'critical', error: 'critical', unknown: 'neutral', online: 'good', disabled: 'neutral' };

// Lo stato che il driver ha riportato per ultimo. Un gateway disabilitato non è
// un guasto — nessuno gli sta chiedendo niente — e mostrarlo in rosso è il modo
// più rapido per far smettere di guardare questa pagina.
const healthOf = (d: InventoryDevice): Health =>
    !d.enabled ? 'disabled' : d.health === 'online' || d.health === 'offline' || d.health === 'error' ? d.health : 'unknown';

const deviceName = (d: InventoryDevice) => gatewayName({ name: d.name, driver_type: d.protocol as Gateway['driver_type'] });

/** Today as the person sees it, for the file's name. */
const localDay = () => {
    const d = new Date();
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};

export function InventoryPage() {
    const { t, i18n } = useTranslation();
    const [data, setData] = useState<InventoryResponse | null>(null);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<unknown>(null);
    const [exporting, setExporting] = useState(false);
    const [query, setQuery] = useState('');
    const [health, setHealth] = useState<Health | null>(null);

    // Fetch without flipping the loading flag first: on mount it is already true.
    const fetchInventory = async () => {
        try {
            setData(await inventoryApi.get());
            setError(null);
        } catch (err) {
            console.error('inventory', err);
            setError(err);
            toast.error(t('inventoryPage.load_failed'));
        } finally {
            setLoading(false);
        }
    };

    const load = () => {
        setLoading(true);
        return fetchInventory();
    };

    useEffect(() => {
        startLoad(fetchInventory);
        // eslint-disable-next-line react-hooks/exhaustive-deps -- mount-once load; fetchInventory is recreated per render by design
    }, []);

    const handleExport = async () => {
        setExporting(true);
        try {
            const blob = await inventoryApi.exportCsv();
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = `${t('inventoryPage.export_filename')}-${localDay()}.csv`;
            a.click();
            URL.revokeObjectURL(url);
        } catch (err) {
            console.error('inventory export', err);
            toast.error(t('inventoryPage.export_failed'));
        } finally {
            setExporting(false);
        }
    };

    const matching = useMemo(() => {
        const all = data?.devices ?? [];
        const q = query.trim().toLowerCase();
        if (!q) return all;
        return all.filter((d) =>
            [d.name, deviceName(d), d.site, d.area, d.organization, d.protocol, driverLabel(d.protocol), d.endpoint]
                .some((field) => (field ?? '').toLowerCase().includes(q)),
        );
    }, [data, query]);
    const devices = useMemo(() => (health ? matching.filter((d) => healthOf(d) === health) : matching), [matching, health]);
    const pager = usePagination(devices, 50);
    const manyOrgs = useMemo(() => new Set((data?.devices ?? []).map((d) => d.organization)).size > 1, [data]);
    const total = data?.devices.length ?? 0;

    const seen = (iso?: string) => {
        const d = iso ? new Date(iso) : null;
        return d && !Number.isNaN(d.getTime())
            ? d.toLocaleString(i18n.language, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
            : t('inventoryPage.never');
    };

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('inventoryPage.title')}
                description={t('inventoryPage.subtitle')}
                secondaryActions={
                    <Button variant="outline" onClick={() => void load()} disabled={loading}>
                        <RefreshCw size={16} className={loading ? 'animate-spin' : ''} /> {t('inventoryPage.refresh')}
                    </Button>
                }
                actions={
                    <Button onClick={() => void handleExport()} disabled={exporting || loading}>
                        <Download size={16} /> {exporting ? t('inventoryPage.exporting') : t('inventoryPage.export_csv')}
                    </Button>
                }
            />

            {loading && !data ? <PageSkeleton /> : error && !data ? (
                <ErrorState title={t('inventoryPage.load_failed')} error={error} onRetry={() => void load()} />
            ) : total === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={ClipboardList} title={t('inventoryPage.empty')} description={t('inventoryPage.empty_desc')} />
                </div>
            ) : (<>
                <Toolbar>
                    <SearchInput value={query} onValueChange={(v) => { setQuery(v); pager.setPage(0); }}
                        placeholder={t('inventoryPage.search_placeholder')} className="sm:w-80" />
                    <div className="flex flex-wrap gap-2">
                        {HEALTHS.map((h) => {
                            const n = matching.filter((d) => healthOf(d) === h).length;
                            // The one that asks for somebody is always there, at zero too.
                            if (n === 0 && h !== 'offline' && health !== h) return null;
                            return (
                                <FilterChip key={h} count={n} pressed={health === h} onPressedChange={(on) => { setHealth(on ? h : null); pager.setPage(0); }}>
                                    {t(`inventoryPage.health_${h}`)}
                                </FilterChip>
                            );
                        })}
                    </div>
                    <p className="ml-auto text-sm text-muted-foreground">
                        {t('inventoryPage.total_devices', { count: devices.length })}, {t('inventoryPage.total_tags', { count: devices.reduce((n, d) => n + d.tags, 0) })}
                    </p>
                </Toolbar>

                <div className={cn('overflow-hidden rounded-lg border bg-card', loading && 'opacity-60')}>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('common.gateway')}</TableHead>
                                <TableHead>{t('inventoryPage.col_status')}</TableHead>
                                <TableHead>{t('inventoryPage.col_last_seen')}</TableHead>
                                <TableHead>{t('inventoryPage.col_protocol')}</TableHead>
                                <TableHead>{t('inventoryPage.col_address')}</TableHead>
                                <TableHead>{t('common.area')}</TableHead>
                                <TableHead className="text-right">{t('inventoryPage.col_tags')}</TableHead>
                                <TableHead className="text-right">{t('inventoryPage.col_historized')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {devices.length === 0 && (
                                <TableRow>
                                    <TableCell colSpan={8} className="py-8 text-center text-muted-foreground">{t('inventoryPage.no_match')}</TableCell>
                                </TableRow>
                            )}
                            {pager.visible.map((d) => {
                                const h = healthOf(d);
                                return (
                                    <TableRow key={d.gateway_id}>
                                        <TableCell className="font-medium">{deviceName(d)}</TableCell>
                                        <TableCell><StatusBadge tone={TONE[h]}>{t(`inventoryPage.health_${h}`)}</StatusBadge></TableCell>
                                        <TableCell className="whitespace-nowrap">{seen(d.health_seen_at)}</TableCell>
                                        <TableCell>{driverLabel(d.protocol)}</TableCell>
                                        <TableCell>{d.endpoint && d.endpoint !== '–' ? <span className="font-mono text-xs">{d.endpoint}</span> : <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell>
                                            <span className="block">{d.area}
                                                <span className="block text-xs text-muted-foreground">{manyOrgs ? `${d.site}, ${d.organization}` : d.site}</span></span>
                                        </TableCell>
                                        <TableCell className="text-right">{d.tags}</TableCell>
                                        <TableCell className="text-right text-muted-foreground">{d.historized_tags}</TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
                <DataTablePagination {...pager} />
            </>)}
        </div>
    );
}

export default InventoryPage;
