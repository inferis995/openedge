import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

import { healthApi, type DBStatsResponse } from '@/api/health';
import type { GlobalSettings } from '@/api/system';
import { RefreshCw } from '@/components/icons';
import { SettingsCard } from '@/components/settings/SettingsCard';
import HistoryRetentionCard from '@/components/system/HistoryRetentionCard';
import { IconButton } from '@/components/ui/icon-button';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { formatNumber } from '@/lib/historyFormat';
import { startLoad } from '@/lib/startLoad';
import { DEFAULT_MAX_INTERVAL_S } from '@/lib/storageSettings';

const REFRESH = 60_000;

const Missing = () => <span className="font-normal text-muted-foreground">–</span>;

/** How big the database is, how long the history goes back, how long to keep it. */
export default function DatabaseSettings({ settings, orgId, onSaved }: {
    settings: GlobalSettings | null;
    orgId: number | null;
    onSaved: () => void | Promise<void>;
}) {
    const { t, i18n } = useTranslation();
    const [stats, setStats] = useState<DBStatsResponse | null>(null);
    const [error, setError] = useState<unknown>(null);
    // True from the start: the effect reads the figures straight away.
    const [loading, setLoading] = useState(true);

    const fetchStats = useCallback(async () => {
        try {
            setStats(await healthApi.dbStats());
            setError(null);
        } catch (e) {
            console.error('Failed to load DB stats:', e);
            setError(e);
        } finally {
            setLoading(false);
        }
    }, []);
    const load = useCallback(() => {
        setLoading(true);
        void fetchStats();
    }, [fetchStats]);

    useEffect(() => {
        startLoad(fetchStats);
        const timer = setInterval(load, REFRESH);
        return () => clearInterval(timer);
    }, [orgId, fetchStats, load]);

    const n = (v: number, digits = 0) => formatNumber(v, digits, i18n.language);
    const day = (iso?: string) => (iso ? new Date(iso).toLocaleDateString(i18n.language, { dateStyle: 'medium' }) : <Missing />);
    const time = (iso?: string) => (iso ? new Date(iso).toLocaleTimeString(i18n.language, { timeStyle: 'short' }) : undefined);

    return (
        <>
            <Section title={t('systemPage.db_stats')} description={t('systemPage.db_stats_desc')}
                actions={<IconButton icon={RefreshCw} label={t('common.refresh')} variant="outline" onClick={load} disabled={loading} spin={loading} />}>
                {!stats && loading && <PageSkeleton rows={5} />}
                {!stats && !loading && <ErrorState title={t('systemPage.db_stats_failed')} error={error} onRetry={load} />}
                {stats && (
                    <div className="space-y-4">
                        <KpiGrid className="md:grid-cols-3 xl:grid-cols-5">
                            <KpiTile label={t('systemPage.db_size')} value={n(stats.db_size_mb ?? 0, 1)} unit="MB" />
                            <KpiTile label={t('systemPage.historian_space')} value={n(stats.historian_size_mb ?? 0, 1)} unit="MB" />
                            <KpiTile label={t('systemPage.historian_rows')} value={n(stats.historian_rows ?? 0)} />
                            <KpiTile label={t('systemPage.oldest')} value={day(stats.oldest_ts)} period={time(stats.oldest_ts)} />
                            <KpiTile label={t('systemPage.newest')} value={day(stats.newest_ts)} period={time(stats.newest_ts)} />
                        </KpiGrid>
                        {!!stats.tables?.length && (
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('systemPage.col_table')}</TableHead>
                                            <TableHead className="text-right">{t('systemPage.col_rows')}</TableHead>
                                            <TableHead className="text-right">{t('systemPage.col_size')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {stats.tables.map((row) => (
                                            <TableRow key={row.table}>
                                                <TableCell>
                                                    <div>
                                                        <div className="break-all font-mono text-xs">{row.table}</div>
                                                        {row.table.startsWith('_hyper_') && <div className="text-xs text-muted-foreground">{t('systemPage.table_chunk')}</div>}
                                                    </div>
                                                </TableCell>
                                                <TableCell className="text-right">{n(row.rows)}</TableCell>
                                                <TableCell className="text-right">{n(row.size_mb ?? 0, 2)}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        )}
                    </div>
                )}
            </Section>

            <HistoryRetentionCard current={settings?.historian_retention_days}
                longest={settings ? settings.historian_max_interval_s ?? String(DEFAULT_MAX_INTERVAL_S) : undefined} onSaved={() => void onSaved()} />

            <SettingsCard title={t('systemPage.cli_title')} description={t('systemPage.cli_desc')}>
                <dl className="divide-y text-sm">
                    {[
                        [t('systemPage.cli_backup'), './scripts/backup.sh [days_to_keep]'],
                        [t('systemPage.cli_restore'), './scripts/restore.sh backups/openedge_industrial_edge_YYYYmmdd_HHMMSS.sql.gz'],
                        [t('systemPage.cli_location'), './backups/'],
                    ].map(([label, code]) => (
                        <div key={code} className="grid gap-1 py-3 first:pt-0 last:pb-0 sm:grid-cols-[13rem_minmax(0,1fr)] sm:gap-4">
                            <dt className="font-medium">{label}</dt>
                            <dd className="min-w-0"><code className="break-all font-mono">{code}</code></dd>
                        </div>
                    ))}
                </dl>
            </SettingsCard>
        </>
    );
}
