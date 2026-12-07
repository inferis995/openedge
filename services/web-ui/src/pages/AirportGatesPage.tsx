import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { DoorOpen, Power, PowerOff, RotateCcw } from 'lucide-react';
import { toast } from 'sonner';
import { StatusBadge } from '@/components/ui/status-badge';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { airportApi, type Gate } from '@/api/buildings';

import { apiError, runSegments, windowSegments } from '@/lib/buildings';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';

// The gates' HVAC on a timeline from 6 hours ago to 18 hours ahead: the
// windows the flights call for (pre-conditioning lead to the lag after the
// departure), what the HVAC was told and when, the manual override.

const BEFORE = 6 * 3600_000;
const AFTER = 18 * 3600_000;

function GateTimeline({ gate }: { gate: Gate }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    // The moment the timeline is drawn for: the page refetches the plan,
    // the axis stays put.
    const [now] = useState(() => Date.now());
    const from = now - BEFORE;
    const to = now + AFTER;
    const plan = useQuery({
        queryKey: ['airport-plan', gate.id],
        queryFn: () => airportApi.plan(gate.id, new Date(from).toISOString(), new Date(to).toISOString()),
        refetchInterval: 30_000,
    });
    const mode = useMutation({
        mutationFn: (m: 'auto' | 'on' | 'off') => airportApi.setMode(gate.id, m, m === 'auto' ? undefined : new Date(Date.now() + 3600_000).toISOString()),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['airport-gates'] });
            qc.invalidateQueries({ queryKey: ['airport-plan', gate.id] });
        },
        onError: e => toast.error(apiError(e)),
    });
    const windows = windowSegments(plan.data?.windows ?? [], from, to);
    const runs = runSegments(plan.data?.actions ?? [], from, to, now);
    const nowLeft = (100 * BEFORE) / (BEFORE + AFTER);
    const hours = Array.from({ length: 25 }, (_, i) => from + i * 3600_000);
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {gate.code} {gate.name && <span className="text-sm font-normal text-muted-foreground">{gate.name}</span>}
                    <StatusBadge tone={gate.hvac_state === 'on' ? 'good' : 'neutral'}>{t('bld.air.hvac')}: {gate.hvac_state === 'on' ? t('vx.airport.on') : gate.hvac_state === 'off' ? t('vx.airport.off') : '—'}</StatusBadge>
                    {gate.mode !== 'auto' && <StatusBadge tone="warning" pulse>{t('bld.air.override', { mode: gate.mode })}</StatusBadge>}
                    <span className="ml-auto flex gap-1">
                        <Button size="sm" variant={gate.mode === 'on' ? 'default' : 'outline'} className="gap-1" onClick={() => mode.mutate('on')} title={t('bld.air.on_1h')}><Power className="h-4 w-4" />{t('vx.airport.force_on')}</Button>
                        <Button size="sm" variant={gate.mode === 'off' ? 'default' : 'outline'} className="gap-1" onClick={() => mode.mutate('off')} title={t('bld.air.off_1h')}><PowerOff className="h-4 w-4" />{t('vx.airport.force_off')}</Button>
                        <Button size="sm" variant={gate.mode === 'auto' ? 'default' : 'outline'} className="gap-1" onClick={() => mode.mutate('auto')} title={t('bld.air.auto')}><RotateCcw className="h-4 w-4" />{t('vx.airport.auto')}</Button>
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent>
                <div className="relative h-14 overflow-hidden rounded border bg-muted/30" role="img" aria-label={t('bld.air.timeline')}>
                    {hours.map((h, i) => (
                        <div key={h} className="absolute top-0 bottom-0 border-l border-border/50" style={{ left: `${(100 * i) / 24}%` }}>
                            {i % 3 === 0 && <span className="text-[9px] text-muted-foreground pl-0.5">{new Date(h).toLocaleTimeString(i18n.language, { hour: '2-digit' })}</span>}
                        </div>
                    ))}
                    {windows.map((s, i) => (
                        <div key={`w${i}`} className="absolute top-3 h-4 rounded bg-status-info/40 border border-status-info" style={{ left: `${s.left}%`, width: `${s.width}%` }} title={t('bld.air.window')} />
                    ))}
                    {runs.map((s, i) => (
                        <div key={`r${i}`} className="absolute top-8 h-3 rounded bg-status-good" style={{ left: `${s.left}%`, width: `${s.width}%` }} title={t('bld.air.ran')} />
                    ))}
                    <div className="absolute top-0 bottom-0 border-l-2 border-status-critical" style={{ left: `${nowLeft}%` }} title={t('vx.airport.now_line')} />
                </div>
                <div className="flex gap-4 text-xs text-muted-foreground mt-1">
                    <span><span className="inline-block w-3 h-2 bg-status-info/40 border border-status-info mr-1" />{t('bld.air.window')}</span>
                    <span><span className="inline-block w-3 h-2 bg-status-good mr-1" />{t('bld.air.ran')}</span>
                    <span><span className="mr-1 inline-block h-2 w-0.5 bg-status-critical" />{t('vx.airport.now_line')}</span>
                    {plan.data?.next && <span>{t('bld.air.next', { at: new Date(plan.data.next.start).toLocaleTimeString(i18n.language) })}</span>}
                    <span>{t('bld.air.flights_n', { n: plan.data?.flights.length ?? 0 })}</span>
                </div>
            </CardContent>
        </Card>
    );
}

export default function AirportGatesPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const gates = useQuery({ queryKey: ['airport-gates', selectedOrgId], queryFn: airportApi.gates, enabled: !!selectedOrgId, refetchInterval: 15_000 });
    const list = gates.data ?? [];
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.air.gates_title')}
                icon={DoorOpen}
                description={t('bld.air.gates_hint')}
                breadcrumbs={[{ label: t('bld.air.title'), to: '/airport' }, { label: t('bld.air.gates_title') }]}
            />
            <QueryState isLoading={gates.isLoading} error={gates.error} onRetry={() => void gates.refetch()} skeleton="cards">
                {list.length === 0 ? <EmptyState icon={DoorOpen} title={t('bld.air.no_gates')} description={t('vx.airport.no_gates_hint')} /> : (
                    <>
                        <KpiGrid className="xl:grid-cols-4">
                            <KpiTile label={t('vx.airport.gates_n')} value={String(list.length)} />
                            <KpiTile label={t('vx.airport.hvac_on')} value={String(list.filter(g => g.hvac_state === 'on').length)} tone="good" period={t('vx.now')} />
                            <KpiTile label={t('vx.airport.overrides')} value={String(list.filter(g => g.mode !== 'auto').length)} tone={list.some(g => g.mode !== 'auto') ? 'warning' : undefined} help={t('vx.airport.overrides_help')} />
                        </KpiGrid>
                        {list.map(g => <GateTimeline key={g.id} gate={g} />)}
                    </>
                )}
            </QueryState>
        </div>
    );
}
