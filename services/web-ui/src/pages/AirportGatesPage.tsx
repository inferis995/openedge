import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Power, PowerOff, RotateCcw } from 'lucide-react';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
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
                    <Badge variant={gate.hvac_state === 'on' ? 'default' : 'secondary'}>{t('bld.air.hvac')}: {gate.hvac_state || '—'}</Badge>
                    {gate.mode !== 'auto' && <Badge variant="destructive">{t('bld.air.override', { mode: gate.mode })}</Badge>}
                    <span className="ml-auto flex gap-1">
                        <Button size="sm" variant="outline" onClick={() => mode.mutate('on')} title={t('bld.air.on_1h')}><Power className="h-4 w-4" /></Button>
                        <Button size="sm" variant="outline" onClick={() => mode.mutate('off')} title={t('bld.air.off_1h')}><PowerOff className="h-4 w-4" /></Button>
                        <Button size="sm" variant="outline" onClick={() => mode.mutate('auto')} title={t('bld.air.auto')}><RotateCcw className="h-4 w-4" /></Button>
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent>
                <div className="relative h-14 rounded border bg-muted/30 overflow-hidden" aria-label={t('bld.air.timeline')}>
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
                    <div className="absolute top-0 bottom-0 border-l-2 border-status-critical" style={{ left: `${nowLeft}%` }} />
                </div>
                <div className="flex gap-4 text-xs text-muted-foreground mt-1">
                    <span><span className="inline-block w-3 h-2 bg-status-info/40 border border-status-info mr-1" />{t('bld.air.window')}</span>
                    <span><span className="inline-block w-3 h-2 bg-status-good mr-1" />{t('bld.air.ran')}</span>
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
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.air.gates_title')}
                description={t('bld.air.gates_hint')}
            />
            {(gates.data ?? []).map(g => <GateTimeline key={g.id} gate={g} />)}
            {gates.data?.length === 0 && <p className="text-sm text-muted-foreground">{t('bld.air.no_gates')}</p>}
        </div>
    );
}
