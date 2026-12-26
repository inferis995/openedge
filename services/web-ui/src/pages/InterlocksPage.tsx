import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { History, Pencil, Plus, ShieldCheck, Trash2 } from '@/components/icons';

import {
    Condition, CondState, formatDuration, InterlockEvent, InterlockRequest, InterlockView, interlocksApi, parseDuration,
} from '@/api/sequences';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useCan } from '@/components/batch/useCan';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { TagSelect } from '@/components/mes/common';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { AddRow, FormSection, MissingNote, NotSafetyBanner, SeveritySelect, SwitchLine } from '@/components/sequences/common';
import { useRunText } from '@/components/sequences/useRunText';
import { useTagInfo } from '@/components/sequences/useTagInfo';
import { formatTime } from '@/lib/sequences';
import { livePoll } from '@/lib/livePoll';
import { cn } from '@/lib/utils';
import type { StatusTone } from '@/lib/status';

function condTone(c: CondState): StatusTone {
    if (c.value === null || c.value === undefined) return 'warning';
    if (c.kind === 'permissive') return c.value ? 'good' : 'critical';
    return c.value ? 'critical' : 'good';
}

/** A condition and whether it holds now: a lamp while it lets the machine run, a red box when it does not. */
function Cond({ c }: { c: CondState }) {
    const { t } = useTranslation();
    const tone = condTone(c);
    const word = (tone === 'warning' ? t('sequences.interlocks.cond_unknown') : t(c.value ? 'common.yes' : 'common.no')).toLowerCase();
    return (
        <span title={c.error || undefined}>
            <StatusBadge tone={tone} className="text-sm">{c.name}: {word}</StatusBadge>
        </span>
    );
}

/** What a log entry adds, in words; what is not known is shown as it came. */
function useEventDetail() {
    const { t, i18n } = useTranslation();
    const tag = useTagInfo();
    const { writeError } = useRunText();
    return (ev: InterlockEvent, target: number | undefined): string => {
        const d = ev.detail ?? {};
        const num = (v: unknown) => (typeof v === 'number' ? tag.value(target, v) : String(v ?? ''));
        switch (ev.kind) {
            case 'trip': return t('sequences.interlocks.ev.trip', { condition: d.condition });
            case 'safe_write': return d.ok ? num(d.value) : t('sequences.interlocks.safe_not_written', { error: writeError(String(d.error ?? '')) });
            case 'blocked': return t('sequences.interlocks.ev.blocked', { value: num(d.value), condition: d.condition });
            case 'bypass': return t('sequences.interlocks.ev.bypass', { reason: d.reason, time: formatTime(String(d.until), i18n.language) });
            default: return Object.entries(d).map(([k, v]) => `${k}: ${String(v)}`).join(', ');
        }
    };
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
    const cols = withDelay ? 'sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_6rem_auto]' : 'sm:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto]';
    return (
        <div className="grid gap-2">
            {list.length > 0 && (
                <div aria-hidden className={cn('hidden gap-2 text-xs font-medium text-muted-foreground sm:grid', cols)}>
                    <span>{t('sequences.common.name')}</span><span>{t('sequences.common.expression')}</span>
                    {withDelay && <span>{t('sequences.interlocks.delay')}</span>}<span className="w-9" />
                </div>
            )}
            {list.map((c, i) => (
                <div key={i} className={cn('grid gap-2 max-sm:border-b max-sm:pb-3', cols)}>
                    <Input placeholder={t('sequences.common.name')} aria-label={t('sequences.common.name')} value={c.name} onChange={(e) => set(i, { name: e.target.value })} />
                    <Input className="font-mono" placeholder="t12 == 1" aria-label={t('sequences.common.expression')} value={c.expression} onChange={(e) => set(i, { expression: e.target.value })} />
                    {withDelay && (
                        <Input placeholder="30s" aria-label={t('sequences.interlocks.delay')} value={c.delayText ?? ''}
                            onChange={(e) => set(i, { delayText: e.target.value })} />
                    )}
                    <IconButton icon={Trash2} label={t('sequences.common.remove')} className="justify-self-end text-muted-foreground"
                        onClick={() => onChange(list.filter((_, j) => j !== i))} />
                </div>
            ))}
            <AddRow onClick={() => onChange([...list, { name: '', expression: '', ...(withDelay ? { delayText: '0' } : {}) }])}>{addLabel}</AddRow>
        </div>
    );
}

/** Who wrote the entry: the engine, a person, or the origin as it was recorded. */
const SOURCES = ['engine', 'operator'];

const isBypassed = (v: InterlockView) => !!v.state.bypass_until && new Date(v.state.bypass_until) > new Date();

const InterlocksPage = () => {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const canOperate = useCan('can_write_tags');
    const tag = useTagInfo();
    const eventDetail = useEventDetail();
    const { writeError } = useRunText();
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['interlocks'], queryFn: interlocksApi.list, refetchInterval: livePoll(2000) });

    const [editing, setEditing] = useState<InterlockView | null>(null);
    const [open, setOpen] = useState(false);
    const [draft, setDraft] = useState<Draft>(emptyDraft);
    const [bypassFor, setBypassFor] = useState<InterlockView | null>(null);
    const [bypassMinutes, setBypassMinutes] = useState(60);
    const [bypassReason, setBypassReason] = useState('');
    const [logFor, setLogFor] = useState<InterlockView | null>(null);
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => ({ ...d, [k]: v }));
    const invalidate = () => qc.invalidateQueries({ queryKey: ['interlocks'] });

    const { data: events = [], isLoading: eventsLoading, error: eventsError, refetch: refetchEvents } = useQuery({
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

    const sourceName = (s: string) => (SOURCES.includes(s) ? t(`sequences.source.${s}`) : s.startsWith('api:user') ? t('sequences.source.operator') : s.startsWith('sequence') ? t('sequences.source.sequence') : s || '–');

    const openCreate = () => { setEditing(null); setDraft(emptyDraft); setOpen(true); };
    const openEdit = (v: InterlockView) => { setEditing(v); setDraft(toDraft(v)); setOpen(true); };

    const header = (
        <PageHeader title={t('sequences.interlocks.title')} description={t('sequences.interlocks.description')}
            actions={isAdmin && list.length > 0 ? <Button onClick={openCreate}><Plus size={16} />{t('sequences.interlocks.new')}</Button> : undefined} />
    );
    if (isLoading) return <div className="space-y-6">{header}<PageSkeleton /></div>;
    if (error) return <div className="space-y-6">{header}<ErrorState title={t('sequences.interlocks.load_failed')} error={error} onRetry={() => void refetch()} /></div>;

    // Tripped first, then bypassed: what somebody has to deal with.
    const rank = (v: InterlockView) => (!v.enabled ? 3 : v.state.status === 'tripped' ? 0 : isBypassed(v) ? 1 : 2);
    const ordered = [...list].sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
    const maxBypassHours = bypassFor ? Math.round(bypassFor.max_bypass_ms / 360_000) / 10 : 0;

    return (
        <div className="space-y-6">
            {header}
            <NotSafetyBanner />
            {list.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={ShieldCheck} title={t('sequences.interlocks.empty')} description={t('sequences.interlocks.empty_hint')}
                        action={isAdmin ? <Button onClick={openCreate}><Plus size={16} />{t('sequences.interlocks.new')}</Button> : undefined} />
                </div>
            ) : (
                <ul className="divide-y rounded-lg border bg-card">
                    {ordered.map((v) => {
                        const st = v.state;
                        const bypassed = isBypassed(v);
                        const tripped = st.status === 'tripped';
                        const actions: RowAction[] = [{ id: 'log', label: t('sequences.common.log'), icon: History, onSelect: () => setLogFor(v) }];
                        if (isAdmin) {
                            actions.push({ id: 'edit', label: t('sequences.common.edit'), icon: Pencil, onSelect: () => openEdit(v) });
                            actions.push({
                                id: 'delete', label: t('sequences.common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: async () => {
                                    if (await confirmAction({ title: t('sequences.common.confirm_delete', { name: v.name }), destructive: true })) act.mutate({ kind: 'delete', v });
                                },
                            });
                        }
                        const groups = (['permissive', 'trip'] as const)
                            .map((kind) => ({ kind, items: st.conditions.filter((c) => c.kind === kind) })).filter((g) => g.items.length > 0);
                        return (
                            <li key={v.id} className={cn('grid gap-x-6 gap-y-3 border-l-4 border-l-transparent px-4 py-4 first:rounded-t-lg last:rounded-b-lg lg:grid-cols-[minmax(0,18rem)_minmax(0,1fr)_auto]',
                                tripped && v.enabled && 'border-l-signal-critical', bypassed && !tripped && v.enabled && 'border-l-signal-warning')}>
                                <div className="min-w-0">
                                    <h2 className="break-words font-semibold">{v.name}</h2>
                                    <div className="mt-1 flex flex-wrap gap-1.5">
                                        {!v.enabled ? <StatusBadge tone="neutral">{t('sequences.common.disabled')}</StatusBadge>
                                            : tripped ? <StatusBadge tone="critical" pulse>{st.latched ? t('sequences.interlocks.status_latched') : t('sequences.interlocks.status_tripped')}</StatusBadge>
                                                : <StatusBadge tone="good">{t('sequences.interlocks.status_healthy')}</StatusBadge>}
                                        {bypassed && <StatusBadge tone="warning" pulse>{t('sequences.interlocks.bypassed_until', { time: formatTime(st.bypass_until, i18n.language) })}</StatusBadge>}
                                    </div>
                                    {v.description && <p className="mt-1.5 text-sm text-muted-foreground">{v.description}</p>}
                                </div>
                                <div className="min-w-0 space-y-2 text-sm">
                                    <p>
                                        <span className="text-muted-foreground">{t('sequences.interlocks.protects')}</span> {tag.name(v.target_tag_id)}
                                        <span className="text-muted-foreground">, {t('sequences.interlocks.safe_value').toLowerCase()}</span> {tag.value(v.target_tag_id, v.safe_value)}
                                    </p>
                                    {groups.map((g) => (
                                        <div key={g.kind} className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
                                            <span className="w-20 shrink-0 text-muted-foreground">{t(g.kind === 'permissive' ? 'sequences.interlocks.permissives' : 'sequences.interlocks.trips')}</span>
                                            <span className="flex min-w-0 flex-1 flex-wrap gap-x-4 gap-y-1">{g.items.map((c) => <Cond key={c.name} c={c} />)}</span>
                                        </div>
                                    ))}
                                    {tripped && st.tripped_by && (
                                        <p>{t('sequences.interlocks.tripped_by', { condition: st.tripped_by, time: formatTime(st.tripped_at, i18n.language) })}</p>
                                    )}
                                    {bypassed && st.bypass_reason && <p>{t('sequences.interlocks.bypassed_for', { reason: st.bypass_reason })}</p>}
                                    {tripped && !st.safe_written && st.last_write_error && (
                                        <p className="font-medium text-status-critical">{t('sequences.interlocks.safe_not_written', { error: writeError(st.last_write_error) })}</p>
                                    )}
                                </div>
                                <div className="flex flex-wrap items-start gap-2 lg:justify-end">
                                    {canOperate && tripped && (
                                        <Button size="sm" onClick={() => act.mutate({ kind: 'reset', v })} disabled={act.isPending}>{t('sequences.interlocks.reset')}</Button>
                                    )}
                                    {canOperate && (bypassed ? (
                                        <Button size="sm" variant="outline" onClick={() => act.mutate({ kind: 'end_bypass', v })} disabled={act.isPending}>{t('sequences.interlocks.end_bypass')}</Button>
                                    ) : (
                                        <Button size="sm" variant="outline" onClick={() => { setBypassFor(v); setBypassReason(''); setBypassMinutes(60); }}>{t('sequences.interlocks.bypass')}</Button>
                                    ))}
                                    <RowActions label={v.name} actions={actions} className="max-lg:ml-auto" />
                                </div>
                            </li>
                        );
                    })}
                </ul>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{editing ? t('sequences.interlocks.edit_title') : t('sequences.interlocks.new')}</DialogTitle>
                        <DialogDescription>{t('sequences.not_safety')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-5">
                        <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8rem]">
                            <Field label={t('sequences.common.name')} htmlFor="il-name">
                                <Input id="il-name" value={draft.name} onChange={(e) => set('name', e.target.value)} />
                            </Field>
                            <Field label={t('sequences.interlocks.target')} htmlFor="il-target">
                                <TagSelect id="il-target" value={draft.target_tag_id} onChange={(v) => set('target_tag_id', v)} />
                            </Field>
                            <Field label={t('sequences.interlocks.safe_value')} htmlFor="il-safe">
                                <Input id="il-safe" type="number" className="text-right" value={draft.safe_value} onChange={(e) => set('safe_value', Number(e.target.value))} />
                            </Field>
                            <Field label={t('sequences.common.description')} htmlFor="il-desc" optional className="sm:col-span-3">
                                <Textarea id="il-desc" rows={2} value={draft.description} onChange={(e) => set('description', e.target.value)} />
                            </Field>
                        </div>
                        <FormSection title={t('sequences.interlocks.permissives')} hint={t('sequences.interlocks.permissives_hint')}>
                            <ConditionsEditor list={draft.permissives} withDelay={false} addLabel={t('sequences.interlocks.add_permissive')}
                                onChange={(l) => set('permissives', l)} />
                        </FormSection>
                        <FormSection title={t('sequences.interlocks.trips')} hint={t('sequences.interlocks.trips_hint')}>
                            <ConditionsEditor list={draft.trips} withDelay addLabel={t('sequences.interlocks.add_trip')}
                                onChange={(l) => set('trips', l.map((c) => ({ ...c, delayText: c.delayText ?? '0' })))} />
                        </FormSection>
                        <FormSection title={t('sequences.common.behaviour')}>
                            <div className="grid gap-3 sm:grid-cols-[12rem_12rem]">
                                <Field label={t('sequences.common.severity')} htmlFor="il-sev">
                                    <SeveritySelect id="il-sev" value={draft.severity} onChange={(v) => set('severity', v)} />
                                </Field>
                                <Field label={t('sequences.interlocks.max_bypass_hours')} htmlFor="il-max">
                                    <Input id="il-max" type="number" min={1} max={168} className="text-right" value={draft.max_bypass_hours} onChange={(e) => set('max_bypass_hours', Number(e.target.value))} />
                                </Field>
                            </div>
                            <SwitchLine checked={draft.latching} onChange={(v) => set('latching', v)}>{t('sequences.interlocks.latching')}</SwitchLine>
                            <SwitchLine checked={draft.trip_on_bad_quality} onChange={(v) => set('trip_on_bad_quality', v)}>{t('sequences.interlocks.trip_on_bad_quality')}</SwitchLine>
                            <SwitchLine checked={draft.enabled} onChange={(v) => set('enabled', v)}>{t('sequences.common.enabled')}</SwitchLine>
                        </FormSection>
                    </div>
                    <DialogFooter>
                        <MissingNote fields={[!draft.name && t('sequences.common.name'), !draft.target_tag_id && t('sequences.interlocks.target')]} />
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('sequences.common.cancel')}</Button>
                        <Button onClick={() => save.mutate()} disabled={save.isPending || !draft.name || !draft.target_tag_id}>{t('sequences.interlocks.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!bypassFor} onOpenChange={(o) => !o && setBypassFor(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('sequences.interlocks.bypass_title', { name: bypassFor?.name ?? '' })}</DialogTitle>
                        <DialogDescription>{t('sequences.interlocks.bypass_warning')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-3">
                        <Field label={t('sequences.interlocks.bypass_minutes')} htmlFor="bp-min" hint={t('sequences.interlocks.bypass_max', { count: maxBypassHours })}>
                            <Input id="bp-min" type="number" min={1} className="w-28 text-right" value={bypassMinutes} onChange={(e) => setBypassMinutes(Number(e.target.value))} />
                        </Field>
                        <Field label={t('sequences.interlocks.bypass_reason')} htmlFor="bp-why" hint={t('sequences.interlocks.bypass_reason_hint')}>
                            <Textarea id="bp-why" rows={2} value={bypassReason} onChange={(e) => setBypassReason(e.target.value)} />
                        </Field>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setBypassFor(null)}>{t('sequences.common.cancel')}</Button>
                        <Button disabled={act.isPending || bypassReason.trim().length < 3 || bypassMinutes < 1}
                            onClick={() => bypassFor && act.mutate({ kind: 'bypass', v: bypassFor })}>{t('sequences.interlocks.bypass')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!logFor} onOpenChange={(o) => !o && setLogFor(null)}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader><DialogTitle>{t('sequences.interlocks.events_title', { name: logFor?.name ?? '' })}</DialogTitle></DialogHeader>
                    {eventsLoading ? <PageSkeleton rows={4} /> : eventsError ? <ErrorState error={eventsError} onRetry={() => void refetchEvents()} /> : events.length === 0 ? (
                        <p className="py-8 text-center text-sm text-muted-foreground">{t('sequences.interlocks.no_events')}</p>
                    ) : (
                        <div>
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('sequences.common.at')}</TableHead><TableHead>{t('sequences.common.event')}</TableHead><TableHead>{t('sequences.common.source')}</TableHead>
                                    <TableHead>{t('sequences.common.detail')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>
                                    {events.map((ev) => (
                                        <TableRow key={ev.id}>
                                            <TableCell className="whitespace-nowrap">{formatTime(ev.at, i18n.language)}</TableCell>
                                            <TableCell className="font-medium">{t(`sequences.interlocks.kind.${ev.kind}`, { defaultValue: ev.kind })}</TableCell>
                                            <TableCell>{sourceName(ev.source)}</TableCell>
                                            <TableCell className="text-muted-foreground">{eventDetail(ev, logFor?.target_tag_id) || '–'}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default InterlocksPage;
