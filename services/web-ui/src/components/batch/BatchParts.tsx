// Pieces the batch pages and the operator panel share: the state badge, the
// command buttons, the live procedure with its phases, the operator's
// confirmation of a phase.
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, Loader2 } from '@/components/icons';

import { batchApi, type Batch, type BatchCommand, type BatchState, type PhaseRun } from '@/api/batch';
import { STATE_TONE, COMMAND_STYLE, groupPhases, orderedCommands, stagesOf, timerProgress } from '@/lib/batch';
import { formatDuration } from '@/lib/mes';
import type { StatusTone } from '@/lib/status';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { RangeBar } from '@/components/ui/range-bar';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { BIG } from '@/components/mes/WorkPanel';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { batchFormula, conditionText, endText, outOf, rangeText, recordOf, unreadable, type Formula } from './text';
import { ValueText } from './NumInput';

// Finished well is a lamp and plain words, not something that asks for anybody.
const toneOf = (s: BatchState): StatusTone => (s === 'complete' ? 'good' : STATE_TONE[s]);

export function BatchStateBadge({ state }: { state: BatchState }) {
    const { t } = useTranslation();
    return <ToneBadge tone={toneOf(state)} pulse={state === 'stopping' || state === 'aborting'}>{t(`batch.state.${state}`)}</ToneBadge>;
}

/** The commands the batch accepts now, with a confirmation (and a reason)
 * for those that change the plant's course. A signature, when the
 * organization wants one, is asked by the API client. */
export function CommandBar({ batch, size = 'default', onDone, disabled }: {
    batch: Batch; size?: 'default' | 'lg'; onDone?: (b: Batch) => void; disabled?: boolean;
}) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [asking, setAsking] = useState<BatchCommand | null>(null);
    const [reason, setReason] = useState('');
    const run = useMutation({
        mutationFn: ({ c, r }: { c: BatchCommand; r: string }) => batchApi.command(batch.id, c, r),
        onSuccess: (b, { c }) => {
            setAsking(null);
            setReason('');
            qc.invalidateQueries({ queryKey: ['batch'] });
            qc.invalidateQueries({ queryKey: ['batches'] });
            qc.invalidateQueries({ queryKey: ['mes-panel'] });
            showApiSuccess(t('batch.command_done', { command: t(`batch.command.${c}`), code: b.code }));
            onDone?.(b);
        },
        onError: (e) => showApiError(e, t('batch.command_failed')),
    });
    const cmds = orderedCommands(batch.allowed ?? []);
    if (cmds.length === 0) return null;
    const click = (c: BatchCommand) => {
        if (COMMAND_STYLE[c].confirm) setAsking(c);
        else run.mutate({ c, r: '' });
    };
    const style = asking ? COMMAND_STYLE[asking] : null;
    return (
        <>
            <div className={cn('flex flex-wrap gap-2', size === 'lg' && 'gap-3 max-sm:grid max-sm:w-full max-sm:grid-cols-2')}>
                {cmds.map((c) => {
                    // Ending the batch for good is written in red and drawn last, not the brightest button of the bar.
                    const red = COMMAND_STYLE[c].variant === 'destructive';
                    return (
                        <Button key={c} variant={red ? 'outline' : COMMAND_STYLE[c].variant} className={cn(size === 'lg' && BIG, red && 'text-destructive hover:text-destructive')}
                            disabled={disabled || run.isPending} onClick={() => click(c)} data-testid={`cmd-${c}`}>
                            {t(`batch.command.${c}`)}
                        </Button>
                    );
                })}
            </div>
            <Dialog open={!!asking} onOpenChange={(o) => { if (!o) setAsking(null); }}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader>
                        <DialogTitle>{asking && t('batch.confirm_command_title', { command: t(`batch.command.${asking}`), code: batch.code })}</DialogTitle>
                        <DialogDescription>{asking && t(`batch.command_help.${asking}`)}</DialogDescription>
                    </DialogHeader>
                    {style?.reason && (
                        <Field label={t('batch.reason')} htmlFor="cmd-reason" hint={t('batch.reason_hint')}>
                            <Textarea id="cmd-reason" rows={2} value={reason} onChange={(e) => setReason(e.target.value)} />
                        </Field>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setAsking(null)}>{t(asking === 'abort' ? 'batch.abort_no' : 'common.cancel')}</Button>
                        <Button variant={style?.variant === 'destructive' ? 'destructive' : 'default'} disabled={run.isPending}
                            onClick={() => asking && run.mutate({ c: asking, r: reason.trim() })}>
                            {run.isPending && <Loader2 className="size-4 animate-spin" aria-hidden />}
                            {/* "Abort" and "Cancel" are one word in some languages: here each button says which it is. */}
                            {asking && t(asking === 'abort' ? 'batch.abort_yes' : `batch.command.${asking}`)}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}

const LAMP: Record<StatusTone, string> = {
    good: 'bg-signal-good', warning: 'bg-signal-warning', critical: 'bg-signal-critical', info: 'bg-signal-info', neutral: 'bg-signal-neutral',
};

/** Done, to do, or lit in the colour of its state. */
function Mark({ p }: { p: PhaseRun }) {
    if (p.state === 'complete') return <Check className="size-5 text-muted-foreground" aria-hidden />;
    return <span aria-hidden className={cn('m-1 block size-3 rounded-full', p.state === 'idle' ? 'border-2 border-input' : LAMP[p.waiting ? 'info' : toneOf(p.state)])} />;
}

/** What is wrong with a phase, or slow: nothing in the normal case. */
export function PhaseNotes({ p }: { p: PhaseRun }) {
    const { t } = useTranslation();
    return (
        <>
            {p.download === 'sending' && <p className="flex items-center gap-1.5 text-muted-foreground"><Loader2 className="size-4 animate-spin" aria-hidden />{t('batch.downloading')}</p>}
            {p.download === 'failed' && <p className="font-medium text-status-critical">{t('batch.download_failed')}</p>}
            {p.timed_out && <p className="font-medium text-status-warning">{t('batch.timed_out')}</p>}
        </>
    );
}

/** A phase as a line of the procedure: its mark, how it ends, what was recorded, how long, its state. */
function PhaseRow({ p, batch, formula, params, beside, compact, onConfirm }: {
    p: PhaseRun; batch: Batch; formula: Formula; params: Record<string, string>;
    /** The phase it runs alongside of. */
    beside?: string;
    compact?: boolean; onConfirm?: (p: PhaseRun) => void;
}) {
    const { t } = useTranslation();
    const now = p.state !== 'idle' && p.state !== 'complete';
    const c = p.definition.complete;
    const prog = now ? timerProgress(p, params) : null;
    const records = Object.keys(p.records ?? {});
    const confirm = p.waiting && onConfirm && (batch.status === 'running' || batch.status === 'paused') ? (
        <Button size={compact ? 'default' : 'sm'} variant={compact ? 'default' : 'outline'} className={compact ? cn(BIG, 'col-span-2 col-start-2 mt-2 w-full') : 'mt-1'}
            onClick={() => onConfirm(p)} data-testid={`confirm-${p.key}`}>{t('batch.confirm_phase')}</Button>
    ) : null;
    return (
        <li data-testid={`phase-${p.key}`} data-state={p.state} aria-current={now ? 'step' : undefined}
            className={cn('grid grid-cols-[1.25rem_minmax(0,1fr)_auto] items-start gap-x-3 px-4 py-3 text-sm', now && 'bg-muted/60',
                compact ? 'text-base' : 'lg:grid-cols-[1.25rem_minmax(0,1fr)_minmax(0,18rem)_6rem_7.5rem]')}>
            <Mark p={p} />
            <div className="min-w-0 space-y-1">
                <p className={cn(p.state === 'idle' ? '' : 'font-medium', now && 'text-base font-semibold', compact && now && 'text-xl')}>{p.name}</p>
                {beside && <p className="text-xs text-muted-foreground">{t('batch.with_phase', { phase: beside })}</p>}
                {p.waiting
                    ? (c.prompt || p.definition.instructions) && <p className={cn(compact && 'text-lg')}>{c.prompt || p.definition.instructions}</p>
                    : !compact && p.state !== 'complete' && <p className="text-muted-foreground">{endText(t, p.definition, formula)}</p>}
                {p.state === 'idle' && p.definition.condition && !compact && (
                    <p className="text-muted-foreground">{t('batch.how.start', { condition: conditionText(p.definition.condition, formula) })}</p>
                )}
                {now && !compact && p.definition.instructions && (!p.waiting || c.prompt) && (
                    <p className="whitespace-pre-line text-muted-foreground">{p.definition.instructions}</p>
                )}
                <PhaseNotes p={p} />
                {prog !== null && <RangeBar value={prog} label={t('batch.timer')} className="max-w-sm" />}
                {!compact && confirm}
            </div>
            <div className={cn('text-right', !compact && 'lg:order-3')}>
                {p.waiting ? <ToneBadge tone="info">{t('batch.to_confirm')}</ToneBadge>
                    : <ToneBadge tone={toneOf(p.state)} className={cn((p.state === 'idle' || p.state === 'complete') && 'sr-only')}>{t(`batch.phase_state.${p.state}`)}</ToneBadge>}
            </div>
            <dl className={cn('min-w-0 space-y-0.5 max-lg:empty:hidden', compact ? 'col-span-2 col-start-2 empty:hidden' : 'max-lg:col-span-2 max-lg:col-start-2 max-lg:mt-1 lg:order-1')}>
                {records.map((k) => {
                    const r = recordOf(p, k);
                    return (
                        <div key={k}>
                            <dt className="inline text-muted-foreground">{r.name} </dt>
                            <dd className={cn('inline font-medium', r.out && 'text-status-warning')}>{r.text}{r.out && `, ${t('batch.out_of_range')}`}</dd>
                        </div>
                    );
                })}
                {p.confirmed_by && !compact && <div className="text-xs text-muted-foreground">{t('batch.confirmed_by', { who: p.confirmed_by })}</div>}
            </dl>
            {!compact && (
                <p className={cn('whitespace-nowrap text-muted-foreground max-lg:col-start-2 max-lg:empty:hidden lg:order-2 lg:text-right', now && 'max-lg:hidden')}>
                    {p.state !== 'idle' && (p.elapsed > 0 || p.ended_at) && formatDuration(p.elapsed ?? p.run_seconds)}
                </p>
            )}
            {compact && confirm}
        </li>
    );
}

/** The procedure of a batch, live, read from top to bottom: unit procedures,
 * operations in order, their phases. */
export function ProcedureView({ batch, onConfirm, onlyUnit, compact }: {
    batch: Batch; onConfirm?: (p: PhaseRun) => void; onlyUnit?: number; compact?: boolean;
}) {
    const params = Object.fromEntries((batch.parameters ?? []).map((p) => [p.key, p.value]));
    const formula = batchFormula(batch);
    const groups = groupPhases(batch.phases ?? []).filter((u) => !onlyUnit || batch.units[u.key] === onlyUnit);
    return (
        <div className={compact ? 'divide-y' : 'space-y-4'}>
            {groups.map((up) => (
                <section key={up.key} className={cn(!compact && 'overflow-hidden rounded-lg border bg-card')} aria-label={up.name}>
                    {!compact && (
                        <h3 className="flex flex-wrap items-baseline justify-between gap-x-4 px-4 py-3 text-base font-semibold">
                            {up.name}
                            <span className="text-sm font-normal text-muted-foreground">{batch.unit_names[up.key] ?? up.unit}</span>
                        </h3>
                    )}
                    <ol className={compact ? 'divide-y' : ''}>
                        {up.ops.map((op) => (
                            <li key={op.key}>
                                <h4 className={cn('border-y bg-muted/70 px-4 py-1.5 text-xs font-semibold text-muted-foreground', compact && 'border-t-0 text-sm')}>{op.name}</h4>
                                <ol className="divide-y">
                                    {stagesOf(op.phases.map((p) => ({ ...p, parallel: p.definition.parallel }))).flatMap((stage) =>
                                        stage.map((p, i) => (
                                            <PhaseRow key={p.key} p={p} batch={batch} formula={formula} params={params} beside={i > 0 ? stage[0].name : undefined}
                                                onConfirm={onConfirm} compact={compact} />
                                        )))}
                                </ol>
                            </li>
                        ))}
                    </ol>
                </section>
            ))}
        </div>
    );
}

/** The operator confirms a phase: the values it records, a note. */
export function ConfirmDialog({ batch, phase, onClose }: { batch: Batch; phase: PhaseRun | null; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [values, setValues] = useState<Record<string, string>>({});
    const [comment, setComment] = useState('');
    const go = useMutation({
        mutationFn: () => batchApi.confirm(batch.id, phase?.key ?? '', values, comment.trim()),
        onSuccess: (b) => {
            qc.invalidateQueries({ queryKey: ['batch'] });
            qc.invalidateQueries({ queryKey: ['batches'] });
            qc.invalidateQueries({ queryKey: ['mes-panel'] });
            const dev = (b.open_deviations ?? 0) > (batch.open_deviations ?? 0);
            showApiSuccess(t('batch.confirmed', { phase: phase?.name }), dev ? t('batch.confirmed_deviation') : undefined);
            setValues({});
            setComment('');
            onClose();
        },
        onError: (e) => showApiError(e, t('batch.confirm_failed')),
    });
    if (!phase) return null;
    const fields = phase.definition.record ?? [];
    const missing = unreadable(values) || fields.some((f) => f.required && !(values[f.key] ?? '').trim());
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="sm:max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('batch.confirm_title', { phase: phase.name })}</DialogTitle>
                    <DialogDescription>{phase.definition.complete.prompt || phase.definition.instructions || t('batch.confirm_help')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (!missing) go.mutate(); }}>
                    {fields.length > 0 && (
                        <div className={cn('grid gap-4', fields.length > 1 && 'sm:grid-cols-2')}>
                            {fields.map((f) => {
                                const v = values[f.key] ?? '';
                                const range = rangeText(t, f.min, f.max, f.unit);
                                const out = outOf(v, f.min, f.max);
                                return (
                                    <Field key={f.key} htmlFor={`rec-${f.key}`} optional={!f.required}
                                        label={<>{f.name}{f.unit && <span className="font-normal text-muted-foreground"> ({f.unit})</span>}</>}
                                        error={unreadable(v) && t('tags.problem.bad_number')}
                                        hint={out ? <span className="font-medium text-status-warning">{range}, {t('batch.out_of_limits')}</span> : range}>
                                        <ValueText id={`rec-${f.key}`} className="h-12 text-lg max-sm:h-12 max-sm:text-lg" inputMode={range ? 'decimal' : 'text'} value={v}
                                            onChange={(x) => setValues((s) => ({ ...s, [f.key]: x }))} />
                                    </Field>
                                );
                            })}
                        </div>
                    )}
                    <Field label={t('batch.comment')} htmlFor="rec-comment" optional>
                        <Textarea id="rec-comment" rows={2} value={comment} onChange={(e) => setComment(e.target.value)} />
                    </Field>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={missing || go.isPending}>{go.isPending && <Loader2 className="size-4 animate-spin" aria-hidden />}{t('batch.confirm_phase')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
