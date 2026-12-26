import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { customKPIsApi, type CustomKPI } from '@/api/customKPIs';
import { Pencil, Plus, Target, Trash2 } from '@/components/icons';
import { KpiEditor } from '@/components/kpis/KpiEditor';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { formatKpi, kpiPeriod, kpiRemark, onTarget } from '@/lib/kpi';
import { formatPercent, MISSING } from '@/lib/oee';

/** The figures the plant makes of its own tags. They are shown on the dashboard. */
export default function CustomKPIsPage() {
    const { t } = useTranslation();
    const queries = useQueryClient();
    const [editing, setEditing] = useState<CustomKPI | null | undefined>(undefined);
    const kpis = useQuery({ queryKey: ['custom-kpis'], queryFn: ({ signal }) => customKPIsApi.list(signal), refetchInterval: 60_000 });

    const refresh = () => {
        void queries.invalidateQueries({ queryKey: ['custom-kpis'] });
        void queries.invalidateQueries({ queryKey: ['dashboard-overview'] });
    };
    const remove = async (k: CustomKPI) => {
        if (!(await confirmAction({ title: t('ask.delete_named', { name: k.name }), destructive: true }))) return;
        try {
            await customKPIsApi.delete(k.id);
            showApiSuccess(t('customKpis.deleted'));
        } catch (e) {
            showApiError(e, t('customKpis.delete_failed'));
        }
        refresh();
    };
    const add = <Button onClick={() => setEditing(null)}><Plus size={16} /> {t('customKpis.new')}</Button>;

    return (
        <div className="space-y-6">
            <PageHeader title={t('customKpis.title')} description={t('customKpis.subtitle')} actions={!!kpis.data?.length && add} />
            {kpis.isPending ? <PageSkeleton variant="table" rows={4} />
                : kpis.isError && !kpis.data ? <ErrorState title={t('customKpis.load_error')} error={kpis.error} onRetry={() => void kpis.refetch()} />
                    : (
                        <Card>
                            {kpis.data.length === 0
                                ? <EmptyState icon={Target} title={t('customKpis.empty')} description={t('customKpis.empty_hint')} action={add} />
                                : <KpiTable kpis={kpis.data} onEdit={setEditing} onDelete={(k) => void remove(k)} />}
                        </Card>
                    )}
            {editing !== undefined && <KpiEditor kpi={editing} onClose={() => setEditing(undefined)} />}
        </div>
    );
}

function KpiTable({ kpis, onEdit, onDelete }: { kpis: CustomKPI[]; onEdit: (k: CustomKPI) => void; onDelete: (k: CustomKPI) => void }) {
    const { t, i18n } = useTranslation();
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead>{t('common.name')}</TableHead>
                    <TableHead className="text-right">{t('customKpis.now')}</TableHead>
                    <TableHead>{t('customKpis.target')}</TableHead>
                    <TableHead>{t('customKpis.period')}</TableHead>
                    <TableHead>{t('customKpis.calculation')}</TableHead>
                    <TableHead>{t('customKpis.status')}</TableHead>
                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {kpis.map((k) => {
                    const { key, count } = kpiPeriod(k.period, k.window_minutes);
                    return (
                        <TableRow key={k.id}>
                            <TableCell className="font-medium">{k.name}</TableCell>
                            <TableCell className="text-right"><Now k={k} /></TableCell>
                            <TableCell>
                                {k.target_value === null || k.target_value === undefined
                                    ? <span className="text-muted-foreground">{MISSING}</span>
                                    : `${t(k.good_when === 'down' ? 'customKpis.at_most' : 'customKpis.at_least')} ${formatKpi(k.target_value, undefined, i18n.language)} ${k.unit}`}
                            </TableCell>
                            <TableCell>{k.aggregation === 'last' ? t('customKpis.period_last') : t(key, { count })}</TableCell>
                            <TableCell>
                                <div>
                                    <p>{t(`customKpis.agg_${k.aggregation}`)}</p>
                                    <p className="text-xs text-muted-foreground">{k.tag_alias || k.tag_id}</p>
                                </div>
                            </TableCell>
                            <TableCell><StatusBadge tone={k.active ? 'good' : 'neutral'}>{t(k.active ? 'customKpis.shown' : 'customKpis.hidden')}</StatusBadge></TableCell>
                            <TableCell>
                                <RowActions label={k.name} actions={[
                                    { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => onEdit(k) },
                                    { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: () => onDelete(k) },
                                ]} />
                            </TableCell>
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );
}

/** What the KPI is worth, or why it is not known. */
function Now({ k }: { k: CustomKPI }) {
    const { t, i18n } = useTranslation();
    const c = k.current;
    if (!c) return <span className="text-muted-foreground">{MISSING}</span>;
    const remark = kpiRemark(c);
    const missed = onTarget(c.value, k.target_value, k.good_when) === false;
    return (
        <div>
            <p className={missed ? 'font-semibold text-status-warning' : 'font-semibold'}>{formatKpi(c.value, c.decimals, i18n.language)}{c.value !== null && c.unit && ` ${c.unit}`}</p>
            {remark && <p className="text-xs text-muted-foreground">{t(`dashboardPage.kpi_${remark.key}`, { value: formatPercent(c.coverage, 0, i18n.language) })}</p>}
        </div>
    );
}
