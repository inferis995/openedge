// Pieces the batch pages and the operator panel share: the state badge, the
// command buttons, the live procedure with its phases, the operator's
// confirmation of a phase.
import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, CircleDashed, Clock, Download, Gauge, Hand, Loader2, PenLine, TimerReset, TriangleAlert } from '@/components/icons';

import { batchApi, type Batch, type BatchCommand, type BatchState, type PhaseRun } from '@/api/batch';
import { STATE_CARD, STATE_TONE, COMMAND_STYLE, groupPhases, orderedCommands, stagesOf, timerProgress, fmtSeconds } from '@/lib/batch';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';

export function BatchStateBadge({ state }: { state: BatchState }) {
    const { t } = useTranslation();
    return <ToneBadge tone={STATE_TONE[state]} pulse={state === 'running' || state === 'stopping' || state === 'aborting'}>{t(`batch.state.${state}`)}</ToneBadge>;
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
    const big = size === 'lg' ? 'h-14 min-w-28 px-5 text-lg' : '';
    const click = (c: BatchCommand) => {
        if (COMMAND_STYLE[c].confirm) setAsking(c);
        else run.mutate({ c, r: '' });
    };
    const style = asking ? COMMAND_STYLE[asking] : null;
    return (
        <>
            <div className="flex flex-wrap gap-2">
                {cmds.map((c) => (
                    <Button key={c} size={size === 'lg' ? 'lg' : 'default'} variant={COMMAND_STYLE[c].variant} className={big}
                        disabled={disabled || run.isPending} onClick={() => click(c)} data-testid={`cmd-${c}`}>
                        {t(`batch.command.${c}`)}
                    </Button>
                ))}
            </div>
            <Dialog open={!!asking} onOpenChange={(o) => { if (!o) setAsking(null); }}>
                <DialogContent className="sm:max-w-md">
                    <DialogHeader>
                        <DialogTitle>{asking && t('batch.confirm_command_title', { command: t(`batch.command.${asking}`), code: batch.code })}</DialogTitle>
                        <DialogDescription>{asking && t(`batch.command_help.${asking}`)}</DialogDescription>
                    </DialogHeader>
                    {style?.reason && (
                        <div className="grid gap-1">
                            <Label htmlFor="cmd-reason">{t('batch.reason')}</Label>
                            <Textarea id="cmd-reason" rows={2} value={reason} onChange={(e) => setReason(e.target.value)} placeholder={t('batch.reason_hint')} />
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setAsking(null)}>{t('common.cancel')}</Button>
                        <Button variant={style?.variant === 'destructive' ? 'destructive' : 'default'} disabled={run.isPending}
                            onClick={() => asking && run.mutate({ c: asking, r: reason.trim() })}>
                            {run.isPending && <Loader2 className="mr-2 size-4 animate-spin" />}
                            {asking && t(`batch.command.${asking}`)}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </>
    );
}

function PhaseIcon({ p }: { p: PhaseRun }) {
    const cls = 'size-4 shrink-0';
    if (p.state === 'complete') return <CheckCircle2 className={cn(cls, 'text-status-good')} aria-hidden />;
    if (p.state === 'idle') return <CircleDashed className={cn(cls, 'text-muted-foreground')} aria-hidden />;
    switch (p.definition.complete.mode) {
        case 'confirm': return <Hand className={cls} aria-hidden />;
        case 'timer': return <TimerReset className={cls} aria-hidden />;
        case 'tag': return <Gauge className={cls} aria-hidden />;
        default: return <Download className={cls} aria-hidden />;
    }
}

/** A phase as a card: its state colour, what it waits for, its timer. */
export function PhaseCard({ p, batch, params, compact, onConfirm }: {
    p: PhaseRun; batch: Batch; params: Record<string, string>; compact?: boolean; onConfirm?: (p: PhaseRun) => void;
}) {
    const { t } = useTranslation();
    const prog = timerProgress(p, params);
    const c = p.definition.complete;
    return (
        <div className={cn('min-w-0 flex-1 rounded-lg border-2 p-3 transition-colors', STATE_CARD[p.state], p.waiting && 'ring-2 ring-primary/60')}
            data-testid={`phase-${p.key}`} data-state={p.state}>
            <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                    <div className="flex items-center gap-1.5 font-medium">
                        <PhaseIcon p={p} />
                        <span className="truncate">{p.name}</span>
                    </div>
                    {!compact && <div className="text-xs text-muted-foreground">{t(`batch.mode.${c.mode}`)}{c.mode === 'tag' && c.condition ? ` · ${c.condition.tag ?? c.condition.tag_id} ${c.condition.op} ${c.condition.value}` : ''}</div>}
                </div>
                <BatchStateBadge state={p.state} />
            </div>
            {p.download === 'sending' && <p className="mt-2 flex items-center gap-1 text-xs text-muted-foreground"><Loader2 className="size-3 animate-spin" />{t('batch.downloading')}</p>}
            {p.download === 'failed' && <p className="mt-2 flex items-center gap-1 text-xs text-status-critical"><TriangleAlert className="size-3" />{t('batch.download_failed')}</p>}
            {p.timed_out && <p className="mt-2 flex items-center gap-1 text-xs text-status-warning"><Clock className="size-3" />{t('batch.timed_out')}</p>}
            {prog !== null && (
                <div className="mt-2 h-1.5 w-full rounded bg-muted" aria-label={t('batch.timer')}>
                    <div className="h-1.5 rounded bg-primary transition-all" style={{ width: `${prog}%` }} />
                </div>
            )}
            {p.state !== 'idle' && !compact && (p.elapsed > 0 || p.ended_at) && (
                <p className="mt-1 text-xs tabular-nums text-muted-foreground">{fmtSeconds(p.elapsed ?? p.run_seconds)}</p>
            )}
            {Object.keys(p.records ?? {}).length > 0 && (
                <p className="mt-1 text-xs">{Object.entries(p.records).map(([k, v]) => `${p.definition.record?.find((r) => r.key === k)?.name ?? k}: ${v}`).join(' · ')}
                    {p.confirmed_by && <span className="text-muted-foreground"> — {p.confirmed_by}</span>}</p>
            )}
            {p.waiting && (
                <div className="mt-2 space-y-2 rounded-md bg-primary/5 p-2">
                    {(c.prompt || p.definition.instructions) && <p className="text-sm">{c.prompt || p.definition.instructions}</p>}
                    {onConfirm && (batch.status === 'running' || batch.status === 'paused') && (
                        <Button size={compact ? 'lg' : 'sm'} className={cn('w-full', compact && 'h-14 text-lg')} onClick={() => onConfirm(p)} data-testid={`confirm-${p.key}`}>
                            <PenLine className="mr-2 size-4" />{t('batch.confirm_phase')}
                        </Button>
                    )}
                </div>
            )}
            {!p.waiting && p.state === 'running' && p.definition.instructions && !compact && (
                <p className="mt-2 whitespace-pre-line text-xs text-muted-foreground">{p.definition.instructions}</p>
            )}
        </div>
    );
}

/** The procedure of a batch, live: unit procedures, operations in order,
 * the phases of each stage side by side. */
export function ProcedureView({ batch, onConfirm, onlyUnit, compact }: {
    batch: Batch; onConfirm?: (p: PhaseRun) => void; onlyUnit?: number; compact?: boolean;
}) {
    const { t } = useTranslation();
    const params = Object.fromEntries((batch.parameters ?? []).map((p) => [p.key, p.value]));
    const groups = groupPhases(batch.phases ?? []).filter((u) => !onlyUnit || batch.units[u.key] === onlyUnit);
    return (
        <div className="space-y-4">
            {groups.map((up) => (
                <section key={up.key} className="rounded-lg border bg-card p-3 sm:p-4" aria-label={up.name}>
                    <h3 className="mb-3 flex flex-wrap items-baseline gap-2 font-semibold">
                        {up.name}
                        <span className="text-sm font-normal text-muted-foreground">{t('batch.unit')}: {batch.unit_names[up.key] ?? up.unit ?? '—'}</span>
                    </h3>
                    <ol className="space-y-3">
                        {up.ops.map((op) => (
                            <li key={op.key} className="space-y-2">
                                <div className="text-sm font-medium text-muted-foreground">{op.name}</div>
                                <div className="space-y-2">
                                    {stagesOf(op.phases.map((p) => ({ ...p, parallel: p.definition.parallel }))).map((stage, i) => (
                                        <div key={i} className={cn('flex flex-col gap-2', stage.length > 1 && 'sm:flex-row')}>
                                            {stage.map((p) => <PhaseCard key={p.key} p={p} batch={batch} params={params} onConfirm={onConfirm} compact={compact} />)}
                                        </div>
                                    ))}
                                </div>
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
    const missing = fields.some((f) => f.required && !(values[f.key] ?? '').trim());
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="sm:max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('batch.confirm_title', { phase: phase.name })}</DialogTitle>
                    <DialogDescription>{phase.definition.complete.prompt || phase.definition.instructions || t('batch.confirm_help')}</DialogDescription>
                </DialogHeader>
                <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (!missing) go.mutate(); }}>
                    {fields.map((f) => {
                        const v = values[f.key] ?? '';
                        const n = Number(v);
                        const out = v !== '' && !Number.isNaN(n) && ((f.min != null && n < f.min) || (f.max != null && n > f.max));
                        return (
                            <div key={f.key} className="grid gap-1">
                                <Label htmlFor={`rec-${f.key}`}>{f.name}{f.unit ? ` (${f.unit})` : ''}{f.required ? ' *' : ''}</Label>
                                <Input id={`rec-${f.key}`} className="h-12 text-lg" inputMode={f.min != null || f.max != null ? 'decimal' : 'text'} value={v}
                                    onChange={(e) => setValues((s) => ({ ...s, [f.key]: e.target.value }))} />
                                {(f.min != null || f.max != null) && (
                                    <p className={cn('text-xs', out ? 'font-medium text-status-warning' : 'text-muted-foreground')}>
                                        {t('batch.limits', { min: f.min ?? '—', max: f.max ?? '—' })}{out ? ` — ${t('batch.out_of_limits')}` : ''}
                                    </p>
                                )}
                            </div>
                        );
                    })}
                    <div className="grid gap-1">
                        <Label htmlFor="rec-comment">{t('batch.comment')}</Label>
                        <Textarea id="rec-comment" rows={2} value={comment} onChange={(e) => setComment(e.target.value)} />
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={missing || go.isPending}>{go.isPending && <Loader2 className="mr-2 size-4 animate-spin" />}{t('batch.confirm_phase')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
