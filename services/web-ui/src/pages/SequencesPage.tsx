import { useId, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListOrdered, Play, Plus, Square, Trash2 } from '@/components/icons';

import {
    formatDuration, OnRestart, OnTimeout, parseDuration, RunSummary, SequenceRequest, sequencesApi, SequenceView, Step, StepWrite,
} from '@/api/sequences';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { lasting } from '@/components/batch/text';
import { useCan } from '@/components/batch/useCan';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { NativeSelect } from '@/components/ui/native-select';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { AddRow, FormSection, MissingNote, NotSafetyBanner, SeveritySelect, SwitchLine, WritesEditor } from '@/components/sequences/common';
import { formatTime, RUN_TONE } from '@/lib/sequences';
import { livePoll } from '@/lib/livePoll';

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
    const id = useId();
    return (
        <li className="flex gap-3 border-t py-4 first:border-t-0 first:pt-0">
            <span aria-hidden className="mt-1.5 w-5 shrink-0 text-right text-base font-semibold text-muted-foreground max-sm:hidden">{index + 1}</span>
            <div className="grid min-w-0 flex-1 gap-3">
                <div className="flex items-center gap-2">
                    <Input className="flex-1 font-medium" placeholder={t('sequences.seq.step_name')} aria-label={`${t('sequences.seq.step', { n: index + 1 })}: ${t('sequences.common.name')}`}
                        value={step.name} onChange={(e) => set('name', e.target.value)} />
                    <IconButton icon={Trash2} label={t('sequences.seq.remove_step', { n: index + 1 })} className="text-muted-foreground" onClick={onRemove} />
                </div>
                <SwitchLine checked={!!step.confirm} onChange={(v) => set('confirm', v)}>{t('sequences.seq.confirm')}</SwitchLine>
                {step.confirm && (
                    <Input placeholder={t('sequences.seq.confirm_message')} aria-label={t('sequences.seq.confirm_message')} value={step.confirm_message ?? ''} onChange={(e) => set('confirm_message', e.target.value)} />
                )}
                <div className="grid gap-1.5">
                    <Label>{t('sequences.seq.writes')}</Label>
                    <WritesEditor value={step.writes} onChange={(w) => set('writes', w)} addLabel={t('sequences.seq.add_write')} />
                </div>
                <div className="grid gap-3 sm:grid-cols-[9rem_minmax(0,1fr)]">
                    <Field label={t('sequences.seq.delay')} htmlFor={`${id}d`}>
                        <Input id={`${id}d`} value={step.delayText} placeholder={t('sequences.seq.duration_hint')} onChange={(e) => set('delayText', e.target.value)} />
                    </Field>
                    <Field label={t('sequences.seq.wait_until')} htmlFor={`${id}w`} optional>
                        <Input id={`${id}w`} className="font-mono" placeholder="t21 == 1" value={step.wait_until ?? ''} onChange={(e) => set('wait_until', e.target.value)} />
                    </Field>
                    {!!step.wait_until && (<>
                        <Field label={t('sequences.seq.timeout')} htmlFor={`${id}t`}>
                            <Input id={`${id}t`} value={step.timeoutText} placeholder={t('sequences.seq.duration_hint')} onChange={(e) => set('timeoutText', e.target.value)} />
                        </Field>
                        <Field label={t('sequences.seq.on_timeout')} htmlFor={`${id}o`}>
                            <NativeSelect id={`${id}o`} className="w-full sm:w-64" value={step.on_timeout ?? 'hold'} onChange={(e) => set('on_timeout', e.target.value as OnTimeout)}>
                                {(['hold', 'abort', 'continue'] as const).map((o) => <option key={o} value={o}>{t(`sequences.seq.on_timeout_${o}`)}</option>)}
                            </NativeSelect>
                        </Field>
                    </>)}
                </div>
            </div>
        </li>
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
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['sequences'], queryFn: sequencesApi.list, refetchInterval: livePoll(3000) });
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

    const openCreate = () => { setEditing(null); setDraft(emptyDraft); setOpen(true); };
    const header = (
        <PageHeader title={t('sequences.seq.title')} description={t('sequences.seq.description')}
            actions={isAdmin && list.length > 0 ? <Button onClick={openCreate}><Plus size={16} />{t('sequences.seq.new')}</Button> : undefined} />
    );
    if (isLoading) return <div className="space-y-6">{header}<PageSkeleton /></div>;
    if (error) return <div className="space-y-6">{header}<ErrorState title={t('sequences.seq.load_failed')} error={error} onRetry={() => void refetch()} /></div>;

    const setStep = (i: number, s: StepDraft) => set('steps', draft.steps.map((x, j) => (j === i ? s : x)));
    const askAbort = async (s: SequenceView) => {
        if (await confirmAction({
            title: t('sequences.seq.abort_confirm', { name: s.name }), description: t('sequences.seq.abort_confirm_desc'),
            confirmLabel: t('sequences.seq.abort'), destructive: true,
        })) abort.mutate(s);
    };
    const askDelete = async (s: SequenceView) => {
        if (await confirmAction({ title: t('sequences.common.confirm_delete', { name: s.name }), destructive: true })) remove.mutate(s);
    };
    /** "2 di 5, Avvia il ventilatore" */
    const stepOf = (r: RunSummary) => t('sequences.seq.step_of', { n: Math.min(r.step + 1, r.steps), total: r.steps, name: r.step_name });
    const elapsed = (r: RunSummary) => (r.ended_at ? lasting((Date.parse(r.ended_at) - Date.parse(r.started_at)) / 1000) : '–');

    return (
        <div className="space-y-6">
            {header}
            <NotSafetyBanner />
            {list.length === 0 ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={ListOrdered} title={t('sequences.seq.empty')} description={t('sequences.seq.empty_hint')}
                        action={isAdmin ? <Button onClick={openCreate}><Plus size={16} />{t('sequences.seq.new')}</Button> : undefined} />
                </div>
            ) : (
                <div className="rounded-lg border bg-card">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('sequences.seq.sequence')}</TableHead>
                            <TableHead className="text-right">{t('sequences.seq.steps')}</TableHead>
                            <TableHead>{t('sequences.seq.last_run')}</TableHead>
                            <TableHead className="text-right">{t('sequences.run.started')}</TableHead>
                            <TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {list.map((s) => {
                                const run = s.active_runs[0] ?? s.last_run;
                                const actions: RowAction[] = [];
                                if (canOperate && s.enabled && (s.active_runs.length === 0 || s.allow_concurrent)) {
                                    actions.push({ id: 'start', label: t('sequences.seq.start'), icon: Play, primary: true, disabled: start.isPending, onSelect: () => start.mutate(s) });
                                }
                                if (canOperate && s.active_runs.length > 0) {
                                    actions.push({ id: 'abort', label: t('sequences.seq.abort'), icon: Square, primary: true, disabled: abort.isPending, onSelect: () => void askAbort(s) });
                                }
                                if (isAdmin) {
                                    actions.push({ id: 'edit', label: t('sequences.common.edit'), onSelect: () => { setEditing(s); setDraft(toDraft(s)); setOpen(true); } });
                                    actions.push({ id: 'delete', label: t('sequences.common.delete'), destructive: true, separatorBefore: true, onSelect: () => void askDelete(s) });
                                }
                                return (
                                    <TableRow key={s.id}>
                                        <TableCell>
                                            <span className="block">
                                                <span className="font-medium">{s.name}</span>
                                                {!s.enabled && <StatusBadge tone="neutral" className="ml-2">{t('sequences.common.disabled')}</StatusBadge>}
                                                {s.description && <span className="block text-xs text-muted-foreground">{s.description}</span>}
                                            </span>
                                        </TableCell>
                                        <TableCell className="text-right">{s.steps.length}</TableCell>
                                        <TableCell>
                                            {run ? (
                                                <Link to={`/sequences/runs/${run.id}`} className="group block">
                                                    <StatusBadge tone={RUN_TONE[run.status]} pulse={run.status === 'running'}>{t(`sequences.run.status.${run.status}`)}</StatusBadge>
                                                    <span className="block text-xs text-muted-foreground group-hover:underline">{stepOf(run)}</span>
                                                </Link>
                                            ) : <span className="text-muted-foreground">{t('sequences.seq.never_run')}</span>}
                                        </TableCell>
                                        <TableCell className="whitespace-nowrap text-right">{run ? formatTime(run.started_at, i18n.language) : <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell className="text-right">{actions.length > 0 && <RowActions label={s.name} actions={actions} />}</TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </div>
            )}

            {runs.length > 0 && (
                <section className="space-y-3">
                    <h2 className="text-base font-semibold">{t('sequences.seq.runs')}</h2>
                    <div className="rounded-lg border bg-card">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('sequences.seq.sequence')}</TableHead>
                                <TableHead>{t('sequences.common.outcome')}</TableHead>
                                <TableHead>{t('sequences.seq.reached')}</TableHead>
                                <TableHead className="text-right">{t('sequences.run.started')}</TableHead>
                                <TableHead className="text-right">{t('sequences.run.duration')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {runs.slice(0, 30).map((r) => (
                                    <TableRow key={r.id}>
                                        <TableCell><Link className="font-medium text-primary hover:underline" to={`/sequences/runs/${r.id}`}>{r.sequence}</Link></TableCell>
                                        <TableCell><StatusBadge tone={RUN_TONE[r.status]}>{t(`sequences.run.status.${r.status}`)}</StatusBadge></TableCell>
                                        <TableCell className="text-muted-foreground">{stepOf(r)}</TableCell>
                                        <TableCell className="whitespace-nowrap text-right">{formatTime(r.started_at, i18n.language)}</TableCell>
                                        <TableCell className="text-right">{elapsed(r)}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </section>
            )}

            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="sm:max-w-3xl">
                    <DialogHeader>
                        <DialogTitle>{editing ? t('sequences.seq.edit_title') : t('sequences.seq.new')}</DialogTitle>
                        <DialogDescription>{t('sequences.not_safety')}</DialogDescription>
                    </DialogHeader>
                    <div className="grid gap-5">
                        <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_12rem]">
                            <Field label={t('sequences.common.name')} htmlFor="seq-name">
                                <Input id="seq-name" value={draft.name} onChange={(e) => set('name', e.target.value)} />
                            </Field>
                            <Field label={t('sequences.common.severity')} htmlFor="seq-sev">
                                <SeveritySelect id="seq-sev" value={draft.severity} onChange={(v) => set('severity', v)} />
                            </Field>
                            <Field label={t('sequences.common.description')} htmlFor="seq-desc" optional className="sm:col-span-2">
                                <Textarea id="seq-desc" rows={2} value={draft.description} onChange={(e) => set('description', e.target.value)} />
                            </Field>
                        </div>
                        <FormSection title={t('sequences.seq.steps')} hint={t('sequences.seq.steps_hint')}>
                            <ol>
                                {draft.steps.map((s, i) => (
                                    <StepEditor key={i} step={s} index={i} onChange={(x) => setStep(i, x)}
                                        onRemove={() => set('steps', draft.steps.filter((_, j) => j !== i))} />
                                ))}
                            </ol>
                            <AddRow onClick={() => set('steps', [...draft.steps, newStep()])}>{t('sequences.seq.add_step')}</AddRow>
                        </FormSection>
                        <FormSection title={t('sequences.seq.abort_writes')} hint={t('sequences.seq.abort_writes_hint')}>
                            <WritesEditor value={draft.abort_writes} onChange={(w) => set('abort_writes', w)} addLabel={t('sequences.seq.add_write')} />
                        </FormSection>
                        <FormSection title={t('sequences.common.behaviour')}>
                            <Field label={t('sequences.seq.on_restart')} htmlFor="seq-restart">
                                <NativeSelect id="seq-restart" className="w-full sm:w-64" value={draft.on_restart} onChange={(e) => set('on_restart', e.target.value as OnRestart)}>
                                    {(['hold', 'resume', 'abort'] as const).map((o) => <option key={o} value={o}>{t(`sequences.seq.on_restart_${o}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <SwitchLine checked={draft.allow_concurrent} onChange={(v) => set('allow_concurrent', v)}>{t('sequences.seq.allow_concurrent')}</SwitchLine>
                            <SwitchLine checked={draft.enabled} onChange={(v) => set('enabled', v)}>{t('sequences.common.enabled')}</SwitchLine>
                        </FormSection>
                    </div>
                    <DialogFooter>
                        <MissingNote fields={[!draft.name && t('sequences.common.name'), draft.steps.length === 0 && t('sequences.seq.one_step')]} />
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('sequences.common.cancel')}</Button>
                        <Button onClick={() => save.mutate()} disabled={save.isPending || !draft.name || draft.steps.length === 0}>{t('sequences.seq.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

export default SequencesPage;
