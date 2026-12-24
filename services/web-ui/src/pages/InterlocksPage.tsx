import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { History, Pencil, Plus, RotateCcw, ShieldCheck, ShieldOff, Trash2 } from '@/components/icons';

import {
    Condition, CondState, formatDuration, InterlockRequest, InterlockView, interlocksApi, parseDuration,
} from '@/api/sequences';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useCan } from '@/components/batch/useCan';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { TagSelect } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { NotSafetyBanner } from '@/components/sequences/common';
import { formatTime, SEVERITIES, useTagNames } from '@/lib/sequences';
import type { StatusTone } from '@/lib/status';

function condTone(c: CondState): StatusTone {
    if (c.value === null || c.value === undefined) return 'warning';
    if (c.kind === 'permissive') return c.value ? 'good' : 'critical';
    return c.value ? 'critical' : 'good';
}

function CondChip({ c }: { c: CondState }) {
    const { t } = useTranslation();
    const word = c.value === null || c.value === undefined ? t('sequences.interlocks.cond_unknown')
        : c.value ? t('sequences.interlocks.cond_true') : t('sequences.interlocks.cond_false');
    return (
        <span title={c.error || undefined}>
            <StatusBadge tone={condTone(c)}>{c.name}: {word}</StatusBadge>
        </span>
    );
}

interface Draft {
    name: string;
    description: string;
    target_tag_id: number | '';
    safe_value: number;
    latching: boolean;
    trip_on_bad_quality: boolean;
    severity: string;
    max_bypass_hours: number;
    enabled: boolean;
    permissives: Condition[];
    trips: (Condition & { delayText: string })[];
}

const emptyDraft: Draft = {
    name: '', description: '', target_tag_id: '', safe_value: 0, latching: true, trip_on_bad_quality: false, severity: 'critical',
    max_bypass_hours: 8, enabled: true, permissives: [], trips: [],
};

function toDraft(v: InterlockView): Draft {
    return {
        name: v.name, description: v.description ?? '', target_tag_id: v.target_tag_id, safe_value: v.safe_value, latching: v.latching,
        trip_on_bad_quality: v.trip_on_bad_quality, severity: v.severity, max_bypass_hours: Math.round(v.max_bypass_ms / 3_600_000) || 8,
        enabled: v.enabled, permissives: v.permissives.map((c) => ({ ...c })),
        trips: v.trips.map((c) => ({ ...c, delayText: formatDuration(c.delay_ms) })),
    };
}

function ConditionsEditor({ list, onChange, withDelay, addLabel }: {
    list: (Condition & { delayText?: string })[];
    onChange: (l: (Condition & { delayText?: string })[]) => void;
    withDelay: boolean;
    addLabel: string;
}) {
    const { t } = useTranslation();
    const set = (i: number, patch: Partial<Condition & { delayText: string }>) => onChange(list.map((c, j) => (j === i ? { ...c, ...patch } : c)));
    return (
        <div className="grid gap-2">
            {list.map((c, i) => (
                <div key={i} className="grid gap-2 rounded-md border p-2 sm:grid-cols-[1fr_2fr_auto_auto]">
                    <Input placeholder={t('sequences.common.name')} value={c.name} onChange={(e) => set(i, { name: e.target.value })} />
                    <Input className="font-mono" placeholder="t12 == 1" value={c.expression} onChange={(e) => set(i, { expression: e.target.value })} />
                    {withDelay ? (
                        <Input className="w-24" placeholder={t('sequences.interlocks.delay')} value={c.delayText ?? ''}
                            onChange={(e) => set(i, { delayText: e.target.value })} />
                    ) : <span />}
                    <Button type="button" variant="ghost" size="icon" aria-label={t('sequences.common.remove')}
                        onClick={() => onChange(list.filter((_, j) => j !== i))}>
                        <Trash2 size={16} />
                    </Button>
                </div>
            ))}
            <div>
                <Button type="button" variant="outline" size="sm"
                    onClick={() => onChange([...list, { name: '', expression: '', ...(withDelay ? { delayText: '0' } : {}) }])}>{addLabel}</Button>
            </div>
        </div>
    );
}

const InterlocksPage = () => {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const canOperate = useCan('can_write_tags');
    const tagName = useTagNames();
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['interlocks'], queryFn: interlocksApi.list, refetchInterval: 2000 });

    const [editing, setEditing] = useState<InterlockView | null>(null);
    const [open, setOpen] = useState(false);
    const [draft, setDraft] = useState<Draft>(emptyDraft);
    const [bypassFor, setBypassFor] = useState<InterlockView | null>(null);
    const [bypassMinutes, setBypassMinutes] = useState(60);
    const [bypassReason, setBypassReason] = useState('');
    const [logFor, setLogFor] = useState<InterlockView | null>(null);
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => ({ ...d, [k]: v }));
    const invalidate = () => qc.invalidateQueries({ queryKey: ['interlocks'] });

    const { data: events = [] } = useQuery({
        queryKey: ['interlock-events', logFor?.id], queryFn: () => interlocksApi.events(logFor?.id ?? 0), enabled: !!logFor, refetchInterval: 5000,
    });

    const save = useMutation({
        mutationFn: async () => {
            const trips: Condition[] = [];
            for (const c of draft.trips) {
                const ms = parseDuration(c.delayText);
                if (ms === null) throw new Error(`${c.name}: ${t('sequences.seq.duration_hint')}`);
                trips.push({ name: c.name, expression: c.expression, delay_ms: ms });
            }
            const body: InterlockRequest = {
                name: draft.name, description: draft.description, target_tag_id: Number(draft.target_tag_id), safe_value: draft.safe_value,
                latching: draft.latching, trip_on_bad_quality: draft.trip_on_bad_quality, severity: draft.severity,
                max_bypass_ms: draft.max_bypass_hours * 3_600_000, enabled: draft.enabled, permissives: draft.permissives, trips,
            };
            return editing ? interlocksApi.update(editing.id, body) : interlocksApi.create(body);
        },
        onSuccess: () => { showApiSuccess(t('sequences.common.saved')); setOpen(false); void invalidate(); },
        onError: (e) => showApiError(e),
    });
    const act = useMutation({
        mutationFn: async ({ kind, v }: { kind: 'reset' | 'end_bypass' | 'bypass' | 'delete'; v: InterlockView }) => {
            switch (kind) {
                case 'reset': await interlocksApi.reset(v.id); return t('sequences.interlocks.reset_done');
                case 'end_bypass': await interlocksApi.endBypass(v.id); return t('sequences.interlocks.bypass_ended');
                case 'bypass': await interlocksApi.bypass(v.id, bypassMinutes, bypassReason); return t('sequences.interlocks.bypass_done');
                case 'delete': await interlocksApi.remove(v.id); return t('sequences.common.deleted');
            }
        },
        onSuccess: (msg) => { showApiSuccess(msg); setBypassFor(null); void invalidate(); },
        onError: (e) => showApiError(e),
    });

    const openCreate = () => { setEditing(null); setDraft(emptyDraft); setOpen(true); };
    const openEdit = (v: InterlockView) => { setEditing(v); setDraft(toDraft(v)); setOpen(true); };

    if (isLoading) return <PageSkeleton variant="cards" />;
    if (error) return <ErrorState error={error} onRetry={() => void refetch()} />;

    return (
        <div className="space-y-4">
            <PageHeader title={t('sequences.interlocks.title')} description={t('sequences.interlocks.description')} icon={ShieldCheck}
                actions={isAdmin ? <Button onClick={openCreate}><Plus size={16} className="mr-1" />{t('sequences.interlocks.new')}</Button> : undefined} />
            <NotSafetyBanner />
            {list.length === 0 ? (
                <EmptyState icon={ShieldCheck} title={t('sequences.interlocks.empty')} description={t('sequences.interlocks.empty_hint')} />
            ) : (
                <div className="grid gap-3 lg:grid-cols-2">
                    {list.map((v) => {
                        const st = v.state;
                        const bypassed = !!st.bypass_until && new Date(st.bypass_until) > new Date();
                        return (
                            <Card key={v.id} className={v.enabled ? '' : 'opacity-60'}>
                                <CardHeader className="flex flex-row items-start justify-between gap-2 space-y-0 pb-2">
                                    <div className="min-w-0">
                                        <CardTitle className="truncate text-base">{v.name}</CardTitle>
                                        <div className="text-xs text-muted-foreground">
                                            {tagName(v.target_tag_id)} · {t('sequences.interlocks.safe_value')} {v.safe_value}
                                        </div>
                                    </div>
                                    <div className="flex flex-col items-end gap-1">
                                        {st.status === 'tripped' ? (
                                            <StatusBadge tone="critical" pulse>
                                                {st.latched ? t('sequences.interlocks.status_latched') : t('sequences.interlocks.status_tripped')}
                                                {st.tripped_by ? ` · ${st.tripped_by}` : ''}
                                            </StatusBadge>
                                        ) : <StatusBadge tone="good">{t('sequences.interlocks.status_healthy')}</StatusBadge>}
                                        {bypassed && (
                                            <StatusBadge tone="warning" pulse>
                                                {t('sequences.interlocks.bypassed_until', { time: formatTime(st.bypass_until, i18n.language) })}
                                            </StatusBadge>
                                        )}
                                    </div>
                                </CardHeader>
                                <CardContent className="space-y-3">
                                    <div className="flex flex-wrap gap-1.5">
                                        {st.conditions.map((c) => <CondChip key={`${c.kind}-${c.name}`} c={c} />)}
                                    </div>
                                    {bypassed && st.bypass_reason && <p className="text-xs text-muted-foreground">{st.bypass_reason}</p>}
                                    {st.status === 'tripped' && !st.safe_written && st.last_write_error && (
                                        <p className="text-xs text-status-critical">{t('sequences.interlocks.safe_not_written', { error: st.last_write_error })}</p>
                                    )}
                                    <div className="flex flex-wrap gap-2">
                                        {canOperate && st.status === 'tripped' && (
                                            <Button size="sm" onClick={() => act.mutate({ kind: 'reset', v })} disabled={act.isPending}>
                                                <RotateCcw size={16} className="mr-1" />{t('sequences.interlocks.reset')}
                                            </Button>
                                        )}
                                        {canOperate && (bypassed ? (
                                            <Button size="sm" variant="outline" onClick={() => act.mutate({ kind: 'end_bypass', v })} disabled={act.isPending}>
                                                <ShieldCheck size={16} className="mr-1" />{t('sequences.interlocks.end_bypass')}
                                            </Button>
                                        ) : (
                                            <Button size="sm" variant="outline" onClick={() => { setBypassFor(v); setBypassReason(''); setBypassMinutes(60); }}>
                                                <ShieldOff size={16} className="mr-1" />{t('sequences.interlocks.bypass')}
                                            </Button>
                                        ))}
                                        <Button size="sm" variant="ghost" onClick={() => setLogFor(v)}>
                                            <History size={16} className="mr-1" />{t('sequences.common.log')}
                                        </Button>
                                        {isAdmin && (
                                            <>
                                                <Button size="sm" variant="ghost" onClick={() => openEdit(v)}><Pencil size={16} className="mr-1" />{t('sequences.common.edit')}</Button>
                                                <Button size="sm" variant="ghost" onClick={async () => {
                                                    if (await confirmAction({ title: t('sequences.common.confirm_delete', { name: v.name }), destructive: true })) act.mutate({ kind: 'delete', v });
                                                }}><Trash2 size={16} className="mr-1" />{t('sequences.common.delete')}</Button>
                                            </>
                                        )}
                                    </div>
                                </CardContent>
                            </Card>
                        );
                    })}
                </div>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{t('sequences.interlocks.edit_title')}</DialogTitle>
                        <DialogDescription>{t('sequences.not_safety')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-3">
                        <div className="grid gap-3 sm:grid-cols-2">
                            <div className="grid gap-1"><Label>{t('sequences.common.name')}</Label>
                                <Input value={draft.name} onChange={(e) => set('name', e.target.value)} /></div>
                            <div className="grid gap-1"><Label>{t('sequences.interlocks.target')}</Label>
                                <TagSelect value={draft.target_tag_id} onChange={(v) => set('target_tag_id', v)} /></div>
                            <div className="grid gap-1"><Label>{t('sequences.interlocks.safe_value')}</Label>
                                <Input type="number" value={draft.safe_value} onChange={(e) => set('safe_value', Number(e.target.value))} /></div>
                            <div className="grid gap-1"><Label>{t('sequences.common.severity')}</Label>
                                <NativeSelect className="w-full" value={draft.severity} onChange={(e) => set('severity', e.target.value)}>
                                    {SEVERITIES.map((s) => <option key={s} value={s}>{s}</option>)}
                                </NativeSelect></div>
                            <div className="grid gap-1"><Label>{t('sequences.interlocks.max_bypass_hours')}</Label>
                                <Input type="number" min={1} max={168} value={draft.max_bypass_hours} onChange={(e) => set('max_bypass_hours', Number(e.target.value))} /></div>
                        </div>
                        <div className="grid gap-1"><Label>{t('sequences.common.description')}</Label>
                            <Textarea rows={2} value={draft.description} onChange={(e) => set('description', e.target.value)} /></div>
                        <label className="flex items-center gap-2 text-sm"><Switch checked={draft.latching} onCheckedChange={(v) => set('latching', v)} />{t('sequences.interlocks.latching')}</label>
                        <label className="flex items-center gap-2 text-sm"><Switch checked={draft.trip_on_bad_quality} onCheckedChange={(v) => set('trip_on_bad_quality', v)} />{t('sequences.interlocks.trip_on_bad_quality')}</label>
                        <label className="flex items-center gap-2 text-sm"><Switch checked={draft.enabled} onCheckedChange={(v) => set('enabled', v)} />{t('sequences.common.enabled')}</label>
                        <div className="grid gap-1">
                            <Label>{t('sequences.interlocks.permissives')}</Label>
                            <p className="text-xs text-muted-foreground">{t('sequences.interlocks.permissives_hint')}</p>
                            <ConditionsEditor list={draft.permissives} withDelay={false} addLabel={t('sequences.interlocks.add_permissive')}
                                onChange={(l) => set('permissives', l)} />
                        </div>
                        <div className="grid gap-1">
                            <Label>{t('sequences.interlocks.trips')}</Label>
                            <p className="text-xs text-muted-foreground">{t('sequences.interlocks.trips_hint')} ({t('sequences.seq.duration_hint')})</p>
                            <ConditionsEditor list={draft.trips} withDelay addLabel={t('sequences.interlocks.add_trip')}
                                onChange={(l) => set('trips', l.map((c) => ({ ...c, delayText: c.delayText ?? '0' })))} />
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('sequences.common.cancel')}</Button>
                        <Button onClick={() => save.mutate()} disabled={save.isPending || !draft.name || !draft.target_tag_id}>{t('sequences.common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!bypassFor} onOpenChange={(o) => !o && setBypassFor(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('sequences.interlocks.bypass_title')}</DialogTitle>
                        <DialogDescription>{t('sequences.interlocks.bypass_warning')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-3">
                        <div className="grid gap-1"><Label>{t('sequences.interlocks.bypass_minutes')}</Label>
                            <Input type="number" min={1} value={bypassMinutes} onChange={(e) => setBypassMinutes(Number(e.target.value))} /></div>
                        <div className="grid gap-1"><Label>{t('sequences.interlocks.bypass_reason')}</Label>
                            <Textarea rows={2} value={bypassReason} onChange={(e) => setBypassReason(e.target.value)} /></div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setBypassFor(null)}>{t('sequences.common.cancel')}</Button>
                        <Button variant="destructive" disabled={act.isPending || bypassReason.trim().length < 3 || bypassMinutes < 1}
                            onClick={() => bypassFor && act.mutate({ kind: 'bypass', v: bypassFor })}>{t('sequences.interlocks.bypass')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!logFor} onOpenChange={(o) => !o && setLogFor(null)}>
                <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-3xl">
                    <DialogHeader><DialogTitle>{t('sequences.interlocks.events_title', { name: logFor?.name ?? '' })}</DialogTitle></DialogHeader>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('sequences.common.at')}</TableHead><TableHead>{t('sequences.common.log')}</TableHead>
                            <TableHead>{t('sequences.common.source')}</TableHead><TableHead>{t('sequences.common.detail')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>
                            {events.map((ev) => (
                                <TableRow key={ev.id}>
                                    <TableCell className="whitespace-nowrap text-xs">{formatTime(ev.at, i18n.language)}</TableCell>
                                    <TableCell>{t(`sequences.interlocks.kind.${ev.kind}`, { defaultValue: ev.kind })}</TableCell>
                                    <TableCell className="text-xs">{ev.source}</TableCell>
                                    <TableCell className="max-w-[320px] truncate font-mono text-xs" title={JSON.stringify(ev.detail)}>{JSON.stringify(ev.detail)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default InterlocksPage;
