import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2 } from '@/components/icons';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { PriorityMark } from '@/components/ui/priority-mark';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip, KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { fddApi, type FddFault } from '@/api/buildings';
import { ListDetail, PickOrg, SeverityBadge } from '@/components/buildings/common';
import { useFddNames } from '@/components/buildings/useFddNames';
import { activeCost, apiError, duration, money, num, sortFaults } from '@/lib/buildings';
import { fmtWhen } from '@/lib/mesFormat';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';
import { livePoll } from '@/lib/livePoll';
import { trendUrl } from '@/lib/trendView';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';

// The HVAC faults the rules (and the learning detector) found: the one that
// costs most first, and beside the list what it is, what to do and the proof.

/** The rule's condition with the tags' names in place of their ids ("t28 > 0.5"). */
function readableCondition(f: FddFault, lang: string): string[] {
    const named = (f.evidence.condition ?? '').replace(/\b\d+\.\d+\b/g, (n) => num(Number(n), lang, 6)).replace(/\bt(\d+)\b/g, (m, id) => f.evidence.tags.find((x) => x.tag_id === Number(id))?.alias ?? m);
    return /\|\||\(/.test(named) ? [named] : named.split(/\s*&&\s*/);
}

function FaultPanel({ fault, cmmsOn }: { fault: FddFault; cmmsOn: boolean }) {
    const { t, i18n } = useTranslation();
    const en = i18n.language.startsWith('en');
    const lang = i18n.language;
    const qc = useQueryClient();
    const { roleName } = useFddNames();
    const wo = useMutation({
        mutationFn: () => fddApi.workOrder(fault.id),
        onSuccess: (w) => {
            toast.success(t('bld.fdd.wo_created', { number: w.number }));
            qc.invalidateQueries({ queryKey: ['fdd-faults'] });
        },
        onError: (e) => toast.error(apiError(e)),
    });
    const { evidence } = fault;
    return (
        <Card className="divide-y text-sm">
            <div className="space-y-2 p-4">
                <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                    <span className="text-muted-foreground">{fault.equipment}</span>
                    <SeverityBadge severity={fault.severity} />
                </div>
                <h2 className="text-lg font-semibold leading-snug">{en ? fault.name_en : fault.name_it}</h2>
                <p>{en ? fault.description_en : fault.description_it}</p>
            </div>
            <DetailList className="px-4 py-2">
                <DetailItem label={t('bld.fdd.cost_hour')}>
                    <span className="inline-flex items-center gap-1">
                        <InfoTip className="-my-1">
                            {t(`bld.fdd.price_${fault.price_source === 'energy' ? 'energy' : 'configured'}`, { price: num(fault.price_eur_kwh, lang, 4) })}
                        </InfoTip>
                        {money(fault.cost_per_hour, lang, fault.currency)}
                    </span>
                </DetailItem>
                <DetailItem label={t('bld.fdd.cost_so_far')}>{money(fault.cost_so_far, lang, fault.currency)}</DetailItem>
                <DetailItem label={t('bld.fdd.waste')}>{num(fault.waste_kw, lang, 1)} <span className="font-normal text-muted-foreground">kW</span></DetailItem>
                <DetailItem label={t('bld.fdd.started')}>{fmtWhen(fault.started_at)}</DetailItem>
                <DetailItem label={t('bld.fdd.since')}>{duration(fault.hours_active)}</DetailItem>
                {fault.confidence !== undefined && <DetailItem label={t('bld.fdd.confidence')}>{Math.round(fault.confidence * 100)} %</DetailItem>}
            </DetailList>
            <div className="space-y-3 p-4">
                <h3 className="font-semibold">{t('bld.fdd.action')}</h3>
                <p>{en ? fault.action_en : fault.action_it}</p>
                {fault.work_order_id
                    ? <Button asChild variant="outline"><Link to={`/cmms?wo=${fault.work_order_id}`}>{t('bld.fdd.open_wo')}</Link></Button>
                    : cmmsOn && <Button onClick={() => wo.mutate()} disabled={wo.isPending}>{t('bld.fdd.create_wo')}</Button>}
            </div>
            <div className="space-y-3 p-4">
                <div className="flex items-baseline justify-between gap-4">
                    <h3 className="font-semibold">{t('bld.fdd.evidence')}</h3>
                    <Link className="shrink-0 font-medium text-primary hover:underline" to={trendUrl({ pens: evidence.tags.map((x) => x.tag_id), period: { from: evidence.from } })}>{t('bld.fdd.open_trend')}</Link>
                </div>
                {evidence.finding && (
                    <p>{t('bld.fdd.finding', {
                        actual: num(evidence.finding.actual, lang, 2),
                        expected: num(evidence.finding.expected, lang, 2), z: num(evidence.finding.z, lang, 1),
                    })}</p>
                )}
                {evidence.condition && (
                    <ul className="space-y-1">
                        {readableCondition(fault, lang).map((c) => <li key={c} className="break-words">{c}</li>)}
                    </ul>
                )}
                <DetailList className="border-t">
                    {evidence.tags.map((x) => (
                        <DetailItem key={x.tag_id} label={roleName(fault.template, x.role)}>
                            {x.alias}{x.unit && <span className="font-normal text-muted-foreground"> ({x.unit})</span>}
                        </DetailItem>
                    ))}
                </DetailList>
            </div>
        </Card>
    );
}

export default function FddPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const mods = useOrgModules(selectedOrgId);
    const [all, setAll] = useState(false);
    const [picked, setPicked] = useState<number | null>(null);
    const faults = useQuery({
        queryKey: ['fdd-faults', selectedOrgId, all],
        queryFn: () => fddApi.faults(all ? undefined : 'active'),
        enabled: !!selectedOrgId,
        refetchInterval: livePoll(15_000),
        // From "active" to "all" the page stays where it is; of another organization nothing is kept.
        placeholderData: (prev, q) => (q?.queryKey[1] === selectedOrgId ? prev : undefined),
    });
    if (!selectedOrgId) return <PickOrg title={t('bld.fdd.title')} />;
    const lang = i18n.language;
    const en = lang.startsWith('en');
    const list = sortFaults(faults.data?.faults ?? []);
    const active = list.filter((f) => f.status === 'active');
    const worst = active.reduce((m, f) => Math.max(m, f.cost_per_hour), 0);
    // The list refreshes under the reader: a fault that went away gives the panel back to the first.
    const found = list.find((f) => f.id === picked);
    const shown = found ?? list[0];
    const unitsLink = <Button asChild variant="outline"><Link to="/fdd/equipment">{t('vx.fdd.units_link')}</Link></Button>;
    return (
        <div className="space-y-6">
            <PageHeader title={t('bld.fdd.title')} description={t('vx.fdd.help')} actions={unitsLink} />
            {faults.isLoading ? <PageSkeleton rows={4} /> : faults.error ? <ErrorState error={faults.error} onRetry={() => void faults.refetch()} /> : (
                <>
                    <KpiGrid className="lg:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('bld.fdd.active')} value={num(active.length, lang, 0)}
                            tone={active.some((f) => f.severity === 'critical') ? 'critical' : active.length ? 'warning' : undefined} />
                        <KpiTile label={t('bld.fdd.active_cost')} value={money(activeCost(list), lang)} unit={t('bld.fdd.per_hour')} help={t('vx.fdd.kpi.cost')} />
                        <KpiTile label={t('bld.fdd.daily_cost')} value={money(activeCost(list) * 24, lang)} help={t('vx.fdd.kpi.daily')} />
                        <KpiTile label={t('bld.fdd.learned')} value={num(active.filter((f) => f.source === 'learned').length, lang, 0)} help={t('vx.fdd.kpi.learned')} />
                    </KpiGrid>
                    <Section title={t('bld.fdd.faults_by_cost')} actions={(
                        <Segmented value={all ? 'all' : 'active'} onValueChange={(v) => setAll(v === 'all')} label={t('bld.fdd.show')} options={[
                            { value: 'active', label: t('bld.fdd.show_active') },
                            { value: 'all', label: t('bld.fdd.show_cleared') },
                        ]} />
                    )}>
                        {!shown ? (
                            <Card><EmptyState icon={CheckCircle2} title={t('bld.fdd.none')} description={t('vx.fdd.none_hint')} action={unitsLink} /></Card>
                        ) : (
                            <ListDetail className="xl:grid-cols-[minmax(0,1fr)_25rem]" picked={found ? found.id : null} onBack={() => setPicked(null)} backLabel={t('bld.fdd.all_faults')} list={(
                                <div className="overflow-hidden rounded-lg border bg-card">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('bld.fdd.fault')}</TableHead>
                                                <TableHead>{t('bld.fdd.started')}</TableHead>
                                                <TableHead className="text-right">{t('bld.fdd.cost_hour')}</TableHead>
                                                <TableHead className="text-right">{t('bld.fdd.cost_so_far')}</TableHead>
                                                <TableHead>{t('bld.fdd.work_order')}</TableHead>
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {list.map((f) => (
                                                <TableRow key={f.id} className={cn('cursor-pointer', f.id === shown.id && 'xl:bg-primary/8 xl:hover:bg-primary/8')} onClick={() => setPicked(f.id)}>
                                                    <TableCell>
                                                        <div className="flex min-w-0 items-start gap-2.5 text-left">
                                                            <PriorityMark level={severityPriority(f.severity)} active={f.status === 'active'} label={t(`bld.severity.${f.severity}`, { defaultValue: f.severity })} className="mt-0.5 size-[1.125rem]" />
                                                            <div className="min-w-0">
                                                                <button type="button" className="text-left font-medium hover:underline">{en ? f.name_en : f.name_it}</button>
                                                                <span className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                                                                    {f.equipment}
                                                                    {f.source === 'learned' && <Badge variant="outline">{t('bld.fdd.learned_badge')}</Badge>}
                                                                    {f.status === 'cleared' && <Badge variant="muted">{t('bld.fdd.cleared')}</Badge>}
                                                                </span>
                                                            </div>
                                                        </div>
                                                    </TableCell>
                                                    <TableCell className="whitespace-nowrap">{fmtWhen(f.started_at)}</TableCell>
                                                    <TableCell className="text-right">
                                                        <div className="ml-auto w-24 max-sm:w-32">
                                                            {money(f.cost_per_hour, lang, f.currency)}
                                                            {f.status === 'active' && worst > 0 && <RangeBar value={f.cost_per_hour} max={worst} className="mt-1 h-1" />}
                                                        </div>
                                                    </TableCell>
                                                    <TableCell className="text-right">{money(f.cost_so_far, lang, f.currency)}</TableCell>
                                                    <TableCell>{f.work_order_id
                                                        ? <Link className="font-medium text-primary hover:underline" to={`/cmms?wo=${f.work_order_id}`} onClick={(e) => e.stopPropagation()}>{t('bld.fdd.wo_link')}</Link>
                                                        : <span className="text-muted-foreground">{t('bld.fdd.wo_none')}</span>}</TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                            )}>
                                <FaultPanel key={shown.id} fault={shown} cmmsOn={!mods || mods.has('cmms')} />
                            </ListDetail>
                        )}
                    </Section>
                </>
            )}
        </div>
    );
}
