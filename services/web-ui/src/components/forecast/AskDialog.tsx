import { useEffect, useState, type ReactNode } from 'react';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { CalendarClock, Loader2, Sigma } from '@/components/icons';
import { energyApi } from '@/api/energy';
import { outlookApi, type AskAbout, type Question, type QuestionInput, type Suggestion } from '@/api/outlook';
import { TagPicker } from '@/components/automation/common';
import { OutlookAnswer } from '@/components/forecast/OutlookAnswer';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { useNow } from '@/hooks/useNow';
import { useOrgModules } from '@/hooks/useOrgModules';
import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { amount, asked, askText, draftOf, emptyDraft, exactly, mistake, type Draft } from '@/lib/outlookUi';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

const PERIODS: Draft['period'][] = ['week', 'month', 'quarter', 'year', 'custom'];
const NOTIFY_DAYS = [1, 3, 7, 14, 30];

/** The value, a little after it stops changing. */
function useSettled<T>(value: T, ms: number): T {
    const [settled, setSettled] = useState(value);
    useEffect(() => {
        const timer = window.setTimeout(() => setSettled(value), ms);
        return () => window.clearTimeout(timer);
    }, [value, ms]);
    return settled;
}

/**
 * A question about the future, guided: what it is about, what to know, and the
 * answer straight away, before anything is saved. The targets the plant already
 * has (its alarm limits) are one click away.
 */
export function AskDialog({ start, edit, onClose }: { start?: Partial<Draft>; edit?: Question; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const modules = useOrgModules(selectedOrgId);
    const [draft, setDraft] = useState<Draft>(() => (edit ? draftOf(edit, lang) : emptyDraft(start)));
    const [saving, setSaving] = useState(false);
    const now = useNow(60_000);
    const set = (over: Partial<Draft>) => setDraft(d => ({ ...d, ...over }));

    const { data: meters = [] } = useQuery({
        queryKey: ['energy-meters', selectedOrgId], queryFn: energyApi.meters, staleTime: 60_000, retry: false,
        enabled: !modules || modules.has('energy'),
    });
    const measured = meters.filter(m => m.enabled);

    const chosen = draft.about === 'tag' ? draft.tagId : draft.meterId;
    const { data: about, error: aboutError } = useQuery({
        queryKey: ['forecast-ask-about', draft.about, chosen],
        queryFn: () => outlookApi.suggestions(draft.about === 'tag' ? { tag_id: chosen } : { meter_id: chosen }),
        enabled: !!chosen, staleTime: 60_000, retry: false,
    });
    // One thing to ask: no need to choose it.
    const only = about && about.can_reach !== about.can_total ? (about.can_reach ? 'reach' : 'total') : undefined;
    const kind = draft.kind && about && (draft.kind === 'reach' ? about.can_reach : about.can_total) ? draft.kind : only;
    const full: Draft = { ...draft, kind };
    const input = about ? asked(full, lang, now) : undefined;
    const wrong = about ? mistake(full, lang, now) : undefined;
    const carrier = (id?: number) => meters.find(m => m.id === id)?.carrier;

    const settled = useSettled(input ? JSON.stringify(input) : '', 400);
    const { data: preview, error, isFetching } = useQuery({
        queryKey: ['forecast-preview', settled],
        queryFn: ({ signal }) => outlookApi.preview(JSON.parse(settled) as QuestionInput, signal),
        enabled: !!settled, placeholderData: keepPreviousData, retry: false, staleTime: 60_000,
    });
    const waiting = isFetching || (!!input && settled !== JSON.stringify(input));

    const save = async () => {
        if (!input) return;
        setSaving(true);
        // A total without a limit has nothing to warn about.
        const canNotify = kind === 'reach' || input.target !== undefined;
        const q: QuestionInput = { ...input, name: draft.name.trim() || undefined, notify: draft.notify && canNotify, notify_days: draft.notifyDays };
        try {
            await (edit ? outlookApi.update(edit.id, q) : outlookApi.create(q));
            await Promise.all([qc.invalidateQueries({ queryKey: ['forecast-questions'] }), qc.invalidateQueries({ queryKey: ['forecast-upcoming'] })]);
            toast.success(t('outlook.saved'));
            onClose();
        } catch (e) {
            showApiError(e, t('forecast.failed'));
        } finally {
            setSaving(false);
        }
    };

    const suggested = (about?.suggestions ?? []).filter(s => s.kind === kind && s.kind === 'reach');
    const choose = (s: Suggestion) => set({
        kind: s.kind, direction: s.direction, target: s.target === undefined ? '' : s.target.toLocaleString(lang, { maximumFractionDigits: 10, useGrouping: false }),
    });

    return (
        <Dialog open onOpenChange={o => { if (!o) onClose(); }}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t(edit ? 'outlook.edit_title' : 'outlook.ask_title')}</DialogTitle>
                    <DialogDescription>{t('outlook.ask_intro')}</DialogDescription>
                </DialogHeader>

                <Step label={t('outlook.step_about')}>
                    {measured.length > 0 && (
                        <div className="grid grid-cols-2 gap-1 rounded-md bg-muted p-1 text-sm" role="group" aria-label={t('outlook.step_about')}>
                            {(['tag', 'meter'] as const).map(a => (
                                <button key={a} type="button" aria-pressed={draft.about === a}
                                    onClick={() => set({ about: a, kind: a === 'meter' ? 'total' : undefined, target: '', direction: undefined })}
                                    className={cn('rounded px-3 py-1.5 transition-colors', draft.about === a ? 'bg-background font-medium shadow-sm' : 'text-muted-foreground hover:text-foreground')}>
                                    {t(`outlook.about_${a}`)}
                                </button>
                            ))}
                        </div>
                    )}
                    {draft.about === 'tag'
                        ? <TagPicker value={draft.tagId} onChange={id => set({ tagId: id, target: '', direction: undefined, keepJumps: false })} placeholder={t('outlook.choose_tag')} />
                        : (
                            <Select value={draft.meterId ? String(draft.meterId) : ''} 
                                // A limit of electricity is not one of gas.
                                onValueChange={v => set({ meterId: Number(v), kind: 'total', ...(carrier(draft.meterId) !== carrier(Number(v)) && { target: '' }) })}>
                                <SelectTrigger aria-label={t('outlook.about_meter')}><SelectValue placeholder={t('outlook.choose_meter')} /></SelectTrigger>
                                <SelectContent>{measured.map(m => <SelectItem key={m.id} value={String(m.id)}>{m.name}</SelectItem>)}</SelectContent>
                            </Select>
                        )}
                    {aboutError && <p className="text-sm text-destructive">{formatApiError(aboutError).message}</p>}
                    {about && <AboutNote about={about} />}
                </Step>

                {about && (about.can_reach || about.can_total) && about.recorded && (
                    <Step label={t('outlook.step_what')}>
                        {!only && (
                            <div className="grid gap-2 sm:grid-cols-2">
                                <Choice icon={CalendarClock} active={kind === 'reach'} title={t('outlook.kind_reach')} hint={t('outlook.kind_reach_hint')}
                                    onClick={() => set({ kind: 'reach', target: '', direction: undefined })} />
                                <Choice icon={Sigma} active={kind === 'total'} title={t('outlook.kind_total')} hint={t('outlook.kind_total_hint')}
                                    onClick={() => set({ kind: 'total', target: '', direction: undefined })} />
                            </div>
                        )}
                        {kind === 'reach' && (
                            <div className="space-y-2">
                                <Label htmlFor="ask-target">{t('outlook.target')}</Label>
                                <div className="flex items-center gap-2">
                                    <Input id="ask-target" inputMode="decimal" className="max-w-40" value={draft.target} autoComplete="off"
                                        onChange={e => set({ target: e.target.value, direction: undefined })} />
                                    <span className="text-sm text-muted-foreground">{about.unit}</span>
                                </div>
                                <Mistake what={wrong} />
                                {suggested.length > 0 && (
                                    <div className="flex flex-wrap items-center gap-1.5">
                                        {suggested.map(s => (
                                            <Button key={`${s.why}:${s.target}:${s.direction}`} type="button" size="sm" variant="outline" className="h-7 text-xs" onClick={() => choose(s)}>
                                                {t(`outlook.suggest_${s.why}`, { value: exactly(s.target ?? 0, about.unit, lang), message: s.message || t(s.direction === 'down' ? 'forecast.limit_low' : 'forecast.limit_high') })}
                                            </Button>
                                        ))}
                                    </div>
                                )}
                            </div>
                        )}
                        {kind === 'total' && (
                            <div className="grid gap-3 sm:grid-cols-2">
                                <div className="space-y-2">
                                    <Label>{t('outlook.period')}</Label>
                                    <Select value={draft.period} onValueChange={v => set({ period: v as Draft['period'] })}>
                                        <SelectTrigger aria-label={t('outlook.period')}><SelectValue /></SelectTrigger>
                                        <SelectContent>{PERIODS.map(p => <SelectItem key={p} value={p}>{t(`outlook.period_${p}`)}</SelectItem>)}</SelectContent>
                                    </Select>
                                </div>
                                {draft.about === 'meter' && (
                                    <div className="space-y-2">
                                        <Label>{t('outlook.metric')}</Label>
                                        <Select value={draft.metric} onValueChange={v => set({ metric: v as Draft['metric'], target: '' })}>
                                            <SelectTrigger aria-label={t('outlook.metric')}><SelectValue /></SelectTrigger>
                                            <SelectContent>
                                                <SelectItem value="quantity">{t('outlook.metric_quantity', { unit: about.total_unit })}</SelectItem>
                                                <SelectItem value="cost">{t('outlook.metric_cost')}</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                )}
                                {draft.period === 'custom' && (
                                    <div className="grid grid-cols-2 gap-2 sm:col-span-2">
                                        <div className="space-y-2"><Label htmlFor="ask-from">{t('outlook.from')}</Label><Input id="ask-from" type="date" value={draft.from} onChange={e => set({ from: e.target.value })} /></div>
                                        <div className="space-y-2"><Label htmlFor="ask-to">{t('outlook.to')}</Label><Input id="ask-to" type="date" value={draft.to} min={draft.from} onChange={e => set({ to: e.target.value })} /></div>
                                    </div>
                                )}
                                <div className="space-y-2">
                                    <Label htmlFor="ask-limit">{t('outlook.limit')}</Label>
                                    <div className="flex items-center gap-2">
                                        <Input id="ask-limit" inputMode="decimal" value={draft.target} autoComplete="off" onChange={e => set({ target: e.target.value })} />
                                        <span className="shrink-0 text-sm text-muted-foreground">{draft.metric === 'cost' && draft.about === 'meter' ? preview?.unit : about.total_unit}</span>
                                    </div>
                                </div>
                                <div className="sm:col-span-2 empty:hidden"><Mistake what={wrong} /></div>
                            </div>
                        )}
                    </Step>
                )}

                {settled && input && (
                    <section className="rounded-lg border bg-card p-4" aria-live="polite" aria-busy={waiting}>
                        <p className="mb-2 flex items-center gap-2 text-xs font-medium text-muted-foreground">
                            {t('outlook.answer')}{waiting && <Loader2 className="size-3.5 animate-spin" />}
                        </p>
                        {/* The question as it was understood: 10.000 is ten thousand here and ten elsewhere. */}
                        {preview && !error && <p className="mb-2 text-sm">{askText(preview, t, lang)}</p>}
                        {error && !waiting ? <p className="text-sm text-destructive">{formatApiError(error).message}</p>
                            : preview?.answer
                                ? <div className={cn('transition-opacity', waiting && 'opacity-50')}><OutlookAnswer kind={preview.kind} answer={preview.answer} unit={preview.unit} now={now} /></div>
                                : <div className="h-24" />}
                        {kind === 'reach' && (draft.keepJumps || !!preview?.answer?.skipped) && (
                            <label className="mt-3 flex items-start gap-3 border-t pt-3 text-sm">
                                <Switch checked={draft.keepJumps} onCheckedChange={v => set({ keepJumps: v })} />
                                <span>{t('outlook.keep_jumps')}<span className="block text-xs text-muted-foreground">{t('outlook.keep_jumps_hint')}</span></span>
                            </label>
                        )}
                    </section>
                )}

                {input && (
                    <Step label={t('outlook.step_keep')}>
                        <Input value={draft.name} maxLength={160} onChange={e => set({ name: e.target.value })} placeholder={t('outlook.name_placeholder')} aria-label={t('outlook.name')} />
                        <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
                            <label className="flex items-center gap-3">
                                <Switch checked={draft.notify && (kind === 'reach' || input.target !== undefined)} disabled={kind === 'total' && input.target === undefined}
                                    onCheckedChange={v => set({ notify: v })} />
                                {t(kind === 'total' ? 'outlook.notify_total' : 'outlook.notify')}
                            </label>
                            {draft.notify && kind === 'reach' && (
                                <Select value={String(draft.notifyDays)} onValueChange={v => set({ notifyDays: Number(v) })}>
                                    <SelectTrigger className="h-8 w-auto gap-2" aria-label={t('outlook.notify')}><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        {[...new Set([...NOTIFY_DAYS, draft.notifyDays])].sort((a, b) => a - b).map(d => <SelectItem key={d} value={String(d)}>{t('outlook.days_before', { count: d })}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            )}
                        </div>
                        <p className="text-xs text-muted-foreground">{t(kind === 'total' && input.target === undefined ? 'outlook.notify_needs_limit' : 'outlook.notify_hint')}</p>
                    </Step>
                )}

                <DialogFooter className="gap-2">
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => void save()} disabled={!input || saving || (!!error && !waiting)}>{t(edit ? 'forecast.save' : 'outlook.follow')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function Step({ label, children }: { label: string; children: ReactNode }) {
    return (
        <section className="space-y-3">
            <h3 className="text-sm font-semibold">{label}</h3>
            {children}
        </section>
    );
}

function Mistake({ what }: { what: ReturnType<typeof mistake> }) {
    const { t } = useTranslation();
    return what ? <p role="alert" className="text-sm text-destructive">{t(`outlook.${what}`)}</p> : null;
}

function Choice({ icon: Icon, title, hint, active, onClick }: { icon: typeof Sigma; title: string; hint: string; active: boolean; onClick: () => void }) {
    return (
        <button type="button" onClick={onClick} aria-pressed={active}
            className={cn('flex items-start gap-3 rounded-lg border p-3 text-left transition-colors hover:bg-muted/50', active && 'border-foreground/40 ring-1 ring-foreground/20')}>
            <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
            <span><span className="block text-sm font-medium">{title}</span><span className="block text-xs text-muted-foreground">{hint}</span></span>
        </button>
    );
}

/** What is known of the tag, or why nothing can be asked of it. */
function AboutNote({ about }: { about: AskAbout }) {
    const { t, i18n } = useTranslation();
    if (!about.recorded) return <p className="text-sm text-status-warning">{t('outlook.not_recorded')}</p>;
    if (!about.can_reach && !about.can_total) return <p className="text-sm text-status-warning">{t('outlook.nothing_to_ask')}</p>;
    const parts = [
        about.place,
        about.current !== undefined && t('outlook.now_at', { value: amount(about.current, about.unit, i18n.language) }),
        t('outlook.history', { count: about.history_days }),
    ].filter(Boolean);
    return <p className="text-xs text-muted-foreground">{parts.join(' · ')}</p>;
}
