import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BarChart3, Download } from '@/components/icons';
import { mesApi, type ProductionRow, type ReportGroup } from '@/api/mes';
import { Figure, MachineSelect } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid } from '@/components/verticals/kit';
import { usePagination } from '@/hooks/useDataTable';
import { toCsv } from '@/lib/csv';
import { saveBlob } from '@/lib/download';
import { fmtDay, fmtNum, fmtWhen, pct } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';

const GROUPS: ReportGroup[] = ['shift', 'hour', 'day', 'order', 'item', 'machine', 'operator', 'reason'];

/** The pieces made, by shift, day, order, machine, operator, reason of the scrap. */
export default function ProductionReportPage() {
    const { t } = useTranslation();
    const [group, setGroup] = useState<ReportGroup>('shift');
    const [machine, setMachine] = useState<number | ''>('');
    const [days, setDays] = useState(7);
    const from = useMemo(() => daysAgoIso(days), [days]);
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['mes-production-report', group, machine, days],
        queryFn: () => mesApi.productionReport({ group_by: group, asset_id: machine || undefined, from }),
    });
    const rows = data?.rows ?? [];
    const page = usePagination(rows, 25);
    const name = (r: ProductionRow): string => {
        switch (group) {
            case 'shift': return `${fmtDay(r.day)}, ${r.label || t('mes.downtime.no_shift')}`;
            case 'day': return fmtDay(r.key);
            case 'hour': return fmtWhen(r.key);
            case 'machine': return r.label || t('mesRouting.no_machine');
            case 'reason': return r.key ? r.label || r.key : t('prod.report.no_reason');
            case 'item': return [r.key || t('prod.report.no_item'), r.label].filter(Boolean).join(', ');
            default: return r.label || r.key || '–';
        }
    };
    const planned = group === 'order' || group === 'item';
    const onlyScrap = group === 'reason';
    const total = data?.total;
    const exportCsv = () => {
        const head = [t(`prod.report.by.${group}`), t('mes.orders.good'), t('mes.orders.scrap'), t('prod.report.rework'), t('mes.quality'), t('prod.report.first_pass'), t('prod.report.planned'), t('prod.report.made')];
        saveBlob(new Blob(['\ufeff', toCsv([head, ...rows.map((r) => [name(r), r.good, r.scrap, r.rework, r.quality ?? '', r.first_pass ?? '', r.planned ?? '', r.made ?? ''])])], { type: 'text/csv;charset=utf-8' }),
            `${t('prod.report.file')}-${group}.csv`);
    };
    return (
        <div className="space-y-6">
            <PageHeader title={t('prod.report.title')} description={t('prod.report.help')}
                secondaryActions={rows.length > 0 ? <Button variant="outline" onClick={exportCsv}><Download size={16} /> {t('prod.report.csv')}</Button> : undefined} />
            <Toolbar>
                <Segmented className="[&>button]:shrink-0 [&>button]:basis-auto" label={t('vx.period')} value={days} onValueChange={setDays}
                    options={[1, 7, 30, 90].map((d) => ({ value: d, label: t('vx.downtime.days', { count: d }), title: t('mes.last_days', { count: d }) }))} />
                <MachineSelect className="sm:w-56" value={machine} onChange={setMachine} allowAll label={t('mes.machine')} />
                <div className="flex items-center gap-2">
                    <Label htmlFor="report-by" className="font-normal text-muted-foreground">{t('mes.downtime.group_by')}</Label>
                    <NativeSelect id="report-by" className="w-44" value={group} onChange={(e) => setGroup(e.target.value as ReportGroup)}>
                        {GROUPS.map((g) => <option key={g} value={g}>{t(`prod.report.by.${g}`)}</option>)}
                    </NativeSelect>
                </div>
            </Toolbar>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('prod.report.load_failed')}>
                <KpiGrid className="md:grid-cols-5 xl:grid-cols-5">
                    <Figure label={t('mes.orders.good')} value={fmtNum(total?.good, 2)} />
                    <Figure label={t('mes.orders.scrap')} value={fmtNum(total?.scrap, 2)} />
                    <Figure label={t('prod.report.rework')} value={fmtNum(total?.rework, 2)} help={t('prod.report.rework_help')} />
                    <Figure label={t('mes.quality')} value={pct(total?.quality)} unit={total?.quality != null ? '%' : undefined} help={t('prod.report.quality_help')} />
                    <Figure className="max-md:col-span-2" label={t('prod.report.first_pass')} value={pct(total?.first_pass)} unit={total?.first_pass != null ? '%' : undefined} help={t('prod.report.first_pass_help')} />
                </KpiGrid>
                <section className="mt-6 space-y-3">
                    {(group === 'operator' || group === 'reason') && <p className="max-w-[80ch] text-sm text-muted-foreground">{t(`prod.report.${group}_hint`)}</p>}
                    {rows.length === 0 ? <EmptyState className="rounded-lg border bg-card" icon={BarChart3} title={t('prod.report.empty')} description={t('prod.report.empty_hint')} /> : (
                        <div>
                            <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t(`prod.report.by.${group}`)}</TableHead>
                                        {!onlyScrap && <TableHead className="text-right">{t('mes.orders.good')}</TableHead>}
                                        <TableHead className="text-right">{t('mes.orders.scrap')}</TableHead>
                                        {onlyScrap ? <TableHead className="text-right">{t('vx.downtime.share')}</TableHead> : <>
                                            <TableHead className="text-right">{t('prod.report.rework')}</TableHead>
                                            <TableHead className="text-right">{t('mes.quality')}</TableHead>
                                            <TableHead className="text-right">{t('prod.report.first_pass')}</TableHead>
                                        </>}
                                        {planned && <TableHead className="text-right">{t('prod.report.planned_made')}</TableHead>}
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {page.visible.map((r) => (
                                            <TableRow key={`${r.key}|${r.label}`}>
                                                <TableCell className="font-medium">{name(r)}</TableCell>
                                                {!onlyScrap && <TableCell className="text-right">{fmtNum(r.good, 2)}</TableCell>}
                                                <TableCell className="text-right">{fmtNum(r.scrap, 2)}</TableCell>
                                                {onlyScrap ? <Percent v={total?.scrap ? (100 * r.scrap) / total.scrap : null} /> : <>
                                                    <TableCell className="text-right">{fmtNum(r.rework, 2)}</TableCell>
                                                    <Percent v={r.quality} />
                                                    <Percent v={r.first_pass} />
                                                </>}
                                                {planned && <TableCell className="whitespace-nowrap text-right"><span><span className="font-medium">{fmtNum(r.made, 2)}</span> <span className="text-muted-foreground">{t('vx.panel.of', { total: fmtNum(r.planned, 2) })}</span></span></TableCell>}
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                            <DataTablePagination {...page} />
                            {data?.truncated && <p className="mt-2 text-sm text-muted-foreground">{t('prod.report.truncated')}</p>}
                        </div>
                    )}
                </section>
            </QueryState>
        </div>
    );
}

const Percent = ({ v }: { v?: number | null }) => (
    <TableCell className="whitespace-nowrap text-right"><span>{pct(v)}{v != null && <span className="text-muted-foreground"> %</span>}</span></TableCell>
);
