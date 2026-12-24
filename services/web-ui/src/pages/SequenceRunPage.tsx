import { Link, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeft, CheckCircle2, Circle, CircleDot, ListOrdered, Pause, Play, Square, XCircle } from '@/components/icons';

import { RunCommand, sequencesApi, StepStatus } from '@/api/sequences';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useCan } from '@/components/batch/useCan';
import { Button } from '@/components/ui/button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { NotSafetyBanner } from '@/components/sequences/common';
import { formatTime, RUN_TONE, useTagNames } from '@/lib/sequences';
import type { StatusTone } from '@/lib/status';

const STEP_TONE: Record<StepStatus, StatusTone> = {
    pending: 'neutral', running: 'info', done: 'good', timeout: 'warning', failed: 'critical', aborted: 'neutral',
};

function StepIcon({ status }: { status: StepStatus }) {
    switch (status) {
        case 'done': return <CheckCircle2 size={18} className="text-status-good" />;
        case 'running': return <CircleDot size={18} className="animate-pulse text-status-info" />;
        case 'failed': case 'timeout': return <XCircle size={18} className="text-status-critical" />;
        default: return <Circle size={18} className="text-muted-foreground" />;
    }
}

/** A run of a sequence, live: each step, its phase, writes and timing; the
 * commands; the log. */
const SequenceRunPage = () => {
    const { t, i18n } = useTranslation();
    const { id } = useParams();
    const qc = useQueryClient();
    const canOperate = useCan('can_write_tags');
    const tagName = useTagNames();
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

    if (isLoading) return <PageSkeleton />;
    if (error || !run) return <ErrorState error={error} onRetry={() => void refetch()} />;

    const live = run.status === 'running' || run.status === 'held';
    const current = run.definition.steps[run.step];
    return (
        <div className="space-y-4">
            <PageHeader title={t('sequences.run.title', { id: run.id, name: run.definition.name })} icon={ListOrdered}
                secondaryActions={<Button variant="ghost" asChild><Link to="/sequences"><ArrowLeft size={16} className="mr-1" />{t('sequences.run.back')}</Link></Button>}>
                <div className="flex flex-wrap items-center gap-2 text-sm">
                    <StatusBadge tone={RUN_TONE[run.status]} pulse={run.status === 'running'}>{t(`sequences.run.status.${run.status}`)}</StatusBadge>
                    <span className="text-muted-foreground">{t('sequences.run.started')} {formatTime(run.started_at, i18n.language)} · {run.source}</span>
                    {run.ended_at && <span className="text-muted-foreground">{t('sequences.run.ended_at')} {formatTime(run.ended_at, i18n.language)}</span>}
                </div>
            </PageHeader>
            <NotSafetyBanner />
            {run.status === 'held' && run.held_reason && <p className="text-sm text-status-warning">{t('sequences.run.held', { reason: run.held_reason })}</p>}
            {run.end_reason && <p className="text-sm text-muted-foreground">{t('sequences.run.ended', { reason: run.end_reason })}</p>}
            {canOperate && live && (
                <div className="flex flex-wrap gap-2">
                    {run.status === 'running' && run.phase === 'confirm' && (
                        <Button onClick={() => command.mutate('confirm')} disabled={command.isPending}>
                            <CheckCircle2 size={16} className="mr-1" />{t('sequences.run.confirm')}</Button>
                    )}
                    {run.status === 'running' && <Button variant="outline" onClick={() => command.mutate('hold')} disabled={command.isPending}>
                        <Pause size={16} className="mr-1" />{t('sequences.run.hold')}</Button>}
                    {run.status === 'held' && <Button onClick={() => command.mutate('resume')} disabled={command.isPending}>
                        <Play size={16} className="mr-1" />{t('sequences.run.resume')}</Button>}
                    <Button variant="destructive" disabled={command.isPending} onClick={async () => {
                        if (await confirmAction({ title: t('sequences.seq.abort_confirm', { name: run.definition.name }), destructive: true })) command.mutate('abort');
                    }}><Square size={16} className="mr-1" />{t('sequences.run.abort')}</Button>
                </div>
            )}
            {run.status === 'running' && run.phase === 'confirm' && current && (
                <div className="rounded-md border border-status-info/30 bg-status-info/10 p-3 text-sm">
                    <div className="font-medium">{t('sequences.run.waiting_confirm')}</div>
                    {current.confirm_message && <div>{current.confirm_message}</div>}
                </div>
            )}
            <ol className="space-y-2">
                {run.steps.map((s, i) => {
                    const def = run.definition.steps[i];
                    const isCurrent = live && i === run.step;
                    return (
                        <li key={i} className={`rounded-md border p-3 ${isCurrent ? 'border-status-info/50 bg-status-info/5' : ''}`}>
                            <div className="flex flex-wrap items-center gap-2">
                                <StepIcon status={s.status} />
                                <span className="font-medium">{i + 1}. {s.name}</span>
                                <StatusBadge tone={STEP_TONE[s.status]}>{t(`sequences.run.step_status.${s.status}`)}</StatusBadge>
                                {isCurrent && run.phase && <span className="text-xs text-muted-foreground">{t(`sequences.run.phase.${run.phase}`)}</span>}
                                <span className="ml-auto text-xs text-muted-foreground">
                                    {formatTime(s.started_at, i18n.language)}{s.ended_at ? ` → ${formatTime(s.ended_at, i18n.language)}` : ''}
                                </span>
                            </div>
                            <div className="mt-1 grid gap-0.5 pl-7 text-xs text-muted-foreground">
                                {def?.writes.map((w, j) => {
                                    const res = s.writes.find((x) => x.tag_id === w.tag_id);
                                    return (
                                        <span key={j} className={res && !res.ok ? 'text-status-critical' : ''}>
                                            {tagName(w.tag_id)} ← {w.value}{res ? (res.ok ? ' ✓' : ` ✗ ${res.error ?? ''}`) : ''}
                                        </span>
                                    );
                                })}
                                {def?.wait_until && <span className="font-mono">{t('sequences.seq.wait_until')}: {def.wait_until}</span>}
                                {s.detail && <span>{s.detail}</span>}
                            </div>
                        </li>
                    );
                })}
            </ol>
            <h2 className="pt-2 text-lg font-semibold">{t('sequences.common.log')}</h2>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('sequences.common.at')}</TableHead><TableHead>{t('sequences.common.log')}</TableHead><TableHead>{t('sequences.common.detail')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {(run.log ?? []).map((ev) => (
                        <TableRow key={ev.id}>
                            <TableCell className="whitespace-nowrap text-xs">{formatTime(ev.at, i18n.language)}</TableCell>
                            <TableCell className="text-xs">{ev.step >= 0 ? `${ev.step + 1} · ` : ''}{ev.kind}</TableCell>
                            <TableCell className="text-xs">{ev.detail}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
};

export default SequenceRunPage;
