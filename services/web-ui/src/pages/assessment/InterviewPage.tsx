import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import {
    ArrowLeft, Camera, Check, ChevronLeft, ChevronRight, CircleHelp, CloudOff, Flag, Keyboard, List, Loader2, MessageSquare, Paperclip, SkipForward, X,
} from 'lucide-react';
import { assessmentApi, type Answer, type AnswerInput, type AnswerValue, type Comment, type Evidence, type Interview } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { EvidenceLinks } from '@/components/assessment/common';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { applyPatch, buildItems, isAnswered, type Item, keyAction, nextUnanswered, progress, tx } from '@/lib/assessment';
import { AnswerQueue, flushUploads, keepUpload, newClientId, pendingUploads } from '@/lib/assessmentQueue';
import { showApiError, showApiInfo } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';

const VALUES: { v: AnswerValue; key: string; tone: string }[] = [
    { v: 'yes', key: 'Y', tone: 'border-status-good bg-status-good/15 text-status-good' },
    { v: 'partial', key: 'P', tone: 'border-status-warning bg-status-warning/15 text-status-warning' },
    { v: 'no', key: 'N', tone: 'border-status-critical bg-status-critical/15 text-status-critical' },
    { v: 'na', key: 'X', tone: 'border-status-neutral bg-muted text-foreground' },
];

type Filter = 'all' | 'open' | 'flagged';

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
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    return (
        <QueryState isLoading={data.isLoading} error={data.error} onRetry={() => void data.refetch()} skeleton="cards">
            {data.data && <InterviewBody key={`${org}-${id}`} org={org} id={id} interview={data.data} />}
        </QueryState>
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
    const [filter, setFilter] = useState<Filter>('all');
    const [showList, setShowList] = useState(false);
    const [showHelp, setShowHelp] = useState(false);
    const [autoAdvance, setAutoAdvance] = useState(true);
    const [sync, setSync] = useState({ pending: 0, sending: false, failing: false });
    const notesRef = useRef<HTMLTextAreaElement>(null);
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
        window.scrollTo?.({ top: 0 });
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
            const act = keyAction(e.key, inField, item?.question);
            if (!act) return;
            // Enter on a focused button is the button's.
            if (e.key === 'Enter' && el && el.tagName === 'BUTTON') return;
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
    }, [item, answer, patch, step, go, items, answers, idx]);

    if (!item) return null;
    const measure = item.framework.measures?.find((m) => m.key === item.question.measure);
    return (
                <div className="mx-auto flex max-w-7xl flex-col gap-3" data-testid="interview">
            <InterviewHeader interview={interview} done={prog.done} total={prog.total} pct={prog.pct} flagged={prog.flagged}
                        sync={sync} online={online} uploadsWaiting={uploadsWaiting.data ?? 0} writable={writable}
                        onList={() => setShowList((s) => !s)} onHelp={() => setShowHelp((s) => !s)}
                        autoAdvance={autoAdvance} setAutoAdvance={setAutoAdvance} filter={filter} setFilter={setFilter} />
                    {showHelp && <ShortcutHelp onClose={() => setShowHelp(false)} />}
                    <div className="grid gap-4 lg:grid-cols-[18rem_1fr]">
                        <QuestionList items={items} answers={answers} current={idx} visible={visible} lang={lang}
                            className={cn(showList ? 'block' : 'hidden', 'lg:block')} onPick={(i) => { go(i); setShowList(false); }} />
                        <article className="min-w-0 space-y-4 rounded-xl border bg-card p-4 sm:p-6" aria-labelledby="iv-q">
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                                <span className="font-medium">{tx(item.framework.name, lang).split(' — ')[0]}</span>
                                {item.zone && <StatusBadge tone="info">{item.zone.name} · SL-T {item.zone.sl_target}</StatusBadge>}
                                <span>›</span><span>{tx(item.framework.domains.find((d) => d.key === item.domain)?.name, lang)}</span>
                                <span className="ml-auto tabular-nums">{t('asm.iv.position', { n: idx + 1, total: items.length })}</span>
                            </div>
                            <div className="flex flex-wrap items-center gap-2">
                                <span className="rounded bg-muted px-2 py-0.5 font-mono text-sm">{item.question.id}</span>
                                {item.question.sl ? <span className="text-xs text-muted-foreground">SL {item.question.sl}</span> : null}
                                {item.question.refs.map((r) => (
                                    <span key={r.source + r.ref} title={r.note ?? ''} className={cn('rounded border px-1.5 py-0.5 text-[11px]', r.uncertain && 'border-dashed border-status-warning text-status-warning')}>
                                        {r.ref}{r.uncertain ? ` · ${t('asm.iv.to_verify')}` : ''}</span>
                                ))}
                                {item.question.custom && <StatusBadge tone="neutral">{t('asm.iv.custom')}</StatusBadge>}
                                {answer?.carried && <StatusBadge tone="info">{t('asm.iv.carried')}</StatusBadge>}
                            </div>
                            {measure && <p className="text-sm text-muted-foreground"><span className="font-mono">{measure.key}</span> · {tx(measure.name, lang)}</p>}
                            {/* The text of an act is long and has lettered points: smaller, line by line. */}
                            <h2 id="iv-q" className={cn('whitespace-pre-line font-semibold', measure ? 'text-base leading-relaxed' : 'text-xl leading-snug sm:text-2xl')}>{tx(item.question.text, lang)}</h2>
                            {measure && item.framework.text_note && <p className="text-xs text-muted-foreground">{tx(item.framework.text_note, lang)}</p>}

                            {item.question.answer === 'ynp' ? (
                                <div className="grid grid-cols-2 gap-2 sm:grid-cols-4" role="radiogroup" aria-label={t('asm.answer')}>
                                    {VALUES.map((x) => {
                                        const on = answer?.value === x.v;
                                        return (
                                            <button key={x.v} type="button" role="radio" aria-checked={on} disabled={!writable}
                                                onClick={() => patch({ value: on ? '' : x.v }, !on)}
                                                className={cn('flex min-h-16 flex-col items-center justify-center rounded-lg border-2 px-3 py-2 text-base font-semibold transition-colors disabled:opacity-60',
                                                    on ? x.tone : 'border-border hover:bg-muted')}>
                                                {t(`asm.value.${x.v}`)}
                                                <kbd className="mt-0.5 text-[10px] font-normal text-muted-foreground">{x.key}</kbd>
                                            </button>
                                        );
                                    })}
                                </div>
                            ) : (
                                <div className="space-y-1">
                                    <div className="grid grid-cols-3 gap-2 sm:grid-cols-7" role="radiogroup" aria-label={t('asm.iv.maturity')}>
                                        {[0, 1, 2, 3, 4, 5].map((m) => {
                                            const on = answer?.maturity === m && answer?.value !== 'na';
                                            return (
                                                <button key={m} type="button" role="radio" aria-checked={on} disabled={!writable}
                                                    onClick={() => patch({ maturity: on ? -1 : m }, !on)}
                                                    className={cn('flex min-h-16 flex-col items-center justify-center rounded-lg border-2 text-lg font-semibold disabled:opacity-60',
                                                        on ? 'border-primary bg-primary/10' : 'border-border hover:bg-muted')}>
                                                    {m}<span className="text-[10px] font-normal text-muted-foreground">{t(`asm.iv.m${m}`)}</span>
                                                </button>
                                            );
                                        })}
                                        <button type="button" role="radio" aria-checked={answer?.value === 'na'} disabled={!writable}
                                            onClick={() => patch({ value: answer?.value === 'na' ? '' : 'na' }, answer?.value !== 'na')}
                                            className={cn('flex min-h-16 flex-col items-center justify-center rounded-lg border-2 font-semibold disabled:opacity-60',
                                                answer?.value === 'na' ? VALUES[3].tone : 'border-border hover:bg-muted')}>
                                            {t('asm.value.na')}<kbd className="text-[10px] font-normal text-muted-foreground">X</kbd>
                                        </button>
                                    </div>
                                </div>
                            )}
                            {item.question.answer === 'ynp' && (
                                <div className="flex flex-wrap items-center gap-2 text-sm">
                                    <span className="text-muted-foreground">{t('asm.iv.maturity_optional')}</span>
                                    {[0, 1, 2, 3, 4, 5].map((m) => (
                                        <button key={m} type="button" disabled={!writable} aria-pressed={answer?.maturity === m}
                                            onClick={() => patch({ maturity: answer?.maturity === m ? -1 : m })}
                                            className={cn('size-8 rounded-md border text-sm disabled:opacity-60', answer?.maturity === m ? 'border-primary bg-primary/10 font-semibold' : 'hover:bg-muted')}>{m}</button>
                                    ))}
                                </div>
                            )}

                            <div className="grid gap-3 md:grid-cols-2">
                                <details open className="rounded-lg bg-muted/50 p-3 text-sm">
                                    <summary className="cursor-pointer font-medium"><CircleHelp className="mr-1 inline size-4" aria-hidden />{t('asm.iv.guidance')}</summary>
                                    <p className="mt-2 whitespace-pre-line text-muted-foreground">{tx(item.question.guidance, lang)}</p>
                                </details>
                                <details open className="rounded-lg bg-muted/50 p-3 text-sm">
                                    <summary className="cursor-pointer font-medium"><Paperclip className="mr-1 inline size-4" aria-hidden />{t('asm.iv.evidence_expected')}</summary>
                                    <p className="mt-2 text-muted-foreground">{tx(item.question.evidence, lang)}</p>
                                    <p className="mt-2 text-xs"><b>{t('asm.remediation')}:</b> {tx(item.question.remediation, lang)}</p>
                                </details>
                            </div>

                            <EvidenceLinks org={interview.assessment.org_id} links={item.question.openedge_evidence} modules={interview.evidence_modules} />

                            <NotesField key={item.key} initial={answer?.notes ?? ''} writable={writable} inputRef={notesRef} onSave={(notes) => patch({ notes })} />

                            <EvidencePanel org={org} id={id} item={item} writable={writable} online={online}
                                onKept={() => void qc.invalidateQueries({ queryKey: ['asm', 'uploads', org, id] })} />
                            <CommentsPanel key={item.key} org={org} id={id} item={item} canComment={interview.assessment.status !== 'frozen'} count={answer?.comments ?? 0} />

                            <div className="sticky bottom-0 -mx-4 flex items-center gap-2 border-t bg-card/95 px-4 py-3 backdrop-blur sm:-mx-6 sm:px-6">
                                <Button variant="outline" onClick={() => step(-1)} aria-label={t('asm.iv.prev')}><ChevronLeft className="size-4" aria-hidden /><span className="hidden sm:inline">{t('asm.iv.prev')}</span></Button>
                                <Button variant={answer?.flagged ? 'default' : 'outline'} disabled={!writable} aria-pressed={!!answer?.flagged} onClick={() => patch({ flagged: !answer?.flagged })}>
                                    <Flag className="size-4 sm:mr-1" aria-hidden /><span className="sr-only sm:not-sr-only">{t('asm.iv.flag')}</span></Button>
                                <Button variant={answer?.skipped ? 'default' : 'outline'} disabled={!writable} aria-pressed={!!answer?.skipped} onClick={() => patch({ skipped: !answer?.skipped }, !answer?.skipped)}>
                                    <SkipForward className="size-4 sm:mr-1" aria-hidden /><span className="sr-only sm:not-sr-only">{t('asm.iv.skip')}</span></Button>
                                <Button variant="ghost" className="hidden sm:inline-flex" onClick={() => { const n = nextUnanswered(items, answers, idx); if (n >= 0) go(n); }}>{t('asm.iv.next_open')}</Button>
                                <Button className="ml-auto" onClick={() => step(1)} aria-label={t('asm.iv.next')}><span className="hidden sm:inline">{t('asm.iv.next')}</span><ChevronRight className="size-4" aria-hidden /></Button>
                            </div>
                        </article>
                    </div>
                </div>
    );
}

/** The notes of a question, saved a moment after typing stops. */
function NotesField({ initial, writable, inputRef, onSave }: {
    initial: string; writable: boolean; inputRef: React.RefObject<HTMLTextAreaElement | null>; onSave: (notes: string) => void;
}) {
    const { t } = useTranslation();
    const [notes, setNotes] = useState(initial);
    const saved = useRef(initial);
    const save = useRef(onSave);
    useEffect(() => {
        save.current = onSave;
    });
    useEffect(() => {
        if (!writable || notes === saved.current) return;
        const h = setTimeout(() => {
            saved.current = notes;
            save.current(notes);
        }, 800);
        return () => clearTimeout(h);
    }, [notes, writable]);
    return (
        <div className="grid gap-1">
            <label htmlFor="iv-notes" className="text-sm font-medium">{t('asm.iv.notes')} <kbd className="text-[10px] text-muted-foreground">E</kbd></label>
            <Textarea id="iv-notes" ref={inputRef} rows={3} value={notes} disabled={!writable} onChange={(e) => setNotes(e.target.value)}
                onBlur={() => { if (writable && notes !== saved.current) { saved.current = notes; save.current(notes); } }}
                placeholder={t('asm.iv.notes_placeholder')} />
        </div>
    );
}

function InterviewHeader({ interview, done, total, pct, flagged, sync, online, uploadsWaiting, writable, onList, onHelp, autoAdvance, setAutoAdvance, filter, setFilter }: {
    interview: Interview; done: number; total: number; pct: number; flagged: number;
    sync: { pending: number; sending: boolean; failing: boolean }; online: boolean; uploadsWaiting: number; writable: boolean;
    onList: () => void; onHelp: () => void; autoAdvance: boolean; setAutoAdvance: (v: boolean) => void; filter: Filter; setFilter: (f: Filter) => void;
}) {
    const { t } = useTranslation();
    const a = interview.assessment;
    const waiting = sync.pending + uploadsWaiting;
    return (
        <div className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
                <Button asChild variant="ghost" size="sm"><Link to={`/assessments/${a.id}`}><ArrowLeft className="mr-1 size-4" aria-hidden />{a.number}</Link></Button>
                <h1 className="min-w-0 flex-1 truncate text-lg font-semibold">{a.title}</h1>
                <span role="status" aria-live="polite" data-testid="sync-state" className="flex items-center gap-1 text-xs text-muted-foreground">
                    {!online || sync.failing ? <><CloudOff className="size-4 text-status-warning" aria-hidden />{t('asm.iv.offline', { count: waiting })}</>
                        : sync.sending ? <><Loader2 className="size-4 animate-spin" aria-hidden />{t('asm.iv.saving')}</>
                            : waiting > 0 ? <>{t('asm.iv.waiting', { count: waiting })}</>
                                : <><Check className="size-4 text-status-good" aria-hidden />{t('asm.iv.saved')}</>}
                </span>
                <Button variant="outline" size="sm" className="lg:hidden" onClick={onList}><List className="mr-1 size-4" aria-hidden />{t('asm.iv.list')}</Button>
                <Button variant="ghost" size="icon" className="hidden sm:inline-flex" onClick={onHelp} aria-label={t('asm.iv.shortcuts')}><Keyboard className="size-4" aria-hidden /></Button>
            </div>
            {!writable && <p className="rounded-md border border-status-info/40 bg-status-info/10 px-3 py-2 text-sm">{a.status === 'in_progress' ? t('asm.iv.read_only') : t('asm.iv.closed', { status: t(`asm.status.${a.status}`) })}</p>}
            <div className="flex flex-wrap items-center gap-3">
                <div className="h-2 min-w-40 flex-1 overflow-hidden rounded-full bg-muted" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} aria-label={t('asm.progress')}>
                    <div className="h-full bg-primary transition-all" style={{ width: `${pct}%` }} />
                </div>
                <span className="text-sm tabular-nums" data-testid="progress">{t('asm.iv.progress', { done, total, pct })}</span>
                {flagged > 0 && <span className="text-xs text-status-warning">{t('asm.iv.flagged', { count: flagged })}</span>}
                <select aria-label={t('asm.iv.filter')} className="h-8 rounded-md border border-input bg-background px-2 text-xs" value={filter} onChange={(e) => setFilter(e.target.value as Filter)}>
                    <option value="all">{t('asm.iv.filter_all')}</option><option value="open">{t('asm.iv.filter_open')}</option><option value="flagged">{t('asm.iv.filter_flagged')}</option>
                </select>
                <label className="flex items-center gap-1 text-xs"><input type="checkbox" checked={autoAdvance} onChange={(e) => setAutoAdvance(e.target.checked)} />{t('asm.iv.auto_advance')}</label>
            </div>
        </div>
    );
}

function ShortcutHelp({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation();
    const rows: [string, string][] = [['Y / S', t('asm.value.yes')], ['P', t('asm.value.partial')], ['N', t('asm.value.no')], ['X / A', t('asm.value.na')],
        ['0–5', t('asm.iv.maturity')], ['→ J Enter', t('asm.iv.next')], ['← K', t('asm.iv.prev')], ['U', t('asm.iv.next_open')], ['F', t('asm.iv.flag')],
        ['-', t('asm.iv.skip')], ['E', t('asm.iv.notes')], ['Esc', t('asm.iv.leave_field')], ['Ctrl+Enter', t('asm.iv.next_from_field')], ['?', t('asm.iv.shortcuts')]];
    return (
        <div className="relative rounded-lg border bg-card p-3 text-sm" role="region" aria-label={t('asm.iv.shortcuts')}>
            <button type="button" className="absolute right-2 top-2" aria-label={t('common.close')} onClick={onClose}><X className="size-4" aria-hidden /></button>
            <dl className="grid grid-cols-2 gap-x-4 gap-y-1 sm:grid-cols-4">
                {rows.map(([k, v]) => <div key={k} className="flex gap-2"><dt><kbd className="rounded border px-1 font-mono text-xs">{k}</kbd></dt><dd className="text-muted-foreground">{v}</dd></div>)}
            </dl>
        </div>
    );
}

function QuestionList({ items, answers, current, visible, lang, className, onPick }: {
    items: Item[]; answers: Record<string, Partial<Answer>>; current: number; visible: number[]; lang: string; className?: string; onPick: (i: number) => void;
}) {
    const { t } = useTranslation();
    const ref = useRef<HTMLButtonElement>(null);
    useEffect(() => {
        ref.current?.scrollIntoView?.({ block: 'nearest' });
    }, [current]);
    const heads = new Set<number>();
    visible.forEach((i, n) => {
        const g = (x: number) => `${items[x].framework.key}|${items[x].zone?.id ?? 0}|${items[x].domain}`;
        if (n === 0 || g(i) !== g(visible[n - 1])) heads.add(i);
    });
    return (
        <nav aria-label={t('asm.iv.list')} className={cn('max-h-[calc(100vh-12rem)] overflow-y-auto rounded-xl border bg-card p-2 lg:sticky lg:top-4', className)}>
            <ul className="space-y-0.5">
                {visible.map((i) => {
                    const it = items[i];
                    const a = answers[it.key];
                    const head = heads.has(i);
                    const done = isAnswered(it.question, a);
                    const tone = a?.value === 'yes' ? 'bg-status-good' : a?.value === 'partial' ? 'bg-status-warning' : a?.value === 'no' ? 'bg-status-critical' : done ? 'bg-status-neutral' : 'border border-muted-foreground/40';
                    return (
                        <li key={it.key}>
                            {head && <div className="mt-2 px-2 pb-1 text-[11px] font-semibold uppercase tracking-wide text-muted-foreground">
                                {it.zone ? `${it.zone.name} · ` : ''}{tx(it.framework.domains.find((d) => d.key === it.domain)?.name, lang)}</div>}
                            <button ref={i === current ? ref : undefined} type="button" onClick={() => onPick(i)} aria-current={i === current ? 'step' : undefined}
                                className={cn('flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-xs hover:bg-muted', i === current && 'bg-muted font-semibold')}>
                                <span className={cn('size-2.5 shrink-0 rounded-full', tone)} aria-hidden />
                                <span className="font-mono">{it.question.id}</span>
                                <span className="min-w-0 flex-1 truncate text-muted-foreground">{tx(it.question.text, lang)}</span>
                                {a?.flagged && <Flag className="size-3 shrink-0 text-status-warning" aria-label={t('asm.iv.flag')} />}
                                {a?.skipped && <SkipForward className="size-3 shrink-0 text-muted-foreground" aria-label={t('asm.iv.skip')} />}
                            </button>
                        </li>
                    );
                })}
            </ul>
        </nav>
    );
}

function EvidencePanel({ org, id, item, writable, online, onKept }: { org: number; id: number; item: Item; writable: boolean; online: boolean; onKept: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const ev = useQuery({ queryKey: ['asm', 'evidence', org, id], queryFn: () => assessmentApi.evidence(org, id), enabled: online, staleTime: 30_000 });
    const [busy, setBusy] = useState(false);
    const mine: Evidence[] = (ev.data ?? []).filter((e) => e.framework === item.framework.key && e.question_id === item.question.id && e.zone_id === (item.zone?.id ?? 0));
    const fileRef = useRef<HTMLInputElement>(null);
    const camRef = useRef<HTMLInputElement>(null);
    const add = async (files: FileList | null) => {
        if (!files?.length) return;
        setBusy(true);
        for (const f of Array.from(files)) {
            const clientId = newClientId();
            const meta = { framework: item.framework.key, question_id: item.question.id, zone_id: item.zone?.id ?? 0 };
            try {
                if (!online) throw new Error('offline');
                const form = new FormData();
                form.append('file', f);
                form.append('framework', meta.framework);
                form.append('question_id', meta.question_id);
                form.append('zone_id', String(meta.zone_id));
                form.append('client_id', clientId);
                await assessmentApi.uploadEvidence(org, id, form);
            } catch (e) {
                const status = (e as { response?: { status?: number } })?.response?.status;
                if (status && status < 500) {
                    showApiError(e, t('asm.iv.upload_refused', { name: f.name }));
                    continue;
                }
                const kept = await keepUpload({ client_id: clientId, org, assessment: id, ...meta, name: f.name, type: f.type, note: '', blob: f, added: new Date().toISOString() });
                if (kept) showApiInfo(t('asm.iv.upload_kept', { name: f.name }));
                else showApiError(e, t('asm.iv.upload_failed', { name: f.name }));
                onKept();
            }
        }
        setBusy(false);
        void qc.invalidateQueries({ queryKey: ['asm', 'evidence', org, id] });
    };
    return (
        <section className="space-y-2" aria-label={t('asm.iv.evidence')}>
            <div className="flex flex-wrap items-center gap-2">
                <h3 className="text-sm font-medium">{t('asm.iv.evidence')}</h3>
                {writable && <>
                    <input ref={camRef} type="file" accept="image/*" capture="environment" className="hidden" onChange={(e) => { void add(e.target.files); e.target.value = ''; }} />
                    <input ref={fileRef} type="file" multiple accept="image/*,application/pdf,text/plain,text/csv,.csv,.docx,.xlsx,.pptx,.zip" className="hidden" data-testid="evidence-input"
                        onChange={(e) => { void add(e.target.files); e.target.value = ''; }} />
                    <Button size="sm" variant="outline" disabled={busy} onClick={() => camRef.current?.click()}><Camera className="mr-1 size-4" aria-hidden />{t('asm.iv.photo')}</Button>
                    <Button size="sm" variant="outline" disabled={busy} onClick={() => fileRef.current?.click()}><Paperclip className="mr-1 size-4" aria-hidden />{t('asm.iv.file')}</Button>
                    {busy && <Loader2 className="size-4 animate-spin" aria-label={t('asm.iv.saving')} />}
                </>}
            </div>
            {mine.length > 0 && (
                <ul className="flex flex-wrap gap-2">
                    {mine.map((e) => (
                        <li key={e.id} className="flex items-center gap-1 rounded-md border px-2 py-1 text-xs">
                            <Paperclip className="size-3" aria-hidden />
                            <button type="button" className="max-w-48 truncate hover:underline" onClick={async () => {
                                const b = await assessmentApi.evidenceBlob(org, id, e.id);
                                window.open(URL.createObjectURL(b), '_blank', 'noopener');
                            }}>{e.filename}</button>
                        </li>
                    ))}
                </ul>
            )}
        </section>
    );
}

function CommentsPanel({ org, id, item, canComment, count }: { org: number; id: number; item: Item; canComment: boolean; count: number }) {
    const { t, i18n } = useTranslation();
    const [open, setOpen] = useState(false);
    const [body, setBody] = useState('');
    const key = { framework: item.framework.key, question_id: item.question.id, zone_id: item.zone?.id ?? 0 };
    const list = useQuery({ queryKey: ['asm', 'comments', org, id, item.key], queryFn: () => assessmentApi.comments(org, id, key), enabled: open });
    const [extra, setExtra] = useState<Comment[]>([]);
    const send = async () => {
        try {
            const c = await assessmentApi.addComment(org, id, { ...key, body });
            setExtra((x) => [...x, c]);
            setBody('');
        } catch (e) {
            showApiError(e, t('asm.iv.comment_failed'));
        }
    };
    const all = [...(list.data ?? []), ...extra.filter((c) => !(list.data ?? []).some((x) => x.id === c.id))];
    return (
        <details className="rounded-lg border p-3 text-sm" open={open} onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}>
            <summary className="cursor-pointer font-medium"><MessageSquare className="mr-1 inline size-4" aria-hidden />{t('asm.iv.comments', { count: Math.max(count, all.length) })}</summary>
            <ul className="mt-2 space-y-2">
                {all.map((c) => <li key={c.id}><span className="font-medium">{c.by}</span> <span className="text-xs text-muted-foreground">{new Date(c.at).toLocaleString(i18n.language)}</span><p className="whitespace-pre-line">{c.body}</p></li>)}
            </ul>
            {canComment && (
                <div className="mt-2 flex gap-2">
                    <Textarea rows={2} value={body} onChange={(e) => setBody(e.target.value)} aria-label={t('asm.iv.comment_add')} placeholder={t('asm.iv.comment_placeholder')} />
                    <Button size="sm" disabled={!body.trim()} onClick={() => void send()}>{t('asm.iv.comment_send')}</Button>
                </div>
            )}
        </details>
    );
}
