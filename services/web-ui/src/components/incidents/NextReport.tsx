import { useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { CheckCircle2, ChevronRight, ClipboardCopy, Download } from '@/components/icons';
import { incidentsApi, type Incident, type Meta, type Stage } from '@/api/incidents';
import { DeadlineTime } from '@/components/incidents/common';
import { DraftView } from '@/components/incidents/DraftView';
import { ReportDialog } from '@/components/incidents/ReportDialog';
import { SubmitDialog } from '@/components/incidents/SubmitDialog';
import { useLang, useTimes } from '@/components/incidents/shared';
import { Button } from '@/components/ui/button';
import { Segmented } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { QueryState } from '@/components/ui/page-state';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { byStage, deadlineTone, draftText, formatCountdown, liveState, openDeadline, remainingSeconds, stageNow, toCSIRT } from '@/lib/incidents';
import { cn } from '@/lib/utils';

export type IncidentTab = 'timeline' | 'reports' | 'actions' | 'evidence' | 'details' | 'significance' | 'lessons';

/** Where the page goes to complete something: a tab, and the field in it. */
export type GoTo = (tab: IncidentTab, field?: string) => void;

/**
 * The head of an incident: the report to send now with the time left and what
 * it still needs, and beside it the whole calendar of the reports.
 */
export function NextReport({ org, x, now, manager, meta, goTo, onSent }: {
    org: number; x: Incident; now: number; manager: boolean; meta: Meta; goTo: GoTo; onSent: () => void;
}) {
    const { t } = useTranslation();
    const [picked, setPicked] = useState<Stage | null>(null);
    const due = stageNow(x, now);
    // A stage the calendar no longer has (the incident was judged not significant) leaves the panel to the next one.
    const stage = picked && x.deadlines.some((d) => d.stage === picked) ? picked : due;
    const needs = <Decisions x={x} goTo={goTo} />;
    return (
        <div className={cn('overflow-hidden rounded-lg border bg-card', x.deadlines.length > 0 && 'lg:grid lg:grid-cols-[minmax(0,1fr)_22rem]')}>
            {stage
                ? <StagePanel key={stage} org={org} x={x} stage={stage} isNow={stage === due} now={now} manager={manager} meta={meta} goTo={goTo} decisions={needs} onSent={onSent} />
                : (
                    <section className="space-y-4 p-4 sm:p-5">
                        <div>
                            <h2 className="text-lg font-semibold">{t('nis2.nothing_due')}</h2>
                            <p className="text-sm text-muted-foreground">{t(x.deadlines.length === 0 ? 'nis2.no_deadlines' : 'nis2.nothing_due_help')}</p>
                        </div>
                        {needs}
                    </section>
                )}
            {x.deadlines.length > 0 && <Calendar x={x} now={now} active={stage} onPick={setPicked} />}
        </div>
    );
}

function Need({ title, children, action }: { title: string; children: ReactNode; action?: ReactNode }) {
    return (
        <li className="grid items-start gap-x-4 gap-y-2 py-3 text-sm sm:grid-cols-[11rem_minmax(0,1fr)_auto]">
            <span className="font-medium">{title}</span>
            <span className="min-w-0">{children}</span>
            {action && <span>{action}</span>}
        </li>
    );
}

/** The two questions nobody answered yet: they change which reports are due. */
function Decisions({ x, goTo }: { x: Incident; goTo: GoTo }) {
    const { t } = useTranslation();
    const undecided = x.significant === null && x.status !== 'dismissed';
    const personal = x.status !== 'dismissed' && openDeadline(x.deadlines, 'gdpr')?.state === 'condition';
    if (!undecided && !personal) return null;
    return (
        <ul className="divide-y border-t first:border-t-0">
            {undecided && <Need title={t('nis2.significance')} action={<Button variant="outline" size="sm" onClick={() => goTo('significance')}>{t('nis2.assess_now')}</Button>}>{t('nis2.undecided_banner')}</Need>}
            {personal && <Need title={t('nis2.need.personal')} action={<Button variant="outline" size="sm" onClick={() => goTo('details', 'p-pd')}>{t('nis2.answer_now')}</Button>}>{t('nis2.personal_data_banner')}</Need>}
        </ul>
    );
}

const FIGURE_TONE: Record<string, string> = { critical: 'text-status-critical', warning: 'text-status-warning' };

function StagePanel({ org, x, stage, isNow, now, manager, meta, goTo, decisions, onSent }: {
    org: number; x: Incident; stage: Stage; isNow: boolean; now: number; manager: boolean; meta: Meta; goTo: GoTo; decisions: ReactNode; onSent: () => void;
}) {
    const { t, i18n } = useTranslation();
    const ui = useLang();
    const { full } = useTimes(x.timezone);
    const [lang, setLang] = useState<'it' | 'en'>(ui);
    const [submitting, setSubmitting] = useState(false);
    const [reading, setReading] = useState(false);
    const [again, setAgain] = useState(false);
    const d = openDeadline(x.deadlines, stage);
    const sent = d?.submitted_at ? (x.reports ?? []).filter((r) => r.stage === stage).sort((a, b) => Date.parse(b.submitted_at) - Date.parse(a.submitted_at))[0] : undefined;
    const asDocument = !!sent && !again;
    const draft = useQuery({ queryKey: ['nis2', 'draft', org, x.id, stage, lang, x.updated_at], queryFn: () => incidentsApi.draft(org, x.id, stage, lang), enabled: !asDocument });
    const info = meta.stages.find((s) => s.key === stage);
    const title = t(`nis2.stage.${stage}`);

    if (asDocument && sent) {
        return (
            <section aria-labelledby="nis2-send-now" className="space-y-4 p-4 sm:p-5">
                <div className="space-y-1">
                    <h2 id="nis2-send-now" className="text-lg font-semibold">{title}</h2>
                    {d && <DeadlineTime d={d} now={now} />}
                    <p className="text-sm">
                        {t('nis2.sent_at', { time: full(sent.submitted_at) })}{sent.protocol && <>, {t('nis2.with_protocol', { protocol: sent.protocol })}</>}
                    </p>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                    <Button variant="outline" onClick={() => setReading(true)}>{t('nis2.read_report')}</Button>
                    <MoreActions actions={[manager && { id: 'again', label: t('nis2.new_submission'), onSelect: () => setAgain(true) }]} />
                </div>
                {decisions}
                {reading && <ReportDialog org={org} x={x} report={sent} onClose={() => setReading(false)} />}
            </section>
        );
    }

    const rem = d && !d.submitted_at ? remainingSeconds(d.due_at, now) : null;
    const late = rem !== null && rem < 0 && d?.state !== 'condition';
    const tone = d ? deadlineTone({ ...d, state: liveState(d, now) }, now) : 'neutral';
    const conditional = d?.state === 'condition';
    const data = draft.data;
    const missing = {
        entity: data?.entity.filter((f) => f.missing).map((f) => f.label) ?? [],
        fields: data?.fields.filter((f) => f.missing).map((f) => f.label.replace(/\?$/, '')) ?? [],
    };
    return (
        <section aria-labelledby="nis2-send-now" className="min-w-0 p-4 sm:p-5">
            <h2 id="nis2-send-now" className="text-lg font-semibold">{isNow ? t('nis2.send_now', { stage: title }) : title}</h2>
            {rem !== null && !conditional && (
                <div className="mt-2">
                    <p className={cn('text-3xl font-semibold leading-tight', FIGURE_TONE[tone])}>{late ? t('nis2.overdue_by', { time: formatCountdown(-rem, i18n.language) }) : formatCountdown(rem, i18n.language)}</p>
                    <p className="text-sm">{t(late ? 'nis2.time_late' : 'nis2.time_left', { date: full(d?.due_at ?? '') })}{d?.provisional && <> ({t('nis2.estimate')})</>}</p>
                </div>
            )}
            {d?.state === 'to_send' && <p className="mt-2 text-xl font-semibold text-status-warning">{t('nis2.send_without_delay')}</p>}
            {conditional && (
                <p className="mt-2 text-sm font-medium">
                    {toCSIRT(stage) ? t(`nis2.if.${stage}`) : t(`nis2.condition_help.${stage}`)}{d?.due_at && <span className="font-normal"> {t('nis2.due_if', { date: full(d.due_at) })}</span>}
                </p>
            )}
            {late && <p className="mt-1 text-sm font-medium text-status-critical">{t('nis2.late_still_send')}</p>}
            {info && <p className="mt-2 max-w-[80ch] text-sm text-muted-foreground">{info.what[ui]}</p>}

            <div className="mt-4 border-t pt-3">
                <QueryState isLoading={draft.isLoading} error={draft.error} onRetry={() => void draft.refetch()} skeleton="form">
                    {data && (data.complete
                        ? <p className="flex items-center gap-2 pb-3 text-sm font-medium"><CheckCircle2 className="size-5 text-signal-good" aria-hidden />{t('nis2.draft_complete')}</p>
                        : (
                            <>
                                <p className="text-sm font-semibold">{t('nis2.draft_missing', { count: data.missing.length })}</p>
                                <ul className="divide-y">
                                    {missing.entity.length > 0 && (
                                        <Need title={t('nis2.need.entity')} action={manager && <Button asChild variant="outline" size="sm"><Link to="/settings/modules/nis2">{t('nis2.need.entity_go')}</Link></Button>}>
                                            {missing.entity.join(', ')}
                                        </Need>
                                    )}
                                    {missing.fields.length > 0 && (
                                        <Need title={t('nis2.need.fields')} action={manager && <Button variant="outline" size="sm" onClick={() => goTo('details')}>{t('nis2.need.fields_go')}</Button>}>
                                            {missing.fields.join(', ')}
                                        </Need>
                                    )}
                                </ul>
                            </>
                        ))}
                </QueryState>
                {decisions}
            </div>

            {data && (
                <details className="group border-t">
                    <summary className="flex cursor-pointer list-none items-center gap-1.5 py-3 text-sm font-medium hover:underline [&::-webkit-details-marker]:hidden">
                        <ChevronRight className="size-4 transition-transform group-open:rotate-90" aria-hidden />{t('nis2.read_draft')}
                    </summary>
                    <div className="pb-4"><DraftView d={data} /></div>
                </details>
            )}
            <div className="flex flex-wrap items-center gap-2 border-t pt-4">
                {manager && <Button onClick={() => setSubmitting(true)}>{t('nis2.record_submission')}</Button>}
                <Button variant="outline" onClick={() => void incidentsApi.draftPdf(org, x.id, stage, lang).then((b) => saveBlob(b, `${x.number.toLowerCase()}-${stage}-${lang}.pdf`))
                    .catch((e) => showApiError(e, t('nis2.pdf_failed')))}>
                    <Download className="size-4" aria-hidden />{t('nis2.download_pdf')}
                </Button>
                <MoreActions actions={[
                    { id: 'copy', label: t('nis2.copy_text'), icon: ClipboardCopy, disabled: !data,
                        onSelect: () => { if (data) void navigator.clipboard?.writeText(draftText(data)).then(() => toast.success(t('nis2.copied'))); } },
                    { id: 'json', label: t('nis2.download_json'), icon: Download, disabled: !data,
                        onSelect: () => { if (data) saveBlob(new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' }), `${x.number.toLowerCase()}-${stage}-${lang}.json`); } },
                ]} />
                <Segmented className="sm:ml-auto" value={lang} onValueChange={setLang} label={t('nis2.language')}
                    options={[{ value: 'it', label: 'Italiano' }, { value: 'en', label: 'English' }]} />
            </div>
            <p className="mt-3 max-w-[80ch] text-xs text-muted-foreground">{t(toCSIRT(stage) ? 'nis2.manual_submission' : `nis2.manual_${stage}`)}</p>
            {submitting && <SubmitDialog org={org} x={x} stage={stage} lang={lang} channels={meta.channels} open onOpenChange={setSubmitting} incomplete={data ? !data.complete : false}
                onDone={() => { setAgain(false); onSent(); }} />}
        </section>
    );
}

/**
 * Every report the incident may owe, with its date: choosing one prepares it.
 * The progress report comes back every month and takes one line, on the date to
 * act on.
 */
function Calendar({ x, now, active, onPick }: { x: Incident; now: number; active: Stage | null; onPick: (s: Stage) => void }) {
    const { t } = useTranslation();
    const { short } = useTimes(x.timezone);
    return (
        <section aria-labelledby="nis2-deadlines" className="border-t bg-muted/30 lg:border-l lg:border-t-0">
            <div className="flex items-center gap-1 px-4 pb-2 pt-4">
                <h2 id="nis2-deadlines" className="text-sm font-semibold">{t('nis2.deadlines')}</h2>
                <InfoTip label={t('nis2.deadlines')} className="-my-1">{t('nis2.from_awareness')}</InfoTip>
            </div>
            <ol className="divide-y border-t" aria-labelledby="nis2-deadlines">
                {byStage(x.deadlines, now).map(({ d, dates, sent, missed }) => {
                    const when = d.submitted_at ? t('nis2.sent_at', { time: short(d.submitted_at) })
                        : d.due_at ? `${short(d.due_at)}${d.provisional ? ` (${t('nis2.estimate')})` : ''}`
                            : t(`nis2.basis_waiting.${d.stage}`, { defaultValue: '' });
                    return (
                        <li key={d.stage}>
                            <button type="button" onClick={() => onPick(d.stage)} aria-current={active === d.stage ? 'true' : undefined}
                                className={cn('grid w-full grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-3 border-l-4 border-transparent py-2.5 pl-3 pr-4 text-left text-sm hover:bg-accent focus-visible:-outline-offset-2',
                                    active === d.stage && 'border-primary bg-card')}>
                                <span className={cn(d.required ? 'font-medium' : 'text-muted-foreground', active === d.stage && 'font-medium text-foreground')}>{t(`nis2.stage.${d.stage}`)}</span>
                                <DeadlineTime d={{ ...d, state: liveState(d, now) }} now={now} />
                                <span className="col-span-2 text-xs text-muted-foreground">
                                    {!d.required && !d.submitted_at && <span className="block">{t(`nis2.if.${d.stage}`)}</span>}
                                    {when && <span className="block">{when}</span>}
                                    {dates > 1 && <span className="block">{t('nis2.months_tally', { sent, missed })}</span>}
                                </span>
                            </button>
                        </li>
                    );
                })}
            </ol>
        </section>
    );
}
