import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BookOpenText, FileDown, Pencil, Plus, Settings2, ShieldCheck } from '@/components/icons';

import { CATEGORIES, shiftLogApi, type LogEntry, type LogFilter, type LogSettings, type NewLogEntry } from '@/api/shiftlog';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useSites } from '@/hooks/useSites';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { groupByShift, parseItems, parseLinks, type ShiftGroup } from '@/lib/shiftlog';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The shift logbook (docs/modules/SHIFT_LOG.md): a timeline per shift and
// day, the handover with the incoming operator's acknowledgement. Entries
// are never changed: a correction is a new entry linked to the one it
// corrects.

const ALL = '__all';
/** Today on the clock of who reads: toISOString() would say yesterday until one or two in the morning. */
const today = () => {
    const d = new Date();
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};

const hour = (iso: string, lang: string) => new Date(iso).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' });
const dateHour = (iso: string, lang: string) =>
    new Date(iso).toLocaleString(lang, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

type Draft = { mode: 'note' | 'correction' | 'handover'; ref?: LogEntry; category: string; site: string; text: string; links: string; items: string };

const OpenItems = ({ items }: { items: string[] }) => {
    const { t } = useTranslation();
    if (items.length === 0) return null;
    return (
        <div>
            <p className="font-medium">{t('shiftlog.open_items_title')}</p>
            <ul className="list-disc pl-5">{items.map((it, i) => <li key={i}>{it}</li>)}</ul>
        </div>
    );
};

/** The number of an entry; behind it, what proves it: when it was recorded and its print in the chain. */
function EntryNumber({ e }: { e: LogEntry }) {
    const { t, i18n } = useTranslation();
    const full = (iso: string) => new Date(iso).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'medium' });
    return (
        <Popover>
            <PopoverTrigger className="rounded-sm underline decoration-dotted underline-offset-4 hover:text-foreground">
                {t('shiftlog.entry_no', { n: e.seq })}
            </PopoverTrigger>
            <PopoverContent className="w-96" align="start">
                <DetailList>
                    <DetailItem label={t('shiftlog.occurred')}>{full(e.occurred_at)}</DetailItem>
                    <DetailItem label={t('shiftlog.recorded')}>{full(e.at)}</DetailItem>
                    <DetailItem label={t('shiftlog.hash')}><span className="break-all font-mono text-xs font-normal">{e.hash}</span></DetailItem>
                </DetailList>
            </PopoverContent>
        </Popover>
    );
}

function EntryRow({ e, numberOf, onCorrect, canWrite }: {
    e: LogEntry;
    /** An entry is quoted by its number, not by the id the links carry. */
    numberOf: (id: number) => string;
    onCorrect: (e: LogEntry) => void;
    canWrite: boolean;
}) {
    const { t, i18n } = useTranslation();
    const title = e.kind === 'handover' ? t('shiftlog.handover')
        : e.kind === 'correction' ? t('shiftlog.corrects', { n: e.ref_id ? numberOf(e.ref_id) : '–' })
            : e.kind === 'ack' ? t('shiftlog.acknowledges', { n: e.ref_id ? numberOf(e.ref_id) : '–' }) : null;
    return (
        <li className="grid grid-cols-[2.75rem_minmax(0,1fr)_auto] gap-x-3 px-4 py-2.5 text-sm sm:gap-x-5">
            <time dateTime={e.occurred_at} className="text-muted-foreground">{hour(e.occurred_at, i18n.language)}</time>
            <div className="min-w-0 space-y-1">
                {title && <p className="font-semibold">{title}</p>}
                <p className="whitespace-pre-wrap break-words">{e.text}</p>
                <OpenItems items={e.open_items} />
                {e.kind === 'handover' && (e.ack
                    ? <p className="text-muted-foreground">{t('shiftlog.acked_by', { by: e.ack.by, at: dateHour(e.ack.at, i18n.language) })}{e.ack.comment ? `: ${e.ack.comment}` : ''}</p>
                    : <StatusBadge tone="warning">{t('shiftlog.not_acked')}</StatusBadge>)}
                {e.corrected_by?.length ? <StatusBadge tone="warning">{t('shiftlog.corrected_by', { ids: e.corrected_by.map(numberOf).join(', ') })}</StatusBadge> : null}
                <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
                    {e.kind === 'auto' ? <span>{t('shiftlog.kind.auto')}</span> : <span className="font-medium text-foreground">{e.author}</span>}
                    {e.via && e.via !== 'web' && e.kind !== 'auto' && <span>{t(`shiftlog.via.${e.via}`, e.via)}</span>}
                    {e.kind !== 'handover' && e.kind !== 'ack' && <span>{t(`shiftlog.category.${e.category}`, e.category)}</span>}
                    {e.site_name && <span>{e.site_name}</span>}
                    {e.links.map((l) => <span key={`${l.type}:${l.id}`}>{t(`shiftlog.link.${l.type}`)} {l.id}</span>)}
                    <EntryNumber e={e} />
                </div>
            </div>
            {canWrite && e.kind !== 'ack' && <IconButton size="sm" icon={Pencil} label={t('shiftlog.correct')} onClick={() => onCorrect(e)} />}
        </li>
    );
}

function GroupTitle({ g }: { g: ShiftGroup }) {
    const { t, i18n } = useTranslation();
    // A day without hours is read and written as UTC, or it would slip by one.
    const day = g.start ? new Date(g.start).toLocaleDateString(i18n.language, { weekday: 'long', day: 'numeric', month: 'long', ...(g.shift ? {} : { timeZone: 'UTC' }) }) : '';
    return (
        <div className="flex flex-wrap items-baseline gap-x-3 border-b bg-muted/70 px-4 py-2">
            <h2 className="text-base font-semibold">{g.shift ? t('shiftlog.group_shift', { name: g.shift }) : t('shiftlog.group_day')}</h2>
            <span className="text-sm text-muted-foreground">{g.shift && g.start ? t('shiftlog.group_from', { day, start: hour(g.start, i18n.language) }) : day}</span>
            <span className="text-sm text-muted-foreground sm:ml-auto">{t('shiftlog.entries', { count: g.entries.length })}</span>
        </div>
    );
}

export default function ShiftLogPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const user = useAuthStore((s) => s.user);
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const canWrite = user?.role !== 'assessor';
    const { sites = [] } = useSites(selectedOrgId);
    const [from, setFrom] = useState(today());
    const [to, setTo] = useState(today());
    const [site, setSite] = useState(ALL);
    const [category, setCategory] = useState(ALL);
    const [q, setQ] = useState('');
    const [draft, setDraft] = useState<Draft | null>(null);
    const [acking, setAcking] = useState<LogEntry | null>(null);
    const [ackComment, setAckComment] = useState('');
    const [settingsOpen, setSettingsOpen] = useState(false);

    const filter: LogFilter = useMemo(() => ({
        from, to, site_id: site === ALL ? undefined : Number(site), category: category === ALL ? undefined : category, q: q.trim() || undefined, limit: 2000,
    }), [from, to, site, category, q]);
    const siteId = site === ALL ? undefined : Number(site);
    const entries = useQuery({ queryKey: ['shift-log', filter, selectedOrgId], queryFn: () => shiftLogApi.list(filter), enabled: !!selectedOrgId, refetchInterval: 30_000 });
    const now = useQuery({ queryKey: ['shift-log-current', siteId, selectedOrgId], queryFn: () => shiftLogApi.current(siteId), enabled: !!selectedOrgId, refetchInterval: 30_000 });
    const groups = useMemo(() => groupByShift(entries.data ?? []), [entries.data]);

    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['shift-log'] });
        void qc.invalidateQueries({ queryKey: ['shift-log-current'] });
    };
    const add = useMutation({
        mutationFn: (e: NewLogEntry) => shiftLogApi.add(e),
        onSuccess: () => { setDraft(null); refresh(); showApiSuccess(t('shiftlog.saved')); },
        onError: (e) => showApiError(e, t('shiftlog.save_failed')),
    });
    const ack = useMutation({
        mutationFn: ({ id, comment }: { id: number; comment: string }) => shiftLogApi.ack(id, comment),
        onSuccess: () => { setAcking(null); setAckComment(''); refresh(); showApiSuccess(t('shiftlog.acked')); },
        onError: (e) => showApiError(e, t('shiftlog.ack_failed')),
    });
    const verify = useMutation({
        mutationFn: shiftLogApi.verify,
        onSuccess: (r) => r.ok
            ? showApiSuccess(t('shiftlog.verify_ok', { n: r.checked }))
            : showApiError(new Error(t('shiftlog.verify_broken', { seq: r.broken?.seq, kind: r.broken?.kind })), t('shiftlog.verify')),
        onError: (e) => showApiError(e, t('shiftlog.verify')),
    });
    const exportAs = async (kind: 'csv' | 'pdf') => {
        try {
            const blob = kind === 'csv' ? await shiftLogApi.exportCsv(filter) : await shiftLogApi.exportPdf(filter, i18n.language.startsWith('en') ? 'en' : 'it');
            saveBlob(blob, `giornale-turno-${from}_${to}.${kind}`);
        } catch (e) {
            showApiError(e, t('shiftlog.export_failed'));
        }
    };

    const openDraft = (mode: Draft['mode'], ref?: LogEntry) => {
        const carried = mode === 'handover' ? (now.data?.last_handover?.open_items ?? []).join('\n') : '';
        setDraft({ mode, ref, category: ref?.category ?? (mode === 'handover' ? 'consegna' : 'nota'), site: ref?.site_id ? String(ref.site_id) : site,
            text: '', links: '', items: carried });
    };
    const submit = () => {
        if (!draft) return;
        const links = parseLinks(draft.links);
        if (links === null) {
            showApiError(new Error(t('shiftlog.links_invalid')), t('shiftlog.save_failed'));
            return;
        }
        add.mutate({ kind: draft.mode, category: draft.category, text: draft.text, links, site_id: draft.site === ALL ? undefined : Number(draft.site),
            ref_id: draft.ref?.id, open_items: draft.mode === 'handover' ? parseItems(draft.items) : undefined });
    };

    if (!selectedOrgId) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('shiftlog.title')} />
                <Card><EmptyState icon={BookOpenText} title={t('shiftlog.pick_org')} /></Card>
            </div>
        );
    }
    const lang = i18n.language;
    const pending = now.data?.pending_handovers ?? [];
    const running = now.data?.shift;
    const numbers = new Map([...(entries.data ?? []), ...pending].map((e) => [e.id, e.seq]));
    const numberOf = (id: number) => (numbers.has(id) ? String(numbers.get(id)) : `id ${id}`);
    return (
        <div className="space-y-5">
            <PageHeader title={t('shiftlog.title')} description={t('shiftlog.hint')}
                secondaryActions={<>
                    {canWrite && <Button variant="outline" onClick={() => openDraft('handover')}>{t('shiftlog.handover')}</Button>}
                    <MoreActions actions={[
                        { id: 'pdf', label: t('shiftlog.export_pdf'), icon: FileDown, onSelect: () => void exportAs('pdf') },
                        { id: 'csv', label: t('shiftlog.export_csv'), icon: FileDown, onSelect: () => void exportAs('csv') },
                        isAdmin && { id: 'verify', label: t('shiftlog.verify'), icon: ShieldCheck, onSelect: () => verify.mutate(), disabled: verify.isPending, separatorBefore: true },
                        isAdmin && { id: 'settings', label: t('shiftlog.settings'), icon: Settings2, onSelect: () => setSettingsOpen(true) },
                    ]} />
                </>}
                actions={canWrite ? <Button onClick={() => openDraft('note')}><Plus size={16} />{t('shiftlog.new_entry')}</Button> : undefined} />

            <Card className="divide-y overflow-hidden text-sm">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 px-4 py-3">
                    <span className="text-muted-foreground">{t('shiftlog.current_shift')}</span>
                    {running
                        ? <><span className="text-base font-semibold">{running.name}</span><span>{t('shiftlog.shift_running', { start: hour(running.start, lang), end: hour(running.end, lang) })}</span></>
                        : <span>{now.isLoading ? '' : t('shiftlog.no_shift')}</span>}
                    {now.data && pending.length === 0 && <span className="text-muted-foreground sm:ml-auto">{t('shiftlog.no_pending')}</span>}
                </div>
                {pending.map((h) => (
                    <div key={h.id} className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3 border-l-4 border-l-signal-warning py-3 pl-3 pr-4">
                        <div className="min-w-0 max-w-[80ch] space-y-1.5">
                            <p className="font-semibold">{t('shiftlog.pending_from', { by: h.author, at: dateHour(h.occurred_at, lang), shift: h.shift_name || '–' })}</p>
                            <p className="whitespace-pre-wrap break-words">{h.text}</p>
                            <OpenItems items={h.open_items} />
                            {canWrite && h.author_id === user?.id && <p className="text-muted-foreground">{t('shiftlog.self_ack')}</p>}
                        </div>
                        {canWrite && (
                            <Button variant="outline" onClick={() => { setAcking(h); setAckComment(''); }} disabled={h.author_id === user?.id}
                                title={h.author_id === user?.id ? t('shiftlog.self_ack') : undefined}>
                                {t('shiftlog.ack')}
                            </Button>
                        )}
                    </div>
                ))}
            </Card>

            <Toolbar>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('shiftlog.search_hint')} />
                <div className="flex items-center gap-2 max-sm:w-full">
                    <Input type="date" aria-label={t('shiftlog.from')} value={from} onChange={(e) => setFrom(e.target.value)} className="min-w-0 flex-1 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0 sm:w-40 sm:flex-none" />
                    <span className="text-sm text-muted-foreground">{t('shiftlog.to').toLowerCase()}</span>
                    <Input type="date" aria-label={t('shiftlog.to')} value={to} onChange={(e) => setTo(e.target.value)} className="min-w-0 flex-1 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0 sm:w-40 sm:flex-none" />
                </div>
                <Select value={category} onValueChange={setCategory}>
                    <SelectTrigger aria-label={t('shiftlog.category_label')} className="w-auto max-sm:min-w-0 max-sm:flex-[1.3] sm:min-w-44"><SelectValue /></SelectTrigger>
                    <SelectContent>
                        <SelectItem value={ALL}>{t('shiftlog.all_categories')}</SelectItem>
                        {CATEGORIES.map((c) => <SelectItem key={c} value={c}>{t(`shiftlog.category.${c}`)}</SelectItem>)}
                    </SelectContent>
                </Select>
                <Select value={site} onValueChange={setSite}>
                    <SelectTrigger aria-label={t('common.site')} className="w-auto max-sm:min-w-0 max-sm:flex-1 sm:min-w-44"><SelectValue /></SelectTrigger>
                    <SelectContent>
                        <SelectItem value={ALL}>{t('shiftlog.all_sites')}</SelectItem>
                        {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                    </SelectContent>
                </Select>
            </Toolbar>

            <QueryState isLoading={entries.isLoading} error={entries.error} onRetry={() => void entries.refetch()}>
                {groups.length === 0
                    ? <Card><EmptyState icon={BookOpenText} title={t('shiftlog.empty')} description={t('shiftlog.empty_hint')} /></Card>
                    : groups.map((g) => (
                        <Card key={g.key} className="overflow-hidden">
                            <GroupTitle g={g} />
                            <ul className="divide-y">{g.entries.map((e) => <EntryRow key={e.id} e={e} numberOf={numberOf} canWrite={canWrite} onCorrect={(x) => openDraft('correction', x)} />)}</ul>
                        </Card>
                    ))}
            </QueryState>

            <Dialog open={!!draft} onOpenChange={(o) => !o && setDraft(null)}>
                <DialogContent className="max-w-xl">
                    <DialogHeader>
                        <DialogTitle>{draft ? t(`shiftlog.draft_title.${draft.mode}`, { n: draft.ref?.seq }) : ''}</DialogTitle>
                        <DialogDescription>{t('shiftlog.append_only')}</DialogDescription>
                    </DialogHeader>
                    {draft && (
                        <div className="grid gap-4 sm:grid-cols-2">
                            {draft.ref && <blockquote className="whitespace-pre-wrap border-l-2 border-input pl-3 text-sm text-muted-foreground sm:col-span-2">{draft.ref.text}</blockquote>}
                            {draft.mode !== 'handover' && (
                                <Field label={t('shiftlog.category_label')} htmlFor="sl-category">
                                    <Select value={draft.category} onValueChange={(v) => setDraft({ ...draft, category: v })}>
                                        <SelectTrigger id="sl-category"><SelectValue /></SelectTrigger>
                                        <SelectContent>{CATEGORIES.map((c) => <SelectItem key={c} value={c}>{t(`shiftlog.category.${c}`)}</SelectItem>)}</SelectContent>
                                    </Select>
                                </Field>
                            )}
                            <Field label={t('common.site')} htmlFor="sl-site">
                                <Select value={draft.site} onValueChange={(v) => setDraft({ ...draft, site: v })}>
                                    <SelectTrigger id="sl-site"><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        <SelectItem value={ALL}>{t('shiftlog.no_site')}</SelectItem>
                                        {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </Field>
                            <Field label={t(draft.mode === 'handover' ? 'shiftlog.handover_text' : 'shiftlog.text')} htmlFor="sl-text" className="sm:col-span-2">
                                <Textarea id="sl-text" rows={5} value={draft.text} onChange={(e) => setDraft({ ...draft, text: e.target.value })} />
                            </Field>
                            {draft.mode === 'handover' && (
                                <Field label={t('shiftlog.open_items')} htmlFor="sl-items" hint={t('shiftlog.open_items_hint')} className="sm:col-span-2">
                                    <Textarea id="sl-items" rows={4} value={draft.items} onChange={(e) => setDraft({ ...draft, items: e.target.value })} />
                                </Field>
                            )}
                            <Field label={t('shiftlog.links')} htmlFor="sl-links" optional hint={t('shiftlog.links_hint')} className="sm:col-span-2">
                                <Input id="sl-links" value={draft.links} onChange={(e) => setDraft({ ...draft, links: e.target.value })} placeholder="tag:12 alarm:345" className="font-mono" />
                            </Field>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>
                        <Button onClick={submit} disabled={add.isPending || !draft?.text.trim()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!acking} onOpenChange={(o) => !o && setAcking(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>{t('shiftlog.ack_title')}</DialogTitle>
                        <DialogDescription>{t('shiftlog.ack_note', { user: user?.username })}</DialogDescription>
                    </DialogHeader>
                    {acking && (
                        <div className="grid gap-4 text-sm">
                            <div className="space-y-1.5 border-l-2 border-input pl-3">
                                <p className="font-medium">{t('shiftlog.pending_from', { by: acking.author, at: dateHour(acking.occurred_at, lang), shift: acking.shift_name || '–' })}</p>
                                <p className="whitespace-pre-wrap">{acking.text}</p>
                                <OpenItems items={acking.open_items} />
                            </div>
                            <Field label={t('shiftlog.ack_comment')} htmlFor="sl-ack" optional>
                                <Textarea id="sl-ack" rows={3} value={ackComment} onChange={(e) => setAckComment(e.target.value)} />
                            </Field>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setAcking(null)}>{t('common.cancel')}</Button>
                        <Button onClick={() => acking && ack.mutate({ id: acking.id, comment: ackComment })} disabled={ack.isPending}>{t('shiftlog.ack')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            {settingsOpen && <SettingsDialog onClose={() => setSettingsOpen(false)} />}
        </div>
    );
}

const SETTING_KEYS: (keyof LogSettings)[] = ['auto_alarm_ack', 'auto_critical', 'auto_interlocks', 'auto_writes', 'auto_sequences', 'auto_schedules'];

function SettingsDialog({ onClose }: { onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const settings = useQuery({ queryKey: ['shift-log-settings'], queryFn: shiftLogApi.settings });
    const [edit, setEdit] = useState<LogSettings | null>(null);
    const value = edit ?? settings.data;
    const save = useMutation({
        mutationFn: shiftLogApi.saveSettings,
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['shift-log-settings'] }); showApiSuccess(t('shiftlog.saved')); onClose(); },
        onError: (e) => showApiError(e, t('shiftlog.save_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-md">
                <DialogHeader>
                    <DialogTitle>{t('shiftlog.settings_title')}</DialogTitle>
                    <DialogDescription>{t('shiftlog.settings_hint')}</DialogDescription>
                </DialogHeader>
                {value ? (
                    <div className="divide-y">
                        {SETTING_KEYS.map((k) => (
                            <div key={k} className="flex items-center justify-between gap-4 py-2.5">
                                <Label htmlFor={k} className="cursor-pointer font-normal">{t(`shiftlog.auto.${k}`)}</Label>
                                <Switch id={k} checked={value[k]} onCheckedChange={(v) => setEdit({ ...value, [k]: v })} />
                            </div>
                        ))}
                    </div>
                ) : settings.error ? <ErrorState error={settings.error} onRetry={() => void settings.refetch()} /> : <PageSkeleton variant="form" rows={3} />}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => value && save.mutate(value)} disabled={!value || save.isPending}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
