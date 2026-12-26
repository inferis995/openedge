import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { ChevronRight, ClipboardList, Factory } from '@/components/icons';

import { mesApi, type DowntimeEvent, type OrderAction, type OrderStatus } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useQuantityEntry } from '@/hooks/useQuantityEntry';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import { showApiError } from '@/lib/api-error-handler';
import { allowedActions, formatDuration } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { MachineSelect, Progress, StatusBadge, Unanswered } from '@/components/mes/common';
import { fmtNum, fmtWhen, MAIN_ACTION, pct, useMachines } from '@/lib/mesFormat';
import { JustifyDialog } from '@/components/mes/JustifyDialog';
import { SampleForm } from '@/components/mes/SampleForm';
import { ReasonDialog, type ReasonAsk } from '@/components/mes/ReasonDialog';
import { RecordStopDialog } from '@/components/mes/StopDialogs';
import { ScanInput } from '@/components/scan/ScanInput';
import { useProductionAccess } from '@/hooks/useProductionAccess';
import { StartList } from '@/components/mes/StartList';
import { BIG, CountButtons, PanelFigure, PieceCount, WorkPanel } from '@/components/mes/WorkPanel';
import { Tolerance } from '@/components/mes/Tolerance';
import { PageHeader } from '@/components/ui/page-header';
import { CurrentOperationCard } from '@/components/mes/CurrentOperationCard';
import { BatchPanelCard } from '@/components/batch/BatchPanelCard';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ConnectionBanner, InfoTip } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { livePoll } from '@/lib/livePoll';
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

/** The operator's panel on a 10" tablet at the machine: the stops to
 * justify, the current order with its state and its pieces in letters that
 * read from two metres and big buttons, the samples to take. Each part
 * follows its module: switched off, it is not shown. Without a network the
 * panel says so and its buttons wait for the connection. */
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
        <div className="mx-auto max-w-7xl space-y-4">
            <PageHeader
                title={t('mes.panel.title')}
                description={machine ? undefined : t('vx.panel.help')}
                actions={<div className="w-full sm:w-80">
                    <Label htmlFor="panel-machine" className="sr-only">{t('mes.machine')}</Label>
                    <MachineSelect id="panel-machine" className="h-12 text-lg font-medium max-sm:h-12 max-sm:text-lg" value={machine} onChange={setMachine} />
                </div>}
            />
            <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate} />
            {!machine ? <MachinePicker onPick={setMachine} /> : (
                <>
                    {on('downtime') && <StopsCard asset={machine} />}
                    {/* The work on the left; next to it, where there is room,
                        what is due and what comes next. On a narrower screen
                        what is due stays above the work. */}
                    <div className="flex flex-col gap-4 xl:flex-row xl:items-start">
                        <div className="min-w-0 flex-1 space-y-4">
                            {on('batch') && <BatchPanelCard asset={machine} />}
                            {on('production_orders') && <CurrentOperationCard asset={machine} />}
                            {on('production_orders') && <OrderCard asset={machine} />}
                            {on('labor') && <LaborPanelCard asset={machine} />}
                            {on('quality_nc') && <PanelNcCard asset={machine} />}
                        </div>
                        <div className="empty:hidden max-xl:contents xl:w-96 xl:shrink-0 xl:space-y-4">
                            {on('quality') && <SamplesCard asset={machine} />}
                            {on('scheduling') && <MachineQueueCard asset={machine} />}
                        </div>
                    </div>
                </>
            )}
        </div>
    );
};

/** Which machine this tablet stands at, asked once: a row to press for each. */
function MachinePicker({ onPick }: { onPick: (id: number) => void }) {
    const { t } = useTranslation();
    const { data: machines = [], isLoading } = useMachines();
    if (isLoading) return <PageSkeleton rows={4} />;
    if (machines.length === 0) {
        return <EmptyState icon={Factory} title={t('vx.panel.no_machine')} description={t('mes.panel.pick_machine')} className="rounded-lg border bg-card" />;
    }
    return (
        <section aria-labelledby="panel-pick" className="overflow-hidden rounded-lg border bg-card">
            <h2 id="panel-pick" className="px-4 py-4 text-xl font-semibold sm:px-5">{t('mes.panel.pick_machine')}</h2>
            <ul className="divide-y border-t">
                {machines.map((m) => (
                    <li key={m.id}>
                        <button type="button" onClick={() => onPick(m.id)}
                            className="flex min-h-16 w-full items-center gap-4 px-4 py-3 text-left hover:bg-accent focus-visible:-outline-offset-2 sm:px-5">
                            <span className="min-w-0 flex-1">
                                <span className="block truncate text-xl font-semibold">{m.name}</span>
                                {m.line && <span className="block truncate text-base text-muted-foreground">{m.line}</span>}
                            </span>
                            <ChevronRight size={20} className="shrink-0 text-muted-foreground" aria-hidden />
                        </button>
                    </li>
                ))}
            </ul>
        </section>
    );
}

const ORDER_TONE: Partial<Record<OrderStatus, StatusTone>> = { running: 'good', paused: 'warning' };

function OrderCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const { data: cur, isLoading, error, refetch } = useQuery({ queryKey: ['mes-panel', 'order', asset], queryFn: () => mesApi.current(asset), refetchInterval: livePoll(3_000) });
    const { data: next = [] } = useQuery({
        queryKey: ['mes-panel', 'next', asset],
        queryFn: () => mesApi.orders({ status: 'released,planned', asset_id: asset }),
        enabled: !cur && !isLoading,
    });
    const [ask, setAsk] = useState<ReasonAsk | null>(null);
    const { operate } = useProductionAccess();
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-panel'] });
    const act = useMutation({
        mutationFn: ({ id, a, reason }: { id: number; a: OrderAction; reason?: string }) => mesApi.action(id, a, reason),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('mes.orders.action_failed')),
    });
    const pieces = useQuantityEntry(cur?.order.id, () => void refresh());
    const busy = !online || !operate || act.isPending || pieces.busy;
    if (isLoading) return <PageSkeleton variant="cards" rows={1} />;
    if (error && !cur) return <ErrorState title={t('vx.panel.order_failed')} error={error} onRetry={() => void refetch()} />;
    if (!cur) {
        return (
            <StartList id="panel-next" title={t('mes.panel.no_order')} start={t('mes.action.start')} disabled={busy}
                items={next.map((o) => ({
                    id: o.id, name: o.code, detail: o.item, quantity: `${fmtNum(o.quantity)} ${o.uom}`,
                    onStart: () => act.mutate({ id: o.id, a: 'start' }),
                }))}>
                {next.length === 0
                    ? <EmptyState icon={ClipboardList} title={t('mes.panel.nothing_to_start')} description={t('vx.panel.nothing_hint')} className="border-t" />
                    : <div className="-mt-2 space-y-3 px-4 pb-4 sm:px-5">
                        <p className="text-base text-muted-foreground">{t('prod.panel.pick_or_read')}</p>
                        <ScanInput autoFocus={false} disabled={busy} placeholder={t('prod.panel.read')} onCode={(code) => {
                            const o = next.find((x) => x.code.toLowerCase() === code.toLowerCase());
                            if (o) act.mutate({ id: o.id, a: 'start' });
                            else toast.error(t('prod.panel.not_here', { code }));
                        }} />
                    </div>}
            </StartList>
        );
    }
    const o = cur.order;
    // The order's own fields: read at the machine, the operators' filled here (a field locked in the order's state shows its lock).
    const fields = <CustomFieldsCard key={`${o.id}-${o.status}`} entity="production_order" id={o.id} compact title={t('customFields.panel_title')} />;
    // With a routing the work is the operation above: here its order, in short.
    if ((o.operations ?? 0) > 0) {
        return (
            <>
                <section className="space-y-3 rounded-lg border bg-card p-4" aria-labelledby="panel-order">
                    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
                        <h2 id="panel-order" className="text-lg font-semibold">{o.code}{o.item && `, ${o.item}`}</h2>
                        <StatusBadge status={o.status} />
                    </div>
                    <Progress value={o.progress} label={t('mes.orders.progress')} />
                    <div className="flex flex-wrap gap-x-10 gap-y-3">
                        <PanelFigure label={t('mes.orders.good')} value={fmtNum(o.good_qty)} unit={`${t('vx.panel.of', { total: fmtNum(o.quantity) })} ${o.uom}`} />
                        <PanelFigure label={t('mes.orders.scrap')} value={fmtNum(o.scrap_qty)} unit={o.uom} />
                        <PanelFigure label={<>OEE<InfoTip>{t('vx.oee_formula')}</InfoTip></>} value={pct(cur.oee.oee)} unit="%" />
                        <PanelFigure label={t('mes.orders.run_time')} value={formatDuration(cur.active_seconds)} />
                    </div>
                    <p className="text-sm text-muted-foreground">{t('vx.panel.routed_hint')}</p>
                </section>
                {fields}
            </>
        );
    }
    return (
        <>
            <WorkPanel id="panel-order" tone={ORDER_TONE[o.status] ?? 'neutral'} state={t(`mes.status.${o.status}`)}
                title={o.item || o.code} subtitle={[o.item && o.code, o.item_description].filter(Boolean).join(', ')}
                actions={<div className="flex gap-3 max-sm:grid max-sm:w-full max-sm:auto-cols-fr max-sm:grid-flow-col">
                    {allowedActions(o.status).filter((a) => a !== 'close' && a !== 'reopen' && a !== 'release').map((a) => (
                        <Button key={a} className={BIG} variant={a === MAIN_ACTION[o.status] ? 'default' : 'outline'}
                            disabled={busy} onClick={() => (a === 'pause'
                                ? setAsk({ title: t('prod.order.pause'), confirm: t('mes.action.pause'), onConfirm: (reason) => act.mutate({ id: o.id, a, reason }) })
                                : act.mutate({ id: o.id, a }))}>{t(`mes.action.${a}`)}</Button>
                    ))}
                </div>}>
                <PieceCount good={o.good_qty} quantity={o.quantity} uom={o.uom} progress={o.progress}>
                    <PanelFigure label={t('mes.orders.scrap')} value={fmtNum(o.scrap_qty)} unit={o.uom} />
                    <PanelFigure label={<>OEE<InfoTip>{t('vx.oee_formula')}</InfoTip></>} value={pct(cur.oee.oee)} unit="%" />
                    <PanelFigure label={t('mes.orders.run_time')} value={formatDuration(cur.active_seconds)} />
                </PieceCount>
                <div className="space-y-3 px-4 py-4 sm:px-5">
                    <h3 className="text-base font-semibold">{t('vx.panel.count_title')}</h3>
                    <Unanswered entry={pieces.waiting} />
                    <CountButtons good={[1, 10]} scrap={[1, 5]} disabled={busy} title={[o.code, o.item].filter(Boolean).join(', ')} uom={o.uom}
                        onCount={(good, scrap, details) => pieces.enter(good, scrap, t('mes.panel.title'), undefined, details)} />
                </div>
            </WorkPanel>
            <ReasonDialog ask={ask} large onClose={() => setAsk(null)} />
            {fields}
        </>
    );
}

/** How many stops are in sight before "show all": more would push the work off the screen. */
const STOPS_SHOWN = 2;

function StopsCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const online = useOnlineStatus();
    const { data: stops = [], isLoading } = useQuery({
        queryKey: ['mes-panel', 'stops', asset],
        queryFn: () => mesApi.downtime({ asset_id: asset, unjustified: true, limit: 20 }),
        refetchInterval: 5_000,
    });
    const [justifying, setJustifying] = useState<DowntimeEvent | null>(null);
    const [all, setAll] = useState(false);
    const [reporting, setReporting] = useState(false);
    const { operate } = useProductionAccess('downtime');
    if (isLoading) return null;
    const report = operate && <Button variant="outline" size="lg" className="px-3" disabled={!online} onClick={() => setReporting(true)}>{t('prod.stop.record')}</Button>;
    const dialog = <RecordStopDialog open={reporting} machine={asset} onClose={() => setReporting(false)} />;
    if (stops.length === 0) {
        return <div className="flex flex-wrap items-center justify-between gap-3"><ToneBadge tone="good" className="text-sm">{t('vx.panel.no_stops')}</ToneBadge>{report}{dialog}</div>;
    }
    return (
        <section className="overflow-hidden rounded-lg border border-l-8 border-l-signal-warning bg-card" aria-labelledby="panel-stops">
            <div className="flex min-h-14 items-center justify-between gap-2 py-2 pl-4 pr-2">
                <h2 id="panel-stops" className="text-xl font-semibold">{t('mes.panel.stops_to_justify', { count: stops.length })}</h2>
                <div className="flex flex-wrap justify-end gap-2">{report}{stops.length > STOPS_SHOWN && (
                    <Button variant="ghost" size="lg" className="px-3" aria-expanded={all} onClick={() => setAll(!all)}>{all ? t('vx.panel.fewer_stops') : t('vx.panel.all_stops')}</Button>
                )}</div>
            </div>
            <ul className="divide-y border-t">
                {(all ? stops : stops.slice(0, STOPS_SHOWN)).map((s) => (
                    <li key={s.id}>
                        <button type="button" disabled={!online || !operate} onClick={() => setJustifying(s)}
                            className="flex min-h-14 w-full flex-wrap items-center gap-x-6 px-4 py-2 text-left text-lg hover:bg-accent focus-visible:-outline-offset-2 disabled:opacity-50">
                            <span className="font-medium">{fmtWhen(s.start_at)}</span>
                            <span className="text-muted-foreground">{formatDuration(s.seconds)}</span>
                            {!s.end_at && <ToneBadge tone="critical" className="text-sm">{t('mes.downtime.ongoing')}</ToneBadge>}
                            <span className="ml-auto inline-flex items-center gap-1 font-semibold text-primary">{t('mes.downtime.justify')}<ChevronRight size={20} aria-hidden /></span>
                        </button>
                    </li>
                ))}
            </ul>
            <JustifyDialog event={justifying} onClose={() => setJustifying(null)} />
            {dialog}
        </section>
    );
}

function SamplesCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: due = [] } = useQuery({ queryKey: ['mes-panel', 'due', asset], queryFn: () => mesApi.due(asset), refetchInterval: 30_000 });
    if (due.length === 0) return null;
    return (
        <section className="overflow-hidden rounded-lg border border-l-8 border-l-signal-info bg-card max-xl:order-first" aria-labelledby="panel-samples">
            <h2 id="panel-samples" className="px-4 py-3 text-lg font-semibold">{t('mes.panel.samples_due', { count: due.length })}</h2>
            <div className="divide-y border-t">
                {due.map((c) => (
                    <div key={c.id} className="space-y-3 px-4 py-4">
                        <div>
                            <h3 className="text-base font-medium">{c.name}</h3>
                            <p className="text-sm text-muted-foreground"><Tolerance c={c} /></p>
                        </div>
                        <SampleForm c={c} onDone={() => qc.invalidateQueries({ queryKey: ['mes-panel', 'due', asset] })} />
                    </div>
                ))}
            </div>
        </section>
    );
}

export default OperatorPanelPage;
