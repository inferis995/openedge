import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, CheckCircle2, ClipboardList, Factory, MonitorSmartphone } from 'lucide-react';

import { mesApi, type DowntimeEvent, type OrderAction } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import { showApiError } from '@/lib/api-error-handler';
import { allowedActions, formatDuration } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Figure, MachineSelect, Progress, StatusBadge, Unanswered } from '@/components/mes/common';
import { fmtNum, fmtTime, pct } from '@/lib/mesFormat';
import { quantityEntry, untilAnswered, type QuantityEntry } from '@/lib/quantityEntry';
import { JustifyDialog } from '@/components/mes/JustifyDialog';
import { SampleForm } from '@/components/mes/SampleForm';
import { PageHeader } from '@/components/ui/page-header';
import { CurrentOperationCard } from '@/components/mes/CurrentOperationCard';
import { BatchPanelCard } from '@/components/batch/BatchPanelCard';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ConnectionBanner } from '@/components/verticals/kit';
import { cn } from '@/lib/utils';
import LaborPanelCard from '@/components/labor/LaborPanelCard';
import PanelNcCard from '@/components/quality/PanelNcCard';
import { MachineQueueCard } from '@/components/scheduling/MachineQueueCard';

const MACHINE_KEY = 'openedge.operator-panel.machine';

function storedMachine(): number | '' {
    try {
        const v = Number(localStorage.getItem(MACHINE_KEY));
        return v > 0 ? v : '';
    } catch {
        return '';
    }
}

/** The operator's panel on a 10" tablet at the machine: the current order
 * with big buttons, the pieces, the stops to justify, the samples to take.
 * Each part follows its module: switched off, it is not shown. Without a
 * network the panel says so and its buttons wait for the connection. */
const OperatorPanelPage = () => {
    const { t } = useTranslation();
    const { user } = useAuthStore();
    const enabled = useOrgModules(user?.org_id);
    const on = (k: string) => !enabled || enabled.has(k);
    const [machine, setMachine] = useState<number | ''>(storedMachine);
    const health = useQueryHealth(['mes-panel']);
    useEffect(() => {
        try {
            if (machine) localStorage.setItem(MACHINE_KEY, String(machine));
        } catch { /* private mode */ }
    }, [machine]);
    return (
        <div className="mx-auto max-w-5xl space-y-4">
            <PageHeader
                title={t('mes.panel.title')}
                icon={MonitorSmartphone}
                description={t('vx.panel.help')}
                actions={<div className="w-full sm:w-80">
                    <Label htmlFor="panel-machine" className="sr-only">{t('mes.machine')}</Label>
                    <MachineSelect id="panel-machine" value={machine} onChange={setMachine} />
                </div>}
            />
            <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate} />
            {!machine ? (
                <EmptyState icon={Factory} title={t('vx.panel.no_machine')} description={t('mes.panel.pick_machine')} className="rounded-xl border" />
            ) : (
                <>
                    {/* What asks the operator something now comes first (each
                        card shows only when it has something), then who is
                        clocked on the machine, then the work, then what is
                        next and the quality reports. */}
                    {on('downtime') && <StopsCard asset={machine} />}
                    {on('quality') && <SamplesCard asset={machine} />}
                    {on('labor') && <LaborPanelCard asset={machine} />}
                    {on('batch') && <BatchPanelCard asset={machine} />}
                    {on('production_orders') && <CurrentOperationCard asset={machine} />}
                    {on('production_orders') && <OrderCard asset={machine} />}
                    {on('quality_nc') && <PanelNcCard asset={machine} />}
                    {on('scheduling') && <MachineQueueCard asset={machine} />}
                </>
            )}
        </div>
    );
};

/** A big touch button: at least 56 px high, the text large. */
const big = 'h-14 min-w-28 px-5 text-lg';

function OrderCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const { data: cur, isLoading, error, refetch } = useQuery({ queryKey: ['mes-panel', 'order', asset], queryFn: () => mesApi.current(asset), refetchInterval: 3_000 });
    const { data: next = [] } = useQuery({
        queryKey: ['mes-panel', 'next', asset],
        queryFn: () => mesApi.orders({ status: 'released,planned', asset_id: asset }),
        enabled: !cur && !isLoading,
    });
    const [custom, setCustom] = useState('');
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-panel'] });
    const act = useMutation({
        mutationFn: ({ id, a }: { id: number; a: OrderAction }) => mesApi.action(id, a),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('mes.orders.action_failed')),
    });
    const qty = useMutation({
        ...untilAnswered,
        mutationFn: ({ order, entry }: { order: number; entry: QuantityEntry }) => mesApi.quantity(order, entry),
        onSuccess: () => { setCustom(''); refresh(); },
        onError: (e) => showApiError(e, t('mes.orders.quantity_failed')),
    });
    const busy = !online || act.isPending || qty.isPending;
    if (isLoading) return <PageSkeleton variant="cards" rows={1} />;
    if (error && !cur) return <ErrorState title={t('vx.panel.order_failed')} error={error} onRetry={() => void refetch()} />;
    if (!cur) {
        return (
            <section className="space-y-3 rounded-xl border bg-card p-4" aria-labelledby="panel-next">
                <h2 id="panel-next" className="text-lg font-semibold">{t('mes.panel.no_order')}</h2>
                {next.length === 0 ? (
                    <EmptyState icon={ClipboardList} title={t('mes.panel.nothing_to_start')} description={t('vx.panel.nothing_hint')} className="py-6" />
                ) : <p className="text-sm text-muted-foreground">{t('vx.panel.pick_order')}</p>}
                <div className="grid gap-3 sm:grid-cols-2">
                    {next.map((o) => (
                        <Button key={o.id} variant="outline" className="h-auto min-h-16 justify-between gap-3 py-4 text-left text-base" disabled={busy}
                            onClick={() => act.mutate({ id: o.id, a: 'start' })}>
                            <span className="min-w-0"><span className="block font-semibold">{o.code}</span><span className="block truncate text-sm text-muted-foreground">{o.item} · {fmtNum(o.quantity)} {o.uom}</span></span>
                            <span className="shrink-0 font-semibold text-primary">{t('mes.action.start')}</span>
                        </Button>
                    ))}
                </div>
            </section>
        );
    }
    const o = cur.order;
    const routed = (o.operations ?? 0) > 0;
    const count = (good: number, scrap: number) => qty.mutate({ order: o.id, entry: quantityEntry(good, scrap, t('mes.panel.title')) });
    return (
        <section className={cn('space-y-4 rounded-xl border-2 bg-card p-4', o.status === 'running' ? 'border-status-good/60' : o.status === 'paused' ? 'border-status-warning/70' : 'border-border')}
            aria-labelledby="panel-order">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0">
                    <h2 id="panel-order" className="flex flex-wrap items-center gap-3 text-2xl font-bold">
                        {o.code} <StatusBadge status={o.status} />
                    </h2>
                    <p className="text-muted-foreground">{o.item} {o.item_description}</p>
                </div>
                {routed ? <p className="max-w-xs text-sm text-muted-foreground">{t('vx.panel.routed_hint')}</p> : <div className="flex flex-wrap gap-2">
                    {allowedActions(o.status).filter((a) => a !== 'close' && a !== 'reopen').map((a) => (
                        <Button key={a} size="lg" className={big} variant={a === 'complete' ? 'default' : 'outline'}
                            disabled={busy} onClick={() => act.mutate({ id: o.id, a })}>{t(`mes.action.${a}`)}</Button>
                    ))}
                </div>}
            </div>
            <div className="space-y-1">
                <div className="flex justify-between text-sm"><span className="text-muted-foreground">{t('mes.orders.progress')}</span><span className="font-semibold tabular-nums">{pct(o.progress)} %</span></div>
                <Progress value={o.progress} />
            </div>
            <div className="grid grid-cols-2 gap-3 xl:grid-cols-4">
                <Figure size="lg" label={t('mes.orders.good')} value={fmtNum(o.good_qty)} unit={`/ ${fmtNum(o.quantity)} ${o.uom}`} tone="good" />
                <Figure size="lg" label={t('mes.orders.scrap')} value={fmtNum(o.scrap_qty)} unit={o.uom} tone={o.scrap_qty ? 'warn' : undefined} />
                <Figure size="lg" label="OEE" value={pct(cur.oee.oee)} unit="%" help={t('vx.oee_formula')} period={t('vx.panel.this_order')} />
                <Figure size="lg" label={t('mes.orders.run_time')} value={formatDuration(cur.active_seconds)} />
            </div>
            {!routed && <div className="space-y-2">
                <p className="text-sm font-medium">{t('vx.panel.count_title')}</p>
                <Unanswered entry={qty} />
                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                    {[1, 10].map((n) => (
                        <Button key={`g${n}`} size="lg" variant="outline" className="h-14 border-status-good/50 text-lg" disabled={busy}
                            onClick={() => count(n, 0)}>+{n} {t('mes.orders.good').toLowerCase()}</Button>
                    ))}
                    {[1, 5].map((n) => (
                        <Button key={`s${n}`} size="lg" variant="outline" className="h-14 border-status-warning/60 text-lg text-status-warning" disabled={busy}
                            onClick={() => count(0, n)}>+{n} {t('mes.orders.scrap').toLowerCase()}</Button>
                    ))}
                </div>
                <form className="flex flex-wrap items-end gap-2" onSubmit={(e) => { e.preventDefault(); if (Number(custom) > 0) count(0, Number(custom)); }}>
                    <div className="grid gap-1">
                        <Label htmlFor="panel-scrap">{t('vx.panel.scrap_qty')}</Label>
                        <Input id="panel-scrap" className="h-14 w-32 text-lg" inputMode="numeric" value={custom} onChange={(e) => setCustom(e.target.value)} />
                    </div>
                    <Button type="submit" size="lg" variant="outline" className={big} disabled={busy || !(Number(custom) > 0)}>{t('vx.panel.record_scrap')}</Button>
                </form>
            </div>}
            {/* The order's own fields: read at the machine, the operators' filled here (a field locked in the order's state shows its lock). */}
            <CustomFieldsCard key={`${o.id}-${o.status}`} entity="production_order" id={o.id} compact title={t('customFields.panel_title')} />
        </section>
    );
}

function StopsCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const online = useOnlineStatus();
    const { data: stops = [], isLoading } = useQuery({
        queryKey: ['mes-panel', 'stops', asset],
        queryFn: () => mesApi.downtime({ asset_id: asset, unjustified: true, limit: 20 }),
        refetchInterval: 5_000,
    });
    const [justifying, setJustifying] = useState<DowntimeEvent | null>(null);
    if (isLoading) return null;
    if (stops.length === 0) {
        return (
            <p className="flex items-center gap-2 px-1 text-sm text-muted-foreground">
                <CheckCircle2 className="text-status-good" size={18} aria-hidden /> {t('vx.panel.no_stops')}
            </p>
        );
    }
    return (
        <section className={cn('space-y-3 rounded-xl border-2 bg-card p-4', stops.length ? 'border-status-warning/70' : 'border-border')} aria-labelledby="panel-stops">
            <h2 id="panel-stops" className="flex items-center gap-2 text-lg font-semibold">
                {stops.length > 0 ? <AlertTriangle className="text-status-warning" size={22} aria-hidden /> : <CheckCircle2 className="text-status-good" size={22} aria-hidden />}
                {stops.length > 0 ? t('mes.panel.stops_to_justify', { count: stops.length }) : t('vx.panel.no_stops')}
            </h2>
            <div className="grid gap-2 sm:grid-cols-2">
                {stops.map((s) => (
                    <Button key={s.id} variant="outline" className="h-auto min-h-16 justify-between py-3 text-left text-base" disabled={!online} onClick={() => setJustifying(s)}>
                        <span>{fmtTime(s.start_at)}<span className="block text-sm text-muted-foreground">{formatDuration(s.seconds)} {!s.end_at && `· ${t('mes.downtime.ongoing')}`}</span></span>
                        <span className="font-semibold text-primary">{t('mes.downtime.justify')}</span>
                    </Button>
                ))}
            </div>
            <JustifyDialog event={justifying} onClose={() => setJustifying(null)} />
        </section>
    );
}

function SamplesCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: due = [] } = useQuery({ queryKey: ['mes-panel', 'due', asset], queryFn: () => mesApi.due(asset), refetchInterval: 30_000 });
    if (due.length === 0) return null;
    return (
        <section className="space-y-3 rounded-xl border-2 border-status-info/50 bg-card p-4" aria-labelledby="panel-samples">
            <h2 id="panel-samples" className="text-lg font-semibold">{t('mes.panel.samples_due', { count: due.length })}</h2>
            <div className="grid gap-4 md:grid-cols-2">
                {due.map((c) => (
                    <div key={c.id} className="space-y-2 rounded-lg bg-muted/40 p-3">
                        <div className="font-medium">{c.name} <span className="text-sm text-muted-foreground">{c.unit} · LSL {c.lsl ?? '—'} · USL {c.usl ?? '—'}</span></div>
                        <SampleForm c={c} onDone={() => qc.invalidateQueries({ queryKey: ['mes-panel', 'due', asset] })} />
                    </div>
                ))}
            </div>
        </section>
    );
}

export default OperatorPanelPage;
