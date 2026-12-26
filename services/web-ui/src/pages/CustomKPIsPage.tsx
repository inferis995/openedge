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
import { formatKpi, formatTarget, kpiPeriod, kpiRemark, onTarget } from '@/lib/kpi';
import { formatPercent, MISSING } from '@/lib/oee';
import { cn } from '@/lib/utils';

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

    return (
        <div className="space-y-6">
            <PageHeader
                title={t('customKpis.title')}
                description={t('customKpis.subtitle')}
                actions={<Button onClick={() => setEditing(null)}><Plus size={16} /> {t('customKpis.new')}</Button>}
            />

            {kpis.isPending ? <PageSkeleton variant="table" rows={4} />
                : kpis.isError && !kpis.data ? <ErrorState title={t('customKpis.load_error')} error={kpis.error} onRetry={() => void kpis.refetch()} />
                    : kpis.data.length === 0 ? (
                        <Card>
                            <EmptyState icon={Target} title={t('customKpis.empty')} description={t('customKpis.empty_hint')}
                                action={<Button variant="outline" onClick={() => setEditing(null)}><Plus size={16} /> {t('customKpis.new')}</Button>} />
                        </Card>
                    ) : (
                        <Card className="overflow-hidden">
                            <KpiTable kpis={kpis.data} onEdit={setEditing} onDelete={(k) => void remove(k)} />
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
                    <TableHead>KPI</TableHead>
                    <TableHead className="text-right">{t('customKpis.now')}</TableHead>
                    <TableHead className="text-right">{t('customKpis.target')}</TableHead>
                    <TableHead>{t('customKpis.calculation')}</TableHead>
                    <TableHead>{t('customKpis.status')}</TableHead>
                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {kpis.map((k) => {
                    const { key, count } = kpiPeriod(k.period, k.window_minutes);
                    const unit = k.unit || k.current?.unit;
                    return (
                        <TableRow key={k.id} className={cn(!k.active && 'text-muted-foreground')}>
                            <TableCell>
                                <div>
                                    <p className="font-medium">{k.name}</p>
                                    <p className="text-xs text-muted-foreground wrap-anywhere">{k.tag_alias || `#${k.tag_id}`}</p>
                                </div>
                            </TableCell>
                            <TableCell className="text-right"><Now k={k} /></TableCell>
                            <TableCell className="whitespace-nowrap text-right">
                                {k.target_value === null || k.target_value === undefined
                                    ? <span className="text-muted-foreground">{MISSING}</span>
                                    : (
                                        <span>
                                            <span className="text-muted-foreground">{t(k.good_when === 'down' ? 'customKpis.at_most' : 'customKpis.at_least')}</span>
                                            {' '}{formatTarget(k.target_value, i18n.language)}
                                            {unit && <span className="text-muted-foreground"> {unit}</span>}
                                        </span>
                                    )}
                            </TableCell>
                            <TableCell>
                                <div>
                                    <p>{t(`customKpis.agg_${k.aggregation}`)}</p>
                                    <p className="whitespace-nowrap text-xs text-muted-foreground">{k.aggregation === 'last' ? t('customKpis.period_last') : t(key, { count })}</p>
                                </div>
                            </TableCell>
                            <TableCell><StatusBadge tone={k.active ? 'good' : 'neutral'}>{t(k.active ? 'customKpis.shown' : 'customKpis.hidden')}</StatusBadge></TableCell>
                            <TableCell>
                                <RowActions label={k.name} actions={[
                                    { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => onEdit(k) },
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
            <p className={cn('whitespace-nowrap font-semibold', missed && 'text-status-warning', c.value === null && 'text-muted-foreground')}>
                {formatKpi(c.value, c.decimals, i18n.language)}
                {c.value !== null && c.unit && <span className="font-normal text-muted-foreground"> {c.unit}</span>}
            </p>
            {remark && <p className="text-xs text-muted-foreground">{t(`dashboardPage.kpi_${remark.key}`, { value: formatPercent(c.coverage, 0, i18n.language) })}</p>}
        </div>
    );
}
