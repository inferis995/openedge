import { useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListOrdered, Pencil, Play, Plus, Square, Trash2 } from '@/components/icons';

import {
    formatDuration, OnRestart, OnTimeout, parseDuration, SequenceRequest, sequencesApi, SequenceView, Step, StepWrite,
} from '@/api/sequences';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useCan } from '@/components/batch/useCan';
import { Button } from '@/components/ui/button';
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
import { NativeSelect } from '@/components/ui/native-select';
import { NotSafetyBanner, WritesEditor } from '@/components/sequences/common';
import { formatTime, RUN_TONE, SEVERITIES } from '@/lib/sequences';

/** A step as edited: durations as text. */
interface StepDraft extends Step {
    delayText: string;
    timeoutText: string;
}

interface Draft {
    name: string;
    description: string;
    steps: StepDraft[];
    abort_writes: StepWrite[];
    allow_concurrent: boolean;
    on_restart: OnRestart;
    severity: string;
    enabled: boolean;
}

const newStep = (): StepDraft => ({ name: '', writes: [], wait_until: '', on_timeout: 'hold', confirm: false, delayText: '0', timeoutText: '0' });

const emptyDraft: Draft = {
    name: '', description: '', steps: [newStep()], abort_writes: [], allow_concurrent: false, on_restart: 'hold', severity: 'warning', enabled: true,
};

function toDraft(s: SequenceView): Draft {
    return {
        name: s.name, description: s.description ?? '', abort_writes: s.abort_writes ?? [], allow_concurrent: s.allow_concurrent,
        on_restart: s.on_restart, severity: s.severity, enabled: s.enabled,
        steps: s.steps.map((st) => ({ ...st, writes: st.writes ?? [], delayText: formatDuration(st.delay_ms), timeoutText: formatDuration(st.timeout_ms) })),
    };
}

function StepEditor({ step, index, onChange, onRemove }: { step: StepDraft; index: number; onChange: (s: StepDraft) => void; onRemove: () => void }) {
    const { t } = useTranslation();
    const set = <K extends keyof StepDraft>(k: K, v: StepDraft[K]) => onChange({ ...step, [k]: v });
    return (
        <div className="grid gap-2 rounded-md border p-3">
            <div className="flex items-center gap-2">
                <span className="text-sm font-medium text-muted-foreground">{t('sequences.seq.step', { n: index + 1 })}</span>
                <Input className="flex-1" placeholder={t('sequences.common.name')} value={step.name} onChange={(e) => set('name', e.target.value)} />
                <Button type="button" variant="ghost" size="icon" aria-label={t('sequences.common.remove')} onClick={onRemove}><Trash2 size={16} /></Button>
            </div>
            <label className="flex items-center gap-2 text-sm">
                <Switch checked={!!step.confirm} onCheckedChange={(v) => set('confirm', v)} />{t('sequences.seq.confirm')}
            </label>
            {step.confirm && (
                <Input placeholder={t('sequences.seq.confirm_message')} value={step.confirm_message ?? ''} onChange={(e) => set('confirm_message', e.target.value)} />
            )}
            <Label>{t('sequences.seq.writes')}</Label>
            <WritesEditor value={step.writes} onChange={(w) => set('writes', w)} addLabel={t('sequences.seq.add_write')} />
            <div className="grid gap-2 sm:grid-cols-[1fr_2fr]">
                <div className="grid gap-1"><Label>{t('sequences.seq.delay')}</Label>
                    <Input value={step.delayText} placeholder={t('sequences.seq.duration_hint')} onChange={(e) => set('delayText', e.target.value)} /></div>
                <div className="grid gap-1"><Label>{t('sequences.seq.wait_until')}</Label>
                    <Input className="font-mono" placeholder="t21 == 1" value={step.wait_until ?? ''} onChange={(e) => set('wait_until', e.target.value)} /></div>
            </div>
            {!!step.wait_until && (
                <div className="grid gap-2 sm:grid-cols-2">
                    <div className="grid gap-1"><Label>{t('sequences.seq.timeout')}</Label>
                        <Input value={step.timeoutText} placeholder={t('sequences.seq.duration_hint')} onChange={(e) => set('timeoutText', e.target.value)} /></div>
                    <div className="grid gap-1"><Label>{t('sequences.seq.on_timeout')}</Label>
                        <NativeSelect className="w-full" value={step.on_timeout ?? 'hold'} onChange={(e) => set('on_timeout', e.target.value as OnTimeout)}>
                            {(['hold', 'abort', 'continue'] as const).map((o) => <option key={o} value={o}>{t(`sequences.seq.on_timeout_${o}`)}</option>)}
                        </NativeSelect></div>
                </div>
            )}
        </div>
    );
}

function toRequest(d: Draft, hint: string): SequenceRequest {
    const steps: Step[] = d.steps.map((s) => {
        const delay = parseDuration(s.delayText);
        const timeout = s.wait_until ? parseDuration(s.timeoutText) : 0;
        if (delay === null || timeout === null) throw new Error(`${s.name}: ${hint}`);
        const { delayText: _d, timeoutText: _t, ...rest } = s;
        void _d; void _t;
        return { ...rest, wait_until: s.wait_until?.trim() || undefined, delay_ms: delay, timeout_ms: timeout,
            writes: s.writes.filter((w) => w.tag_id > 0) };
    });
    return {
        name: d.name, description: d.description, steps, abort_writes: d.abort_writes.filter((w) => w.tag_id > 0),
        allow_concurrent: d.allow_concurrent, on_restart: d.on_restart, severity: d.severity, alarm_tag_id: null, enabled: d.enabled,
    };
}

const SequencesPage = () => {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const canOperate = useCan('can_write_tags');
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['sequences'], queryFn: sequencesApi.list, refetchInterval: 3000 });
    const { data: runs = [] } = useQuery({ queryKey: ['sequence-runs'], queryFn: () => sequencesApi.runs(), refetchInterval: 3000 });

    const [open, setOpen] = useState(false);
    const [editing, setEditing] = useState<SequenceView | null>(null);
    const [draft, setDraft] = useState<Draft>(emptyDraft);
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setDraft((d) => ({ ...d, [k]: v }));
    const invalidate = () => { void qc.invalidateQueries({ queryKey: ['sequences'] }); void qc.invalidateQueries({ queryKey: ['sequence-runs'] }); };

    const save = useMutation({
        mutationFn: async () => {
            const body = toRequest(draft, t('sequences.seq.duration_hint'));
            return editing ? sequencesApi.update(editing.id, body) : sequencesApi.create(body);
        },
        onSuccess: () => { showApiSuccess(t('sequences.common.saved')); setOpen(false); invalidate(); },
        onError: (e) => showApiError(e),
    });
    const start = useMutation({
        mutationFn: (s: SequenceView) => sequencesApi.start(s.id),
        onSuccess: (r) => { showApiSuccess(t('sequences.seq.started')); invalidate(); navigate(`/sequences/runs/${r.id}`); },
        onError: (e) => showApiError(e),
    });
    const abort = useMutation({
        mutationFn: (s: SequenceView) => sequencesApi.abort(s.id),
        onSuccess: () => { showApiSuccess(t('sequences.seq.aborted')); invalidate(); },
        onError: (e) => showApiError(e),
    });
    const remove = useMutation({
        mutationFn: (s: SequenceView) => sequencesApi.remove(s.id),
        onSuccess: () => { showApiSuccess(t('sequences.common.deleted')); invalidate(); },
        onError: (e) => showApiError(e),
    });

    if (isLoading) return <PageSkeleton />;
    if (error) return <ErrorState error={error} onRetry={() => void refetch()} />;

    const setStep = (i: number, s: StepDraft) => set('steps', draft.steps.map((x, j) => (j === i ? s : x)));

    return (
        <div className="space-y-4">
            <PageHeader title={t('sequences.seq.title')} description={t('sequences.seq.description')} icon={ListOrdered}
                actions={isAdmin ? <Button onClick={() => { setEditing(null); setDraft(emptyDraft); setOpen(true); }}>
                    <Plus size={16} className="mr-1" />{t('sequences.seq.new')}</Button> : undefined} />
            <NotSafetyBanner />
            {list.length === 0 ? (
                <EmptyState icon={ListOrdered} title={t('sequences.seq.empty')} description={t('sequences.seq.empty_hint')} />
            ) : (
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('sequences.common.name')}</TableHead>
                        <TableHead>{t('sequences.seq.steps')}</TableHead>
                        <TableHead>{t('sequences.seq.last_run')}</TableHead>
                        <TableHead />
                    </TableRow></TableHeader>
                    <TableBody>
                        {list.map((s) => {
                            const run = s.active_runs[0] ?? s.last_run;
                            return (
                                <TableRow key={s.id} className={s.enabled ? '' : 'opacity-60'}>
                                    <TableCell><div className="font-medium">{s.name}</div>
                                        <div className="text-xs text-muted-foreground">{s.description}</div></TableCell>
                                    <TableCell>{s.steps.length}</TableCell>
                                    <TableCell>
                                        {run ? (
                                            <Link to={`/sequences/runs/${run.id}`} className="inline-flex flex-wrap items-center gap-2 hover:underline">
                                                <StatusBadge tone={RUN_TONE[run.status]} pulse={run.status === 'running'}>{t(`sequences.run.status.${run.status}`)}</StatusBadge>
                                                <span className="text-xs text-muted-foreground">{run.step + 1}/{run.steps} {run.step_name} · {formatTime(run.started_at, i18n.language)}</span>
                                            </Link>
                                        ) : <span className="text-xs text-muted-foreground">{t('sequences.seq.no_runs')}</span>}
                                    </TableCell>
                                    <TableCell className="text-right">
                                        <div className="flex justify-end gap-1">
                                            {canOperate && s.enabled && (s.active_runs.length === 0 || s.allow_concurrent) && (
                                                <Button size="sm" onClick={() => start.mutate(s)} disabled={start.isPending}><Play size={16} className="mr-1" />{t('sequences.seq.start')}</Button>
                                            )}
                                            {canOperate && s.active_runs.length > 0 && (
                                                <Button size="sm" variant="destructive" disabled={abort.isPending} onClick={async () => {
                                                    if (await confirmAction({ title: t('sequences.seq.abort_confirm', { name: s.name }), destructive: true })) abort.mutate(s);
                                                }}><Square size={16} className="mr-1" />{t('sequences.seq.abort')}</Button>
                                            )}
                                            {isAdmin && <Button size="sm" variant="ghost" aria-label={t('sequences.common.edit')}
                                                onClick={() => { setEditing(s); setDraft(toDraft(s)); setOpen(true); }}><Pencil size={16} /></Button>}
                                            {isAdmin && <Button size="sm" variant="ghost" aria-label={t('sequences.common.delete')} onClick={async () => {
                                                if (await confirmAction({ title: t('sequences.common.confirm_delete', { name: s.name }), destructive: true })) remove.mutate(s);
                                            }}><Trash2 size={16} /></Button>}
                                        </div>
                                    </TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            )}

            <h2 className="pt-2 text-lg font-semibold">{t('sequences.seq.runs')}</h2>
            <Table>
                <TableBody>
                    {runs.slice(0, 30).map((r) => (
                        <TableRow key={r.id}>
                            <TableCell className="font-mono text-xs">#{r.id}</TableCell>
                            <TableCell>{r.sequence}</TableCell>
                            <TableCell><StatusBadge tone={RUN_TONE[r.status]}>{t(`sequences.run.status.${r.status}`)}</StatusBadge></TableCell>
                            <TableCell className="text-xs text-muted-foreground">{r.step + 1}/{r.steps} {r.step_name}</TableCell>
                            <TableCell className="text-xs">{formatTime(r.started_at, i18n.language)}</TableCell>
                            <TableCell className="text-right"><Link className="text-sm hover:underline" to={`/sequences/runs/${r.id}`}>{t('sequences.seq.open_run')}</Link></TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{t('sequences.seq.edit_title')}</DialogTitle>
                        <DialogDescription>{t('sequences.not_safety')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-3">
                        <div className="grid gap-3 sm:grid-cols-2">
                            <div className="grid gap-1"><Label>{t('sequences.common.name')}</Label>
                                <Input value={draft.name} onChange={(e) => set('name', e.target.value)} /></div>
                            <div className="grid gap-1"><Label>{t('sequences.common.severity')}</Label>
                                <NativeSelect className="w-full" value={draft.severity} onChange={(e) => set('severity', e.target.value)}>
                                    {SEVERITIES.map((s) => <option key={s} value={s}>{s}</option>)}
                                </NativeSelect></div>
                            <div className="grid gap-1"><Label>{t('sequences.seq.on_restart')}</Label>
                                <NativeSelect className="w-full" value={draft.on_restart} onChange={(e) => set('on_restart', e.target.value as OnRestart)}>
                                    {(['hold', 'resume', 'abort'] as const).map((o) => <option key={o} value={o}>{t(`sequences.seq.on_restart_${o}`)}</option>)}
                                </NativeSelect></div>
                        </div>
                        <div className="grid gap-1"><Label>{t('sequences.common.description')}</Label>
                            <Textarea rows={2} value={draft.description} onChange={(e) => set('description', e.target.value)} /></div>
                        <label className="flex items-center gap-2 text-sm"><Switch checked={draft.allow_concurrent} onCheckedChange={(v) => set('allow_concurrent', v)} />{t('sequences.seq.allow_concurrent')}</label>
                        <label className="flex items-center gap-2 text-sm"><Switch checked={draft.enabled} onCheckedChange={(v) => set('enabled', v)} />{t('sequences.common.enabled')}</label>
                        <Label>{t('sequences.seq.steps')}</Label>
                        {draft.steps.map((s, i) => (
                            <StepEditor key={i} step={s} index={i} onChange={(x) => setStep(i, x)}
                                onRemove={() => set('steps', draft.steps.filter((_, j) => j !== i))} />
                        ))}
                        <div><Button type="button" variant="outline" size="sm" onClick={() => set('steps', [...draft.steps, newStep()])}>{t('sequences.seq.add_step')}</Button></div>
                        <Label>{t('sequences.seq.abort_writes')}</Label>
                        <WritesEditor value={draft.abort_writes} onChange={(w) => set('abort_writes', w)} addLabel={t('sequences.seq.add_write')} />
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('sequences.common.cancel')}</Button>
                        <Button onClick={() => save.mutate()} disabled={save.isPending || !draft.name || draft.steps.length === 0}>{t('sequences.common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default SequencesPage;
