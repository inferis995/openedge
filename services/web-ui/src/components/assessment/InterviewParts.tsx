// The parts of the interview around the question: the list of the questions,
// the notes, the evidence, the comments, the keyboard.
import { useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeft, ArrowRight, Camera, Check, ChevronRight, Circle, Flag, Keyboard, Loader2, Paperclip, SkipForward } from '@/components/icons';
import { assessmentApi, type Answer, type Comment, type Evidence } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { ErrorState } from '@/components/ui/page-state';
import { Textarea } from '@/components/ui/textarea';
import { isAnswered, tx, type Item } from '@/lib/assessment';
import { keepUpload, newClientId } from '@/lib/assessmentQueue';
import { showApiError, showApiInfo } from '@/lib/api-error-handler';
import { formatBytes } from '@/lib/format';
import { cn } from '@/lib/utils';
import { fmtWhen } from './format';

export type InterviewFilter = 'all' | 'open' | 'flagged';
type Answers = Record<string, Partial<Answer>>;

/** A key's legend: only where there is a keyboard to press it on. */
export function Key({ children }: { children: ReactNode }) {
    return <kbd aria-hidden className="hidden min-w-5 items-center justify-center rounded border border-input/70 px-1 font-sans text-xs font-normal text-muted-foreground [@media(hover:hover)]:inline-flex">{children}</kbd>;
}

export interface QuestionListProps {
    items: Item[]; answers: Answers; current: number; visible: number[]; lang: string; onPick: (i: number) => void;
    filter: InterviewFilter; setFilter: (f: InterviewFilter) => void; open: number; flagged: number;
    autoAdvance: boolean; setAutoAdvance: (v: boolean) => void; onKeys: () => void;
}

/** The questions by domain: which have an answer, which one, which to come back to. */
export function QuestionList({ items, answers, current, visible, lang, onPick, filter, setFilter, open, flagged, autoAdvance, setAutoAdvance, onKeys, className }: QuestionListProps & { className?: string }) {
    const { t } = useTranslation();
    const ref = useRef<HTMLButtonElement>(null);
    useEffect(() => {
        ref.current?.scrollIntoView?.({ block: 'nearest' });
    }, [current]);
    const group = (i: number) => `${items[i].framework.key}|${items[i].zone?.id ?? 0}|${items[i].domain}`;
    const word = (it: Item, a: Partial<Answer> | undefined) => {
        if (!isAnswered(it.question, a)) return '';
        return it.question.answer === 'maturity' && a?.value !== 'na' ? t('asm.iv.level_short', { level: a?.maturity }) : t(`asm.value.${a?.value}`);
    };
    return (
        <nav aria-label={t('asm.iv.list')} className={cn('flex min-h-0 flex-col', className)}>
            <div className="border-b p-2">
                <NativeSelect className="w-full" aria-label={t('asm.iv.filter')} value={filter} onChange={(e) => setFilter(e.target.value as InterviewFilter)}>
                    <option value="all">{t('asm.iv.filter_all', { count: items.length })}</option>
                    <option value="open">{t('asm.iv.filter_open', { count: open })}</option>
                    <option value="flagged">{t('asm.iv.filter_flagged', { count: flagged })}</option>
                </NativeSelect>
            </div>
            {visible.length === 0 && <p className="flex-1 px-4 py-3 text-sm text-muted-foreground">{t('asm.iv.filter_none')}</p>}
            <ul className={cn('min-h-0 flex-1 overflow-y-auto pb-1 [scrollbar-width:thin]', visible.length === 0 && 'hidden')}>
                {visible.map((i, n) => {
                    const it = items[i];
                    const a = answers[it.key];
                    const done = isAnswered(it.question, a);
                    const Mark = done ? Check : Circle;
                    return (
                        <li key={it.key}>
                            {(n === 0 || group(i) !== group(visible[n - 1])) && <p className="px-3 pb-1 pt-3 text-xs font-semibold">
                                {it.zone && <span className="block font-normal text-muted-foreground">{it.zone.name}</span>}{tx(it.framework.domains.find((d) => d.key === it.domain)?.name, lang)}</p>}
                            <button ref={i === current ? ref : undefined} type="button" onClick={() => onPick(i)} aria-current={i === current ? 'step' : undefined}
                                className={cn('flex w-full items-start gap-2 border-l-2 py-1.5 pl-2.5 pr-3 text-left focus-visible:-outline-offset-2 max-lg:py-2.5', i === current ? 'border-primary bg-primary/10' : 'border-transparent hover:bg-accent')}>
                                <Mark className={cn('mt-0.5 size-4 shrink-0', done ? 'text-muted-foreground' : 'text-primary')} aria-hidden />
                                <span className="min-w-0 flex-1">
                                    <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
                                        <span className="min-w-0 truncate">{it.question.id}</span>
                                        {a?.flagged && <Flag className="size-3.5 shrink-0 text-status-warning" aria-label={t('asm.iv.flag')} />}
                                        {a?.skipped && <SkipForward className="size-3.5 shrink-0" aria-label={t('asm.iv.skipped')} />}
                                        <span className="ml-auto shrink-0">{word(it, a)}</span>
                                    </span>
                                    <span className={cn('block truncate text-sm', i === current && 'font-medium')}>{tx(it.question.text, lang)}</span>
                                </span>
                            </button>
                        </li>
                    );
                })}
            </ul>
            <div className="flex items-center justify-between gap-2 border-t px-3 py-1.5">
                <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={autoAdvance} onChange={(e) => setAutoAdvance(e.target.checked)} />{t('asm.iv.auto_advance')}</label>
                <span className="hidden [@media(hover:hover)]:block"><IconButton size="sm" icon={Keyboard} label={t('asm.iv.shortcuts')} onClick={onKeys} /></span>
            </div>
        </nav>
    );
}

/** The notes of a question, saved a moment after typing stops. */
export function NotesField({ initial, writable, inputRef, onSave }: {
    initial: string; writable: boolean; inputRef: RefObject<HTMLTextAreaElement | null>; onSave: (notes: string) => void;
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
        <div className="grid gap-1.5">
            <label htmlFor="iv-notes" className="flex items-center gap-2 text-sm font-semibold">{t('asm.iv.notes')} <Key>E</Key></label>
            <Textarea id="iv-notes" ref={inputRef} rows={3} value={notes} disabled={!writable} onChange={(e) => setNotes(e.target.value)}
                onBlur={() => { if (writable && notes !== saved.current) { saved.current = notes; save.current(notes); } }}
                placeholder={writable ? t('asm.iv.notes_placeholder') : undefined} />
        </div>
    );
}

/** Photos and documents of a question; without network they wait on the device. */
export function EvidencePanel({ org, id, item, writable, online, onKept }: { org: number; id: number; item: Item; writable: boolean; online: boolean; onKept: () => void }) {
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
    const open = async (e: Evidence) => {
        try {
            window.open(URL.createObjectURL(await assessmentApi.evidenceBlob(org, id, e.id)), '_blank', 'noopener');
        } catch (err) {
            showApiError(err, t('asm.download_failed'));
        }
    };
    return (
        <section className="space-y-2" aria-label={t('asm.iv.evidence')}>
            <h3 className="text-sm font-semibold">{t('asm.iv.evidence')}</h3>
            {mine.length > 0 && (
                <ul className="divide-y rounded-md border">
                    {mine.map((e) => (
                        <li key={e.id} className="flex items-center justify-between gap-3 px-3 py-2 text-sm">
                            <button type="button" className="min-w-0 truncate text-left text-primary underline-offset-2 hover:underline" onClick={() => void open(e)}>{e.filename}</button>
                            <span className="shrink-0 text-xs text-muted-foreground">{formatBytes(e.size)}</span>
                        </li>
                    ))}
                </ul>
            )}
            {writable ? (
                <div className="flex flex-wrap items-center gap-2">
                    <input ref={camRef} type="file" accept="image/*" capture="environment" className="hidden" onChange={(e) => { void add(e.target.files); e.target.value = ''; }} />
                    <input ref={fileRef} type="file" multiple accept="image/*,application/pdf,text/plain,text/csv,.csv,.docx,.xlsx,.pptx,.zip" className="hidden" data-testid="evidence-input"
                        onChange={(e) => { void add(e.target.files); e.target.value = ''; }} />
                    <Button variant="outline" className="max-lg:h-11" disabled={busy} onClick={() => camRef.current?.click()}><Camera className="size-4" aria-hidden />{t('asm.iv.photo')}</Button>
                    <Button variant="outline" className="max-lg:h-11" disabled={busy} onClick={() => fileRef.current?.click()}><Paperclip className="size-4" aria-hidden />{t('asm.iv.file')}</Button>
                    {busy && <Loader2 className="size-4 animate-spin" aria-label={t('asm.iv.saving')} />}
                </div>
            ) : mine.length === 0 && <p className="text-sm text-muted-foreground">{t('asm.no_evidence')}</p>}
        </section>
    );
}

export function CommentsPanel({ org, id, item, canComment, count }: { org: number; id: number; item: Item; canComment: boolean; count: number }) {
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
    const n = Math.max(count, all.length);
    return (
        <details className="group border-t pt-3 text-sm" open={open} onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}>
            <summary className="flex w-fit cursor-pointer list-none items-center gap-1.5 font-semibold max-lg:py-2 [&::-webkit-details-marker]:hidden">
                <ChevronRight className="size-4 transition-transform group-open:rotate-90" aria-hidden />{n > 0 ? t('asm.iv.comments', { count: n }) : t('asm.iv.comments_none')}
            </summary>
            {list.error && !list.data ? <ErrorState error={list.error} onRetry={() => void list.refetch()} className="mt-2 py-4" /> : (
                <ul className="mt-2 space-y-3">
                    {all.map((c) => <li key={c.id}><p><span className="font-medium">{c.by}</span> <span className="text-xs text-muted-foreground">{fmtWhen(c.at, i18n.language)}</span></p><p className="whitespace-pre-line">{c.body}</p></li>)}
                </ul>
            )}
            {canComment && (
                <div className="mt-3 space-y-2">
                    <Textarea rows={2} value={body} onChange={(e) => setBody(e.target.value)} aria-label={t('asm.iv.comment_add')} placeholder={t('asm.iv.comment_placeholder')} />
                    <Button size="sm" variant="outline" disabled={!body.trim()} onClick={() => void send()}>{t('asm.iv.comment_send')}</Button>
                </div>
            )}
        </details>
    );
}

export function ShortcutHelp({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation();
    const rows: [ReactNode[], string][] = [
        [['Y', 'S'], t('asm.value.yes')], [['P'], t('asm.value.partial')], [['N'], t('asm.value.no')], [['X', 'A'], t('asm.value.na')], [['0 – 5'], t('asm.iv.maturity')],
        [[<ArrowRight key="r" className="size-3.5" aria-label={t('asm.iv.key_right')} />, 'J', 'Enter'], t('asm.iv.next')], [[<ArrowLeft key="l" className="size-3.5" aria-label={t('asm.iv.key_left')} />, 'K'], t('asm.iv.prev')],
        [['U'], t('asm.iv.next_open')], [['F'], t('asm.iv.flag')], [['-'], t('asm.iv.skip')], [['E'], t('asm.iv.notes')],
        [['Esc'], t('asm.iv.leave_field')], [['Ctrl + Enter'], t('asm.iv.next_from_field')], [['?'], t('asm.iv.shortcuts')],
    ];
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{t('asm.iv.shortcuts')}</DialogTitle><DialogDescription>{t('asm.iv.shortcuts_help')}</DialogDescription></DialogHeader>
                <dl className="grid gap-x-10 text-sm sm:grid-cols-2">
                    {rows.map(([keys, label]) => (
                        <div key={label} className="flex min-h-9 items-center justify-between gap-4 border-b py-1.5">
                            <dt>{label}</dt>
                            <dd className="flex shrink-0 gap-1">{keys.map((k, i) => <kbd key={i} className="inline-flex h-6 min-w-6 items-center justify-center rounded border border-input bg-muted px-1.5 font-sans text-xs">{k}</kbd>)}</dd>
                        </div>
                    ))}
                </dl>
            </DialogContent>
        </Dialog>
    );
}
