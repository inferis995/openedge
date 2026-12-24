// The head of a batch's page: the phase it is at, what it waits for and the
// one thing to press; next to it, how far it is and since when. Once ended,
// how it ended and whether its record can be released.
import type { ReactNode } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { batchApi, type Batch, type PhaseRun } from '@/api/batch';
import { FINAL, groupPhases, timerProgress } from '@/lib/batch';
import { formatDuration } from '@/lib/mes';
import { fmtWhen } from '@/lib/mesFormat';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { RangeBar } from '@/components/ui/range-bar';
import { PhaseNotes } from './BatchParts';
import { batchFormula, conditionText, type Formula } from './text';

export function BatchNow({ b, onConfirm, onDeviations, pdf }: {
    b: Batch; onConfirm: (p: PhaseRun) => void; onDeviations: () => void;
    /** The button that downloads the record, for a batch that has ended. */
    pdf: ReactNode;
}) {
    const { t } = useTranslation();
    const seconds = b.started_at ? ((b.ended_at ? new Date(b.ended_at) : new Date()).getTime() - new Date(b.started_at).getTime()) / 1000 : null;
    return (
        <section aria-labelledby="batch-now" className="rounded-lg border bg-card max-lg:divide-y lg:grid lg:grid-cols-[minmax(0,1fr)_22rem] lg:divide-x">
            <div className="p-4 sm:p-5">
                {(FINAL as string[]).includes(b.status) ? <Ended b={b} onDeviations={onDeviations} pdf={pdf} /> : <Current b={b} onConfirm={onConfirm} />}
            </div>
            <div className="px-4 py-3 sm:px-5">
                <div className="flex items-baseline justify-between gap-3 text-sm">
                    <span className="text-muted-foreground">{t('batch.progress')}</span>
                    <span className="font-medium">{t('batch.phases_of', { done: b.phases_done, total: b.phases_total })}</span>
                </div>
                <RangeBar value={b.progress} label={t('batch.progress')} className="mb-1 mt-2" />
                <DetailList>
                    <DetailItem label={t('batch.unit')}>{[...new Set(Object.values(b.unit_names))].join(', ')}</DetailItem>
                    <DetailItem label={t('batch.started')}>{b.started_at && <>{fmtWhen(b.started_at)}{b.started_by && <span className="block text-xs font-normal text-muted-foreground">{b.started_by}</span>}</>}</DetailItem>
                    {b.ended_at && <DetailItem label={t('batch.ended')}>{fmtWhen(b.ended_at)}</DetailItem>}
                    <DetailItem label={t('batch.duration')}>{seconds !== null && formatDuration(seconds)}</DetailItem>
                    <DetailItem label={t('batch.order')}>{b.order_code}</DetailItem>
                </DetailList>
            </div>
        </section>
    );
}

const Heading = ({ children }: { children: ReactNode }) => <h2 id="batch-now" className="text-sm text-muted-foreground">{children}</h2>;

function Current({ b, onConfirm }: { b: Batch; onConfirm: (p: PhaseRun) => void }) {
    const { t } = useTranslation();
    const formula = batchFormula(b);
    const phases = groupPhases(b.phases ?? []).flatMap((u) => u.ops.flatMap((o) => o.phases));
    const active = phases.filter((p) => p.state !== 'idle' && !(FINAL as string[]).includes(p.state));
    const done = new Set(phases.filter((p) => p.state === 'complete').map((p) => p.key));
    // Nothing running: the phases that are next, held back by their condition or by the batch not started.
    const list = active.length > 0 ? active : phases.filter((p) => p.state === 'idle' && (p.predecessors ?? []).every((k) => done.has(k)));
    const first = list.find((p) => p.waiting);
    // Between the last phase and the end of the batch.
    if (list.length === 0) return <h2 id="batch-now" className="text-2xl font-semibold leading-tight">{t(`batch.state.${b.status}`)}</h2>;
    return (
        <>
            <Heading>{t(active.length > 0 ? (b.status === 'held' ? 'batch.now.held' : 'batch.now.current') : b.status === 'idle' ? 'batch.now.first' : 'batch.now.next')}</Heading>
            <ul className="divide-y">
                {list.map((p) => (
                    <li key={p.key} className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 py-4 first:pt-1 last:pb-0">
                        <div className="min-w-0 grow basis-72 space-y-1">
                            <p className="text-2xl font-semibold leading-tight">{p.name}</p>
                            <p className="text-sm text-muted-foreground">{[p.op_name, b.unit_names[p.up_key] ?? p.asset_name].filter(Boolean).join(', ')}</p>
                            <div className="space-y-1 pt-2 text-base"><Waits p={p} b={b} formula={formula} /></div>
                        </div>
                        {p.waiting && (b.status === 'running' || b.status === 'paused') && (
                            <Button variant={p === first ? 'default' : 'outline'} className="h-12 px-8 text-base max-sm:w-full" onClick={() => onConfirm(p)}>{t('batch.confirm_phase')}</Button>
                        )}
                    </li>
                ))}
            </ul>
        </>
    );
}

/** What the phase waits for: the operator, a time, a tag, its parameters. */
function Waits({ p, b, formula }: { p: PhaseRun; b: Batch; formula: Formula }) {
    const { t } = useTranslation();
    const c = p.definition.complete;
    const running = p.state === 'running';
    if (p.state === 'idle') {
        return p.definition.condition ? <p>{t(b.status === 'idle' ? 'batch.how.start' : 'batch.now.waits_start', { condition: conditionText(p.definition.condition, formula) })}</p> : null;
    }
    const secs = c.mode === 'timer' ? Number(c.seconds_param ? formula[c.seconds_param]?.value : c.seconds) || 0 : 0;
    const prog = timerProgress(p, Object.fromEntries((b.parameters ?? []).map((x) => [x.key, x.value])));
    return (
        <>
            {p.waiting && <p>{c.prompt || p.definition.instructions || t('batch.now.waits_operator')}</p>}
            {running && !p.waiting && c.mode === 'tag' && c.condition && <p>{t('batch.now.waits_tag', { condition: conditionText(c.condition, formula) })}</p>}
            {prog !== null && (
                <div className="flex max-w-xl items-center gap-4">
                    <RangeBar value={prog} label={t('batch.timer')} className="h-3" />
                    <span className="shrink-0 font-medium">{t('batch.now.remaining', { time: formatDuration(Math.max(0, secs - (p.elapsed ?? p.run_seconds))) })}</span>
                </div>
            )}
            <PhaseNotes p={p} />
            {p.elapsed > 0 && prog === null && <p className="text-sm text-muted-foreground">{t(running ? 'batch.now.elapsed' : 'batch.now.ran', { time: formatDuration(p.elapsed) })}</p>}
        </>
    );
}

function Ended({ b, onDeviations, pdf }: { b: Batch; onDeviations: () => void; pdf: ReactNode }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const release = useMutation({
        mutationFn: () => batchApi.release(b.id, ''),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['batch'] }); showApiSuccess(t('batch.release_done')); },
        onError: (e) => showApiError(e, t('batch.release_failed')),
    });
    const open = b.open_deviations;
    return (
        <>
            <Heading>{t('batch.record')}</Heading>
            <div className="space-y-4 pt-1">
                <div className="space-y-1">
                    <p className="text-2xl font-semibold leading-tight">{t(b.released_at ? 'batch.released' : 'batch.now.to_release')}</p>
                    <p className="text-base">
                        {b.released_at ? t('batch.now.released', { who: b.released_by, at: fmtWhen(b.released_at) })
                            : open > 0 ? t('batch.now.blocked', { count: open }) : t('batch.now.ready')}
                    </p>
                </div>
                <div className="flex flex-wrap gap-2">
                    {!b.released_at && open > 0 && <Button onClick={onDeviations}>{t('batch.now.see_deviations')}</Button>}
                    {!b.released_at && (
                        <Button variant={open > 0 ? 'outline' : 'default'} onClick={() => release.mutate()} disabled={release.isPending || open > 0}
                            title={open > 0 ? t('batch.release_blocked') : undefined}>{t('batch.release')}</Button>
                    )}
                    {pdf}
                </div>
            </div>
        </>
    );
}
