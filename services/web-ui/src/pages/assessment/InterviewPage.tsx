import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, ChevronLeft, ChevronRight, CloudOff, Flag, Info, List, Loader2, SkipForward } from '@/components/icons';
import { assessmentApi, type Answer, type AnswerInput, type AnswerValue, type Interview } from '@/api/assessment';
import { EvidenceLinks, NoOrg } from '@/components/assessment/common';
import { splitName } from '@/components/assessment/format';
import { CommentsPanel, EvidencePanel, Key, NotesField, QuestionList, ShortcutHelp, type InterviewFilter } from '@/components/assessment/InterviewParts';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { InfoTip } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { applyPatch, buildItems, isAnswered, type Item, keyAction, nextUnanswered, progress, tx } from '@/lib/assessment';
import { AnswerQueue, flushUploads, pendingUploads } from '@/lib/assessmentQueue';
import { showApiError, showApiInfo } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';

const VALUES: { v: AnswerValue; key: string }[] = [{ v: 'yes', key: 'Y' }, { v: 'partial', key: 'P' }, { v: 'no', key: 'N' }, { v: 'na', key: 'X' }];
const LEVELS = [0, 1, 2, 3, 4, 5];

const cacheKey = (org: number, id: number) => `oe.asm.interview.${org}.${id}`;
const posKey = (org: number, id: number) => `oe.asm.pos.${org}.${id}`;

function readCache(org: number, id: number): Interview | undefined {
    try {
        const raw = localStorage.getItem(cacheKey(org, id));
        return raw ? (JSON.parse(raw) as Interview) : undefined;
    } catch {
        return undefined;
    }
}

function writeCache(org: number, id: number, data: Interview) {
    try {
        localStorage.setItem(cacheKey(org, id), JSON.stringify(data));
    } catch {
        // Storage full: the interview still works online.
    }
}

/**
 * The interview: one question at a time, made for a tablet in a plant and
 * for a keyboard in a meeting room. Answers are kept on the device and sent
 * in the background (autosave), so a dead spot in the plant loses nothing;
 * photos and documents too. Several assessors can answer at once: the last
 * answer given wins and a conflict is shown.
 */
export default function InterviewPage() {
    const { t } = useTranslation();
    const { id: raw } = useParams();
    const id = Number(raw);
    const { org } = useAssessmentOrg();
    const data = useQuery({
        queryKey: ['asm', 'interview', org, id],
        queryFn: async () => {
            try {
                const d = await assessmentApi.interview(org as number, id);
                writeCache(org as number, id, d);
                return d;
            } catch (e) {
                const cached = readCache(org as number, id);
                if (cached) return cached;
                throw e;
            }
        },
        enabled: !!org && id > 0,
        staleTime: Infinity,
        refetchOnWindowFocus: false,
    });
    const header = <PageHeader title={t('asm.interview')} breadcrumbs={[{ label: t('asm.title'), to: '/assessments' }]} />;
    if (!org) return <NoOrg header={header} />;
    if (data.data) return <InterviewBody key={`${org}-${id}`} org={org} id={id} interview={data.data} />;
    return (
        <div className="space-y-6">
            {header}
            <QueryState isLoading={data.isLoading} error={data.error} onRetry={() => void data.refetch()} errorTitle={t('asm.one_failed')} skeleton="form"><></></QueryState>
        </div>
    );
}

/** The answers on screen at the start: the server's, then what is still in the outbox. */
function initialAnswers(org: number, id: number, interview: Interview, items: Item[]): Record<string, Partial<Answer>> {
    const map: Record<string, Partial<Answer>> = {};
    for (const a of interview.answers) map[`${a.framework}|${a.question_id}|${a.zone_id}`] = a;
    const byKey = new Map(items.map((it) => [it.key, it]));
    const outbox = new AnswerQueue(org, id, () => Promise.reject(new Error('read only')));
    for (const p of outbox.patches) {
        const it = byKey.get(`${p.framework}|${p.question_id}|${p.zone_id}`);
        if (it) map[it.key] = applyPatch(it.question, map[it.key], p);
    }
    return map;
}

function initialPosition(org: number, id: number, items: Item[]): number {
    try {
        const at = localStorage.getItem(posKey(org, id));
        const i = at ? items.findIndex((it) => it.key === at) : -1;
        return i >= 0 ? i : 0;
    } catch {
        return 0;
    }
}

function InterviewBody({ org, id, interview }: { org: number; id: number; interview: Interview }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const online = useOnlineStatus();
    const items = useMemo(() => buildItems(interview.frameworks, interview.zones), [interview]);
    const [answers, setAnswers] = useState<Record<string, Partial<Answer>>>(() => initialAnswers(org, id, interview, items));
    const [idx, setIdx] = useState(() => initialPosition(org, id, items));
    const [filter, setFilter] = useState<InterviewFilter>('all');
    const [showList, setShowList] = useState(false);
    const [showHelp, setShowHelp] = useState(false);
    const [autoAdvance, setAutoAdvance] = useState(true);
    const [sync, setSync] = useState({ pending: 0, sending: false, failing: false });
    const notesRef = useRef<HTMLTextAreaElement>(null);
    const barRef = useRef<HTMLDivElement>(null);
    const questionRef = useRef<HTMLElement>(null);
    const queueRef = useRef<AnswerQueue | null>(null);
    const writable = interview.assessment.can_write && interview.assessment.status === 'in_progress';
    const uploadsWaiting = useQuery({ queryKey: ['asm', 'uploads', org, id], queryFn: () => pendingUploads(org, id).then((u) => u.length) });

    // The outbox: answers kept on the device until the server has them.
    useEffect(() => {
        const q = new AnswerQueue(org, id, (batch) => assessmentApi.saveAnswers(org, id, batch), {
            onChange: (pending, sending, failing) => setSync({ pending, sending, failing }),
            onSaved: (r) => {
                if (r.conflicts.length) showApiInfo(t('asm.iv.conflicts', { count: r.conflicts.length }), t('asm.iv.conflicts_help'));
                if (r.conflicts.length) {
                    setAnswers((cur) => {
                        const next = { ...cur };
                        for (const c of r.conflicts) next[c.key] = c.stored;
                        return next;
                    });
                }
                void qc.invalidateQueries({ queryKey: ['asm', 'one'] });
            },
            onDropped: (e) => showApiError(e, t('asm.iv.refused')),
        });
        queueRef.current = q;
        void q.flush();
        return () => q.dispose();
    }, [org, id, qc, t]);

    // Kept files and answers go when the network is back.
    useEffect(() => {
        const flush = async () => {
            queueRef.current?.online();
            const sent = await flushUploads(org, id, (f) => assessmentApi.uploadEvidence(org, id, f), (u, e) => showApiError(e, t('asm.iv.upload_refused', { name: u.name })));
            void qc.invalidateQueries({ queryKey: ['asm', 'uploads', org, id] });
            if (sent) void qc.invalidateQueries({ queryKey: ['asm', 'evidence', org, id] });
        };
        const onOnline = () => void flush();
        window.addEventListener('online', onOnline);
        const first = setTimeout(onOnline, 0);
        return () => {
            window.removeEventListener('online', onOnline);
            clearTimeout(first);
        };
    }, [org, id, qc, t]);

    const visible = useMemo(() => {
        if (filter === 'all') return items.map((_, i) => i);
        return items.map((it, i) => ({ it, i })).filter(({ it }) => {
            const a = answers[it.key];
            return filter === 'flagged' ? !!a?.flagged : !isAnswered(it.question, a);
        }).map(({ i }) => i);
    }, [items, answers, filter]);
    const item: Item | undefined = items[idx];
    const answer = item ? answers[item.key] : undefined;
    const prog = progress(items, answers);

    const go = useCallback((i: number) => {
        if (i < 0 || i >= items.length) return;
        setIdx(i);
        try {
            localStorage.setItem(posKey(org, id), items[i].key);
        } catch { /* no storage */ }
        // The next question starts from its top, under the progress bar.
        const q = questionRef.current;
        if (q && barRef.current && q.getBoundingClientRect().top < barRef.current.getBoundingClientRect().bottom) q.scrollIntoView?.({ block: 'start' });
    }, [items, org, id]);
    const step = useCallback((dir: 1 | -1) => {
        const pos = visible.indexOf(idx);
        const next = pos < 0 ? visible.find((i) => (dir > 0 ? i > idx : i < idx)) : visible[pos + dir];
        if (next !== undefined) go(next);
    }, [visible, idx, go]);

    // The auto-advance after an answer: cancelled when the page goes away, so
    // a late step never moves (and stores) the position of a page left behind.
    const advanceRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    useEffect(() => () => clearTimeout(advanceRef.current), []);

    const patch = useCallback((p: Omit<AnswerInput, 'framework' | 'question_id' | 'zone_id'>, advance = false) => {
        if (!item || !writable) return;
        const full: AnswerInput = { framework: item.framework.key, question_id: item.question.id, zone_id: item.zone?.id ?? 0, ...p };
        setAnswers((cur) => ({ ...cur, [item.key]: applyPatch(item.question, cur[item.key], full) }));
        queueRef.current?.push(full);
        if (advance && autoAdvance) {
            clearTimeout(advanceRef.current);
            advanceRef.current = setTimeout(() => step(1), 180);
        }
    }, [item, writable, autoAdvance, step]);

    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            const el = e.target as HTMLElement | null;
            const inField = !!el && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || el.isContentEditable);
            if (inField && e.key === 'Escape') {
                el?.blur();
                return;
            }
            if (inField && e.key === 'Enter' && (e.ctrlKey || e.metaKey)) {
                el?.blur();
                step(1);
                return;
            }
            if (e.ctrlKey || e.metaKey || e.altKey) return;
            // With the list or the keys open, only "?" (which closes them) is the interview's.
            if (showList || (showHelp && e.key !== '?')) return;
            const act = keyAction(e.key, inField, item?.question);
            if (!act) return;
            // Enter on a focused button or link is the button's or the link's.
            if (e.key === 'Enter' && el?.closest?.('button, a, summary')) return;
            e.preventDefault();
            switch (act.kind) {
                case 'value': patch({ value: answer?.value === act.value ? '' : act.value }, answer?.value !== act.value); break;
                case 'maturity': patch({ maturity: act.level }, item?.question.answer === 'maturity'); break;
                case 'next': step(1); break;
                case 'prev': step(-1); break;
                case 'next_unanswered': { const n = nextUnanswered(items, answers, idx); if (n >= 0) go(n); break; }
                case 'flag': patch({ flagged: !answer?.flagged }); break;
                case 'skip': patch({ skipped: !answer?.skipped }, !answer?.skipped); break;
                case 'notes': notesRef.current?.focus(); break;
                case 'help': setShowHelp((s) => !s); break;
            }
        };
        window.addEventListener('keydown', onKey);
        return () => window.removeEventListener('keydown', onKey);
    }, [item, answer, patch, step, go, items, answers, idx, showList, showHelp]);

    if (!item) return null;
    const a = interview.assessment;
    const measure = item.framework.measures?.find((m) => m.key === item.question.measure);
    const pos = visible.indexOf(idx);
    const hasNext = pos < 0 ? visible.some((i) => i > idx) : pos < visible.length - 1;
    const open = nextUnanswered(items, answers, idx);
    const goOpen = () => { if (open >= 0) go(open); };
    const maturity = item.question.answer === 'maturity';
    const naOn = answer?.value === 'na';
    const list = {
        items, answers, current: idx, visible, lang, filter, setFilter, open: prog.total - prog.done, flagged: prog.flagged, autoAdvance, setAutoAdvance, onKeys: () => setShowHelp(true),
    };
    return (
        <div className="space-y-4" data-testid="interview">
            <PageHeader title={a.title} breadcrumbs={[{ label: t('asm.title'), to: '/assessments' }, { label: a.number, to: `/assessments/${a.id}` }, { label: t('asm.interview') }]}
                className="[&_h1]:text-xl" />
            {!writable && <Alert><Info aria-hidden /><AlertDescription>{t(a.status === 'in_progress' ? 'asm.iv.read_only' : a.status === 'review' ? 'asm.iv.closed_review' : 'asm.iv.closed_frozen')}</AlertDescription></Alert>}
            <div ref={barRef} className="sticky -top-4 z-20 -mx-4 flex flex-wrap items-center gap-x-3 gap-y-1 border-b bg-background px-4 py-2 sm:gap-x-4 md:-top-5 md:-mx-6 md:px-6">
                <div className="h-2 min-w-16 flex-1 overflow-hidden rounded-[2px] bg-secondary" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={prog.pct} aria-label={t('asm.progress')}>
                    <div className="h-full bg-chart-1 transition-all" style={{ width: `${prog.pct}%` }} />
                </div>
                <span className="text-sm" data-testid="progress"><span className="font-semibold">{prog.done}/{prog.total}</span> <span className="text-muted-foreground max-sm:sr-only">{t('asm.iv.assessed')}</span></span>
                <SyncState sync={sync} online={online} waiting={sync.pending + (uploadsWaiting.data ?? 0)} />
                <Button variant="outline" size="sm" className="xl:hidden" onClick={() => setShowList(true)}><List className="size-4" aria-hidden />{t('asm.iv.list')}</Button>
            </div>
            <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-6 xl:grid-cols-[19rem_minmax(0,1fr)]">
                <QuestionList {...list} onPick={go} className="overflow-hidden rounded-lg border bg-card max-xl:hidden xl:sticky xl:top-10 xl:max-h-[max(20rem,calc(100dvh-14rem))]" />
                <article ref={questionRef} className="min-w-0 scroll-mt-16 rounded-lg border bg-card" aria-labelledby="iv-q">
                    {/* The widths here are the card's own: with the menu open a tablet leaves it half the window. */}
                    <div className="@container space-y-5 p-4 sm:p-6">
                        <div className="space-y-2">
                            <p className="flex flex-wrap items-baseline justify-between gap-x-4 text-sm text-muted-foreground">
                                <span>{tx(item.framework.domains.find((d) => d.key === item.domain)?.name, lang)}{interview.frameworks.length > 1 && `, ${splitName(item.framework.name, lang).short}`}</span>
                                <span>{t('asm.iv.position', { n: idx + 1, total: items.length })}</span>
                            </p>
                            {item.zone && <p className="text-sm font-medium">{t('asm.iv.zone', { name: item.zone.name, sl: item.zone.sl_target })}</p>}
                            {measure && <p className="text-sm"><span className="font-semibold">{measure.key}</span> <span className="text-muted-foreground">{tx(measure.name, lang)}</span></p>}
                            {/* The text of an act is long and has lettered points: smaller, line by line. */}
                            <h2 id="iv-q" className={cn('max-w-[60ch] whitespace-pre-line font-semibold', measure ? 'text-base leading-relaxed' : 'text-xl leading-snug sm:text-2xl')}>{tx(item.question.text, lang)}</h2>
                            {measure && item.framework.text_note && <p className="text-xs text-muted-foreground">{tx(item.framework.text_note, lang)}</p>}
                            <QuestionRefs item={item} />
                        </div>

                        {answer?.carried && <StatusBadge tone="info">{t('asm.iv.carried')}</StatusBadge>}
                        {maturity ? (
                            <div className="grid grid-cols-3 gap-2 @xl:grid-cols-7" role="radiogroup" aria-label={t('asm.iv.maturity')}>
                                {LEVELS.map((m) => {
                                    const on = answer?.maturity === m && !naOn;
                                    return <Choice key={m} on={on} disabled={!writable} onPick={() => patch({ maturity: on ? -1 : m }, !on)} hint={t(`asm.iv.m${m}`)}>{m}</Choice>;
                                })}
                                <Choice on={naOn} disabled={!writable} onPick={() => patch({ value: naOn ? '' : 'na' }, !naOn)} hint={<Key>X</Key>} className="@max-xl:col-span-3">{t('asm.value.na')}</Choice>
                            </div>
                        ) : (
                            <div className="space-y-3">
                                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4" role="radiogroup" aria-label={t('asm.answer')}>
                                    {VALUES.map((x) => {
                                        const on = answer?.value === x.v;
                                        return <Choice key={x.v} on={on} disabled={!writable} onPick={() => patch({ value: on ? '' : x.v }, !on)} hint={<Key>{x.key}</Key>}>{t(`asm.value.${x.v}`)}</Choice>;
                                    })}
                                </div>
                                <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-sm">
                                    <span className="text-muted-foreground">{t('asm.iv.maturity_optional')}</span>
                                    <div className="inline-flex overflow-hidden rounded-md border border-input/80">
                                        {LEVELS.map((m) => (
                                            <button key={m} type="button" disabled={!writable} aria-pressed={answer?.maturity === m} title={t(`asm.iv.m${m}`)}
                                                onClick={() => patch({ maturity: answer?.maturity === m ? -1 : m })}
                                                className={cn('h-9 w-10 border-r border-input/50 text-sm transition-colors last:border-r-0 focus-visible:-outline-offset-2 disabled:opacity-60 max-lg:h-11 max-lg:w-11',
                                                    answer?.maturity === m ? 'bg-primary/10 font-semibold text-primary' : 'enabled:hover:bg-accent')}>{m}</button>
                                        ))}
                                    </div>
                                    {answer?.maturity != null && <span>{t(`asm.iv.m${answer.maturity}`)}</span>}
                                </div>
                            </div>
                        )}

                        <div className="grid grid-cols-[minmax(0,1fr)] gap-x-10 gap-y-5 border-t pt-5 @2xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
                            <div className="space-y-4 text-sm @2xl:order-2">
                                <Hint title={t('asm.iv.guidance')}>{tx(item.question.guidance, lang)}</Hint>
                                <Hint title={t('asm.iv.evidence_expected')}>{tx(item.question.evidence, lang)}</Hint>
                                <Hint title={t('asm.iv.remediation')}>{tx(item.question.remediation, lang)}</Hint>
                                <EvidenceLinks org={a.org_id} links={item.question.openedge_evidence} modules={interview.evidence_modules} />
                            </div>
                            {/* Its own keys: notes and comments shared one, and React kept the old notes on screen. */}
                            <div className="space-y-5">
                                <NotesField key={`notes ${item.key}`} initial={answer?.notes ?? ''} writable={writable} inputRef={notesRef} onSave={(notes) => patch({ notes })} />
                                <EvidencePanel org={org} id={id} item={item} writable={writable} online={online}
                                    onKept={() => void qc.invalidateQueries({ queryKey: ['asm', 'uploads', org, id] })} />
                                <CommentsPanel key={`comments ${item.key}`} org={org} id={id} item={item} canComment={a.status !== 'frozen'} count={answer?.comments ?? 0} />
                            </div>
                        </div>
                    </div>
                    <div className="@container sticky -bottom-6 z-10 rounded-b-lg border-t bg-card px-4 py-3 sm:px-6 md:-bottom-5"><div className="flex items-center gap-2 *:max-lg:h-11">
                        <Button variant="outline" onClick={() => step(-1)} disabled={pos === 0} aria-label={t('asm.iv.prev')}><ChevronLeft className="size-4" aria-hidden /><span className="hidden @xl:inline">{t('asm.iv.prev')}</span></Button>
                        <Toggle on={!!answer?.flagged} disabled={!writable} onClick={() => patch({ flagged: !answer?.flagged })} icon={<Flag className="size-4" aria-hidden />}>{t('asm.iv.flag')}</Toggle>
                        <Toggle on={!!answer?.skipped} disabled={!writable} onClick={() => patch({ skipped: !answer?.skipped }, !answer?.skipped)} icon={<SkipForward className="size-4" aria-hidden />}>{t('asm.iv.skip')}</Toggle>
                        <span className="flex-1 @max-md:hidden" />
                        {hasNext && open >= 0 && <Button variant="ghost" className="hidden @3xl:inline-flex" onClick={goOpen}>{t('asm.iv.next_open')}</Button>}
                        {hasNext ? <Button className="@max-md:flex-1" onClick={() => step(1)}>{t('asm.iv.next')}<ChevronRight className="size-4" aria-hidden /></Button>
                            : open >= 0 && open !== idx ? <Button className="@max-md:flex-1" onClick={goOpen}>{t('asm.iv.next_open')}</Button>
                                : <Button className="@max-md:flex-1" asChild><Link to={`/assessments/${a.id}`}>{t('asm.iv.to_result')}</Link></Button>}
                    </div></div>
                </article>
            </div>
            {showList && (
                <Dialog open onOpenChange={setShowList}>
                    <DialogContent className="max-w-xl p-0! xl:hidden">
                        <DialogHeader className="px-5 pt-5"><DialogTitle>{t('asm.iv.list')}</DialogTitle><DialogDescription>{t('asm.iv.list_help', { count: prog.total - prog.done })}</DialogDescription></DialogHeader>
                        <QuestionList {...list} onPick={(i) => { go(i); setShowList(false); }} className="max-h-[70dvh] border-t" />
                    </DialogContent>
                </Dialog>
            )}
            {showHelp && <ShortcutHelp onClose={() => setShowHelp(false)} />}
        </div>
    );
}

/** One answer to press, with gloves too. */
function Choice({ on, disabled, onPick, hint, className, children }: { on: boolean; disabled: boolean; onPick: () => void; hint: ReactNode; className?: string; children: ReactNode }) {
    return (
        <button type="button" role="radio" aria-checked={on} disabled={disabled} onClick={onPick}
            className={cn('flex min-h-14 flex-col items-center justify-center gap-0.5 rounded-md border px-2 py-1.5 text-base font-medium transition-colors disabled:cursor-not-allowed',
                on ? 'border-primary bg-primary/10 font-semibold text-primary ring-1 ring-primary' : 'border-input/80 enabled:hover:bg-accent disabled:opacity-60', className)}>
            {children}<span className="text-xs font-normal text-muted-foreground">{hint}</span>
        </button>
    );
}

function Toggle({ on, disabled, onClick, icon, children }: { on: boolean; disabled: boolean; onClick: () => void; icon: ReactNode; children: ReactNode }) {
    return (
        <Button variant="outline" disabled={disabled} aria-pressed={on} onClick={onClick} className={cn(on && 'border-primary bg-primary/10 text-primary')}>
            {icon}<span className="@max-md:sr-only">{children}</span></Button>
    );
}

function Hint({ title, children }: { title: string; children: string }) {
    if (!children) return null;
    return <section><h3 className="font-semibold">{title}</h3><p className="mt-0.5 whitespace-pre-line text-muted-foreground">{children}</p></section>;
}

/** The code of the question and the articles it comes from; the ones nobody checked say so. */
function QuestionRefs({ item: { question: q } }: { item: Item }) {
    const { t } = useTranslation();
    return (
        <p className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-sm text-muted-foreground">
            <span>{q.id}</span>
            {q.sl ? <span>{t('asm.iv.sl', { sl: q.sl })}</span> : null}
            {q.refs.map((r) => (
                <span key={r.source + r.ref} className="inline-flex items-center gap-1">{r.ref}{r.uncertain && ` (${t('asm.iv.to_verify')})`}
                    {r.note && <InfoTip label={t('asm.iv.ref_note', { ref: r.ref })} className="-my-1">{r.note}</InfoTip>}</span>
            ))}
            {q.custom && <span>{t('asm.iv.custom')}</span>}
        </p>
    );
}

/** Whether the answers are on the server yet: always in sight, because a plant has dead spots. */
function SyncState({ sync, online, waiting }: { sync: { pending: number; sending: boolean; failing: boolean }; online: boolean; waiting: number }) {
    const { t } = useTranslation();
    return (
        <span role="status" aria-live="polite" data-testid="sync-state" className="inline-flex items-center gap-1.5 text-sm text-muted-foreground">
            {!online || sync.failing ? <><CloudOff className="size-4 text-status-warning" aria-hidden /><span className="text-foreground">{waiting > 0 ? t('asm.iv.offline', { count: waiting }) : t('asm.iv.offline_idle')}</span></>
                : sync.sending ? <><Loader2 className="size-4 animate-spin" aria-hidden />{t('asm.iv.saving')}</>
                    : waiting > 0 ? t('asm.iv.waiting', { count: waiting })
                        : <><Check className="size-4" aria-hidden /><span className="max-sm:sr-only">{t('asm.iv.saved')}</span></>}
        </span>
    );
}
