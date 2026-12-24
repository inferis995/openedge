import { useEffect, useState } from 'react';
import { useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, CheckCircle2, Circle, CircleDot, Pause, Play, Square, XCircle } from '@/components/icons';

import { formatDuration, RunCommand, sequencesApi, StepStatus } from '@/api/sequences';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useCan } from '@/components/batch/useCan';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { NotSafetyBanner } from '@/components/sequences/common';
import { useTagInfo } from '@/components/sequences/useTagInfo';
import { formatTime, RUN_TONE } from '@/lib/sequences';
import { cn } from '@/lib/utils';

function StepIcon({ status }: { status: StepStatus }) {
    switch (status) {
        case 'done': return <CheckCircle2 size={20} className="text-signal-good" />;
        case 'running': return <CircleDot size={20} className="text-signal-info" />;
        case 'failed': case 'timeout': return <XCircle size={20} className="text-signal-critical" />;
        default: return <Circle size={20} className="text-signal-neutral" />;
    }
}

const span = (fromIso: string, to: number) => formatDuration(Math.max(0, Math.round((to - Date.parse(fromIso)) / 1000) * 1000));

/** A run of a sequence, live: each step, its phase, writes and timing; the
 * commands; the log. */
const SequenceRunPage = () => {
    const { t, i18n } = useTranslation();
    const { id } = useParams();
    const qc = useQueryClient();
    const canOperate = useCan('can_write_tags');
    const tag = useTagInfo();
    const runId = Number(id);
    const { data: run, isLoading, error, refetch } = useQuery({
        queryKey: ['sequence-run', runId], queryFn: () => sequencesApi.run(runId), enabled: runId > 0,
        refetchInterval: (q) => (q.state.data && ['completed', 'aborted', 'failed'].includes(q.state.data.status) ? false : 1000),
    });
    const command = useMutation({
        mutationFn: (c: RunCommand) => sequencesApi.command(runId, c),
        onSuccess: () => void qc.invalidateQueries({ queryKey: ['sequence-run', runId] }),
        onError: (e) => showApiError(e),
    });
    const live = run?.status === 'running' || run?.status === 'held';
    const [now, setNow] = useState(() => Date.now());
    useEffect(() => {
        if (!live) return;
        const timer = setInterval(() => setNow(Date.now()), 1000);
        return () => clearInterval(timer);
    }, [live]);

    const crumbs = [{ label: t('sequences.seq.title'), to: '/sequences' }];
    if (isLoading) return <PageSkeleton />;
    if (error || !run) {
        return (
            <div className="space-y-6">
                <PageHeader breadcrumbs={crumbs} title={t('sequences.run.one', { id: runId || '' })} />
                <ErrorState title={t('sequences.run.load_failed')} error={error} onRetry={() => void refetch()} />
            </div>
        );
    }

    const current = run.definition.steps[run.step];
    const time = (iso: string | null | undefined) => (iso ? new Date(iso).toLocaleTimeString(i18n.language) : '');
    const waiting = run.status === 'running' && run.phase === 'confirm' && !!current;
    /** A condition as people read it: the tags by name. */
    const named = (expr: string) => expr.replace(/\bt(\d+)\b/g, (_, id: string) => tag.name(Number(id)));
    const reason = (r: string) => {
        if (r === 'operator') return t('sequences.run.by_operator');
        const late = /^step "(.*)": "(.*)" not true within (\S+)$/.exec(r);
        if (late) return t('sequences.run.not_true', { step: late[1], cond: named(late[2]), time: late[3] });
        const refused = /^step "(.*)": write refused: (.*)$/.exec(r);
        return refused ? t('sequences.run.refused', { step: refused[1], why: refused[2] }) : r;
    };
    // The engine writes its log in English: what is only a count or who did it is said again here.
    const logDetail = (d: string) => {
        const counts = d.match(/^(\d+) written, (\d+) refused$/);
        if (counts) return t('sequences.run.counts', { written: counts[1], refused: counts[2] });
        if (d.startsWith('api:user')) return t('sequences.run.by_operator');
        if (d.startsWith('rule')) return t('sequences.run.by_rule');
        return reason(d);
    };
    const askAbort = async () => {
        if (await confirmAction({
            title: t('sequences.seq.abort_confirm', { name: run.definition.name }), description: t('sequences.seq.abort_confirm_desc'),
            confirmLabel: t('sequences.seq.abort'), destructive: true,
        })) command.mutate('abort');
    };
    return (
        <div className="space-y-6">
            <PageHeader breadcrumbs={crumbs} title={run.definition.name}
                actions={canOperate && live ? (<>
                    <Button variant="outline" disabled={command.isPending} onClick={() => void askAbort()}><Square size={16} />{t('sequences.run.abort')}</Button>
                    {run.status === 'running' && <Button variant="outline" onClick={() => command.mutate('hold')} disabled={command.isPending}>
                        <Pause size={16} />{t('sequences.run.hold')}</Button>}
                    {run.status === 'held' && <Button onClick={() => command.mutate('resume')} disabled={command.isPending}>
                        <Play size={16} />{t('sequences.run.resume')}</Button>}
                </>) : undefined}>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 pt-1 text-sm text-muted-foreground">
                    <StatusBadge tone={RUN_TONE[run.status]} pulse={run.status === 'running'}>{t(`sequences.run.status.${run.status}`)}</StatusBadge>
                    <span>{t('sequences.run.one', { id: run.id })}</span>
                    <span>{t('sequences.run.started')} {formatTime(run.started_at, i18n.language)}</span>
                    <span>{t('sequences.run.lasts', { d: span(run.started_at, run.ended_at ? Date.parse(run.ended_at) : now) })}</span>
                </div>
            </PageHeader>

            {/* What stops the run and waits for a person, before anything else. */}
            {waiting && (
                <Alert variant="info" className="px-4 py-4">
                    <CircleDot aria-hidden />
                    <div className="flex flex-wrap items-center justify-between gap-4">
                        <div className="min-w-0">
                            <AlertTitle className="text-base">{current.confirm_message || t('sequences.run.waiting_confirm')}</AlertTitle>
                            <AlertDescription className="text-muted-foreground">
                                {current.confirm_message ? t('sequences.run.waiting_step', { n: run.step + 1, name: current.name }) : `${run.step + 1}. ${current.name}`}
                            </AlertDescription>
                        </div>
                        {canOperate && (
                            <Button size="lg" onClick={() => command.mutate('confirm')} disabled={command.isPending} className="max-sm:w-full">
                                <Check size={18} />{t('sequences.run.confirm')}
                            </Button>
                        )}
                    </div>
                </Alert>
            )}
            {run.status === 'held' && run.held_reason && (
                <Alert variant="warning"><Pause aria-hidden /><AlertDescription>{t('sequences.run.held', { reason: reason(run.held_reason) })}</AlertDescription></Alert>
            )}
            {run.end_reason && (
                <Alert variant={run.status === 'failed' ? 'destructive' : 'default'}>
                    <XCircle aria-hidden /><AlertDescription>{t('sequences.run.ended', { reason: reason(run.end_reason) })}</AlertDescription>
                </Alert>
            )}

            <ol className="overflow-hidden rounded-lg border bg-card">
                {run.steps.map((s, i) => {
                    const def = run.definition.steps[i];
                    const isCurrent = live && i === run.step;
                    return (
                        <li key={i} aria-current={isCurrent ? 'step' : undefined}
                            className={cn('flex gap-3 border-b border-l-4 border-l-transparent px-4 py-3 last:border-b-0', isCurrent && 'border-l-signal-info bg-muted/50')}>
                            <span className="mt-0.5 shrink-0"><StepIcon status={s.status} /></span>
                            <div className="min-w-0 flex-1">
                                <div className="flex flex-wrap items-baseline gap-x-3">
                                    <span className={cn('font-medium', s.status === 'pending' && 'text-muted-foreground')}>{i + 1}. {s.name}</span>
                                    <span className={cn('text-sm', s.status === 'failed' || s.status === 'timeout' ? 'font-medium text-status-critical' : 'text-muted-foreground')}>
                                        {isCurrent && run.phase
                                            ? `${t(`sequences.run.phase.${run.phase}`)}, ${span(run.phase_since, now)}`
                                            : t(`sequences.run.step_status.${s.status}`)}
                                    </span>
                                    {s.started_at && (
                                        <span className="ml-auto whitespace-nowrap text-sm text-muted-foreground" title={formatTime(s.started_at, i18n.language)}>
                                            {time(s.started_at)}{s.ended_at && ` (${span(s.started_at, Date.parse(s.ended_at))})`}
                                        </span>
                                    )}
                                </div>
                                <ul className="mt-0.5 text-sm text-muted-foreground">
                                    {def?.writes.map((w, j) => {
                                        const res = s.writes.find((x) => x.tag_id === w.tag_id);
                                        const bad = res && !res.ok;
                                        return (
                                            <li key={j} className={bad ? 'text-status-critical' : undefined}>
                                                {bad
                                                    ? t('sequences.run.write_failed', { tag: tag.name(w.tag_id), value: tag.value(w.tag_id, w.value), error: res.error ?? '' })
                                                    : t(res ? 'sequences.run.write_done' : 'sequences.run.write_todo', { tag: tag.name(w.tag_id), value: tag.value(w.tag_id, w.value) })}
                                            </li>
                                        );
                                    })}
                                    {!!def?.delay_ms && <li>{t('sequences.run.then_wait', { d: formatDuration(def.delay_ms) })}</li>}
                                    {def?.wait_until && <li>{t('sequences.seq.wait_until')} <span title={def.wait_until}>{named(def.wait_until)}</span></li>}
                                    {s.detail && !s.writes.some((x) => !x.ok) && <li className="break-words text-foreground">{reason(s.detail)}</li>}
                                </ul>
                            </div>
                        </li>
                    );
                })}
            </ol>

            {(run.log ?? []).length > 0 && (
                <section className="space-y-3">
                    <h2 className="text-base font-semibold">{t('sequences.common.log')}</h2>
                    <ol className="divide-y rounded-lg border bg-card">
                        {(run.log ?? []).map((ev) => (
                            <li key={ev.id} className="flex flex-wrap gap-x-4 px-4 py-2 text-sm">
                                <time dateTime={ev.at} title={formatTime(ev.at, i18n.language)} className="w-20 shrink-0 text-muted-foreground">{time(ev.at)}</time>
                                <span className="min-w-0 flex-1 sm:w-64 sm:flex-none">
                                    {ev.step >= 0 && <span className="text-muted-foreground">{t('sequences.run.step')} {ev.step + 1}: </span>}
                                    {t(`sequences.run.kind.${ev.kind}`, { defaultValue: ev.kind.replace(/_/g, ' ') })}
                                </span>
                                <span className="min-w-0 break-words text-muted-foreground max-sm:basis-full max-sm:pl-24 sm:flex-1">{logDetail(ev.detail)}</span>
                            </li>
                        ))}
                    </ol>
                </section>
            )}
            <NotSafetyBanner />
        </div>
    );
};

export default SequenceRunPage;
