import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { MonitorSmartphone, AlertTriangle } from 'lucide-react';

import { mesApi, type DowntimeEvent, type OrderAction } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { showApiError } from '@/lib/api-error-handler';
import { allowedActions, formatDuration } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Figure, MachineSelect, Progress, StatusBadge } from '@/components/mes/common';
import { fmtNum, fmtTime, pct } from '@/lib/mesFormat';
import { JustifyDialog } from '@/components/mes/JustifyDialog';
import { SampleForm } from '@/components/mes/SampleForm';
import { PageHeader } from '@/components/ui/page-header';
import { CurrentOperationCard } from '@/components/mes/CurrentOperationCard';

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
 * Each part follows its module: switched off, it is not shown. */
const OperatorPanelPage = () => {
    const { t } = useTranslation();
    const { user } = useAuthStore();
    const enabled = useOrgModules(user?.org_id);
    const on = (k: string) => !enabled || enabled.has(k);
    const [machine, setMachine] = useState<number | ''>(storedMachine);
    useEffect(() => {
        try {
            if (machine) localStorage.setItem(MACHINE_KEY, String(machine));
        } catch { /* private mode */ }
    }, [machine]);
    return (
        <div className="mx-auto max-w-5xl space-y-5">
            <PageHeader
                title={t('mes.panel.title')}
                icon={MonitorSmartphone}
                actions={<>
                <div className="sm:w-80"><MachineSelect value={machine} onChange={setMachine} /></div>
                </>}
            />
            {!machine ? <p className="text-lg text-muted-foreground">{t('mes.panel.pick_machine')}</p> : (
                <>
                    {on('production_orders') && <CurrentOperationCard asset={machine} />}
                    {on('production_orders') && <OrderCard asset={machine} />}
                    {on('downtime') && <StopsCard asset={machine} />}
                    {on('quality') && <SamplesCard asset={machine} />}
                </>
            )}
        </div>
    );
};

function OrderCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: cur } = useQuery({ queryKey: ['mes-panel', 'order', asset], queryFn: () => mesApi.current(asset), refetchInterval: 3_000 });
    const { data: next = [] } = useQuery({
        queryKey: ['mes-panel', 'next', asset],
        queryFn: () => mesApi.orders({ status: 'released,planned', asset_id: asset }),
        enabled: !cur,
    });
    const [custom, setCustom] = useState('');
    const refresh = () => qc.invalidateQueries({ queryKey: ['mes-panel'] });
    const act = useMutation({
        mutationFn: ({ id, a }: { id: number; a: OrderAction }) => mesApi.action(id, a),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('mes.orders.action_failed')),
    });
    const qty = useMutation({
        mutationFn: ({ good, scrap }: { good: number; scrap: number }) => mesApi.quantity(cur!.order.id, good, scrap, t('mes.panel.title')),
        onSuccess: () => { setCustom(''); refresh(); },
        onError: (e) => showApiError(e, t('mes.orders.quantity_failed')),
    });
    if (!cur) {
        return (
            <section className="space-y-3 rounded-xl border p-4">
                <h3 className="text-lg font-semibold">{t('mes.panel.no_order')}</h3>
                {next.length === 0 && <p className="text-muted-foreground">{t('mes.panel.nothing_to_start')}</p>}
                <div className="grid gap-3 sm:grid-cols-2">
                    {next.map((o) => (
                        <Button key={o.id} variant="outline" className="h-auto justify-between gap-3 py-4 text-left text-base"
                            onClick={() => act.mutate({ id: o.id, a: 'start' })}>
                            <span><span className="block font-semibold">{o.code}</span><span className="text-sm text-muted-foreground">{o.item} · {fmtNum(o.quantity)} {o.uom}</span></span>
                            <span className="text-primary">{t('mes.action.start')}</span>
                        </Button>
                    ))}
                </div>
            </section>
        );
    }
    const o = cur.order;
    return (
        <section className="space-y-4 rounded-xl border p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                    <div className="flex items-center gap-3 text-2xl font-bold">{o.code} <StatusBadge status={o.status} /></div>
                    <div className="text-muted-foreground">{o.item} {o.item_description}</div>
                </div>
                <div className="flex flex-wrap gap-2">
                    {allowedActions(o.status).filter((a) => a !== 'close' && a !== 'reopen').map((a) => (
                        <Button key={a} size="lg" className="h-14 min-w-32 text-lg" variant={a === 'complete' ? 'default' : 'outline'}
                            disabled={act.isPending} onClick={() => act.mutate({ id: o.id, a })}>{t(`mes.action.${a}`)}</Button>
                    ))}
                </div>
            </div>
            <Progress value={o.progress} />
            <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
                <Figure label={t('mes.orders.good')} value={fmtNum(o.good_qty)} unit={`/ ${fmtNum(o.quantity)} ${o.uom}`} tone="good" />
                <Figure label={t('mes.orders.scrap')} value={fmtNum(o.scrap_qty)} tone={o.scrap_qty ? 'warn' : undefined} />
                <Figure label="OEE" value={pct(cur.oee.oee)} unit="%" />
                <Figure label={t('mes.orders.run_time')} value={formatDuration(cur.active_seconds)} />
            </div>
            <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm text-muted-foreground">{t('mes.panel.add')}</span>
                {[1, 10].map((n) => (
                    <Button key={`g${n}`} size="lg" variant="outline" className="h-12 text-base" onClick={() => qty.mutate({ good: n, scrap: 0 })}>+{n} {t('mes.orders.good').toLowerCase()}</Button>
                ))}
                {[1, 5].map((n) => (
                    <Button key={`s${n}`} size="lg" variant="outline" className="h-12 text-base text-amber-700" onClick={() => qty.mutate({ good: 0, scrap: n })}>+{n} {t('mes.orders.scrap').toLowerCase()}</Button>
                ))}
                <Input className="h-12 w-24 text-lg" inputMode="numeric" value={custom} onChange={(e) => setCustom(e.target.value)} />
                <Button size="lg" variant="outline" className="h-12" disabled={!Number(custom)} onClick={() => qty.mutate({ good: 0, scrap: Number(custom) })}>{t('mes.panel.scrap_n')}</Button>
            </div>
        </section>
    );
}

function StopsCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const { data: stops = [] } = useQuery({
        queryKey: ['mes-panel', 'stops', asset],
        queryFn: () => mesApi.downtime({ asset_id: asset, unjustified: true, limit: 20 }),
        refetchInterval: 5_000,
    });
    const [justifying, setJustifying] = useState<DowntimeEvent | null>(null);
    return (
        <section className="space-y-3 rounded-xl border p-4">
            <h3 className="flex items-center gap-2 text-lg font-semibold">
                {stops.length > 0 && <AlertTriangle className="text-amber-500" size={20} />} {t('mes.panel.stops_to_justify', { count: stops.length })}
            </h3>
            <div className="grid gap-2 sm:grid-cols-2">
                {stops.map((s) => (
                    <Button key={s.id} variant="outline" className="h-auto justify-between py-4 text-left text-base" onClick={() => setJustifying(s)}>
                        <span>{fmtTime(s.start_at)}<span className="block text-sm text-muted-foreground">{formatDuration(s.seconds)} {!s.end_at && `· ${t('mes.downtime.ongoing')}`}</span></span>
                        <span className="text-primary">{t('mes.downtime.justify')}</span>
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
        <section className="space-y-3 rounded-xl border p-4">
            <h3 className="text-lg font-semibold">{t('mes.panel.samples_due', { count: due.length })}</h3>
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
