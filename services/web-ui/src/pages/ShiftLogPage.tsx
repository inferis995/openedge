import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BookOpenText, CheckCheck, FileDown, Handshake, Pencil, Plus, Settings2, ShieldCheck } from '@/components/icons';

import { CATEGORIES, shiftLogApi, type LogEntry, type LogFilter, type LogSettings, type NewLogEntry } from '@/api/shiftlog';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useSites } from '@/hooks/useSites';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { saveBlob } from '@/lib/download';
import { groupByShift, parseItems, parseLinks } from '@/lib/shiftlog';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The shift logbook (docs/modules/SHIFT_LOG.md): a timeline per shift and
// day, the handover with the incoming operator's acknowledgement. Entries
// are never changed: a correction is a new entry linked to the one it
// corrects.

const ALL = '__all';
const today = () => new Date().toISOString().slice(0, 10);
const fmt = (iso?: string) => (iso ? new Date(iso).toLocaleString() : '');

type Draft = { mode: 'note' | 'correction' | 'handover'; ref?: LogEntry; category: string; site: string; text: string; links: string; items: string };

function KindBadge({ e }: { e: LogEntry }) {
    const { t } = useTranslation();
    const tone = e.kind === 'handover' ? 'info' : e.kind === 'correction' ? 'warning' : e.kind === 'auto' ? 'neutral' : e.kind === 'ack' ? 'good' : 'neutral';
    return <StatusBadge tone={tone} dot={false}>{t(`shiftlog.kind.${e.kind}`)}</StatusBadge>;
}

function EntryRow({ e, onCorrect, canWrite }: { e: LogEntry; onCorrect: (e: LogEntry) => void; canWrite: boolean }) {
    const { t } = useTranslation();
    return (
        <li className="flex gap-3 border-b py-2 last:border-b-0">
            <div className="w-24 shrink-0 text-xs text-muted-foreground">
                <div className="font-mono">{new Date(e.occurred_at).toLocaleTimeString()}</div>
                <div>#{e.seq}</div>
            </div>
            <div className="min-w-0 flex-1 space-y-1">
                <div className="flex flex-wrap items-center gap-1.5">
                    <KindBadge e={e} />
                    <StatusBadge tone="neutral" dot={false}>{t(`shiftlog.category.${e.category}`, e.category)}</StatusBadge>
                    {e.site_name && <span className="text-xs text-muted-foreground">{e.site_name}</span>}
                    {e.ref_id && <span className="text-xs text-muted-foreground">{t('shiftlog.refers_to', { id: e.ref_id })}</span>}
                    {e.corrected_by?.length ? <StatusBadge tone="warning">{t('shiftlog.corrected_by', { ids: e.corrected_by.join(', ') })}</StatusBadge> : null}
                </div>
                <p className="whitespace-pre-wrap text-sm">{e.text}</p>
                {e.open_items.length > 0 && (
                    <ul className="list-disc pl-5 text-sm">
                        {e.open_items.map((it, i) => <li key={i}>{it}</li>)}
                    </ul>
                )}
                {e.links.length > 0 && (
                    <div className="flex flex-wrap gap-1">
                        {e.links.map((l) => <span key={`${l.type}:${l.id}`} className="rounded border px-1.5 text-xs">{t(`shiftlog.link.${l.type}`)} {l.id}</span>)}
                    </div>
                )}
                {e.kind === 'handover' && (
                    <p className="text-xs">
                        {e.ack
                            ? <span className="text-status-good">{t('shiftlog.acked_by', { by: e.ack.by, at: fmt(e.ack.at) })}{e.ack.comment ? ` — ${e.ack.comment}` : ''}</span>
                            : <span className="text-status-warning">{t('shiftlog.not_acked')}</span>}
                    </p>
                )}
                <p className="text-xs text-muted-foreground">
                    {e.author}{e.via && e.via !== 'web' ? ` · ${t(`shiftlog.via.${e.via}`, e.via)}` : ''} · <span className="font-mono" title={e.hash}>{e.hash.slice(0, 12)}</span>
                </p>
            </div>
            {canWrite && e.kind !== 'ack' && (
                <Button size="sm" variant="ghost" onClick={() => onCorrect(e)} title={t('shiftlog.correct')}><Pencil size={16} /></Button>
            )}
        </li>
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

    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('shiftlog.pick_org')}</p>;
    const pending = now.data?.pending_handovers ?? [];
    return (
        <div className="space-y-4">
            <PageHeader title={t('shiftlog.title')} icon={BookOpenText} description={t('shiftlog.hint')}
                secondaryActions={<>
                    <Button variant="outline" size="sm" onClick={() => void exportAs('csv')}><FileDown size={16} className="mr-1" />CSV</Button>
                    <Button variant="outline" size="sm" onClick={() => void exportAs('pdf')}><FileDown size={16} className="mr-1" />PDF</Button>
                    {isAdmin && <Button variant="outline" size="sm" onClick={() => verify.mutate()} disabled={verify.isPending}><ShieldCheck size={16} className="mr-1" />{t('shiftlog.verify')}</Button>}
                    {isAdmin && <Button variant="outline" size="sm" onClick={() => setSettingsOpen(true)}><Settings2 size={16} className="mr-1" />{t('shiftlog.settings')}</Button>}
                    {canWrite && <Button variant="outline" size="sm" onClick={() => openDraft('handover')}><Handshake size={16} className="mr-1" />{t('shiftlog.handover')}</Button>}
                </>}
                actions={canWrite ? <Button onClick={() => openDraft('note')}><Plus size={16} className="mr-1" />{t('shiftlog.new_entry')}</Button> : undefined} />

            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('shiftlog.current_shift')}</CardTitle></CardHeader>
                <CardContent className="space-y-3 text-sm">
                    <p>{now.data?.shift
                        ? t('shiftlog.shift_running', { name: now.data.shift.name, start: fmt(now.data.shift.start), end: fmt(now.data.shift.end) })
                        : t('shiftlog.no_shift')}</p>
                    {pending.length === 0
                        ? <p className="text-muted-foreground">{t('shiftlog.no_pending')}</p>
                        : pending.map((h) => (
                            <div key={h.id} className="rounded border border-status-warning/40 p-3">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                    <span className="font-medium">{t('shiftlog.pending_from', { by: h.author, at: fmt(h.occurred_at), shift: h.shift_name || '—' })}</span>
                                    {canWrite && (
                                        <Button size="sm" onClick={() => { setAcking(h); setAckComment(''); }} disabled={h.author_id === user?.id}
                                            title={h.author_id === user?.id ? t('shiftlog.self_ack') : undefined}>
                                            <CheckCheck size={16} className="mr-1" />{t('shiftlog.ack')}
                                        </Button>
                                    )}
                                </div>
                                <p className="mt-1 whitespace-pre-wrap">{h.text}</p>
                                {h.open_items.length > 0 && <ul className="mt-1 list-disc pl-5">{h.open_items.map((it, i) => <li key={i}>{it}</li>)}</ul>}
                            </div>
                        ))}
                </CardContent>
            </Card>

            <Card>
                <CardContent className="grid gap-3 pt-4 sm:grid-cols-2 lg:grid-cols-5">
                    <div className="grid gap-1"><Label>{t('shiftlog.from')}</Label><Input type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></div>
                    <div className="grid gap-1"><Label>{t('shiftlog.to')}</Label><Input type="date" value={to} onChange={(e) => setTo(e.target.value)} /></div>
                    <div className="grid gap-1"><Label>{t('shiftlog.site')}</Label>
                        <Select value={site} onValueChange={setSite}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value={ALL}>{t('shiftlog.all')}</SelectItem>
                                {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </div>
                    <div className="grid gap-1"><Label>{t('shiftlog.category_label')}</Label>
                        <Select value={category} onValueChange={setCategory}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value={ALL}>{t('shiftlog.all')}</SelectItem>
                                {CATEGORIES.map((c) => <SelectItem key={c} value={c}>{t(`shiftlog.category.${c}`)}</SelectItem>)}
                            </SelectContent>
                        </Select>
                    </div>
                    <div className="grid gap-1"><Label>{t('shiftlog.search')}</Label><Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('shiftlog.search_hint')} /></div>
                </CardContent>
            </Card>

            <QueryState isLoading={entries.isLoading} error={entries.error} onRetry={() => void entries.refetch()}>
                {groups.length === 0
                    ? <EmptyState icon={BookOpenText} title={t('shiftlog.empty')} description={t('shiftlog.empty_hint')} />
                    : groups.map((g) => (
                        <Card key={g.key}>
                            <CardHeader className="pb-1">
                                <CardTitle className="text-sm">{g.shift ? t('shiftlog.group_shift', { name: g.shift, start: fmt(g.start) }) : t('shiftlog.group_day', { day: g.start })}</CardTitle>
                            </CardHeader>
                            <CardContent>
                                <ul>{g.entries.map((e) => <EntryRow key={e.id} e={e} canWrite={canWrite} onCorrect={(x) => openDraft('correction', x)} />)}</ul>
                            </CardContent>
                        </Card>
                    ))}
            </QueryState>

            <Dialog open={!!draft} onOpenChange={(o) => !o && setDraft(null)}>
                <DialogContent className="max-w-lg">
                    <DialogHeader><DialogTitle>{draft ? t(`shiftlog.draft_title.${draft.mode}`, { id: draft.ref?.id }) : ''}</DialogTitle></DialogHeader>
                    {draft && (
                        <div className="grid gap-3">
                            {draft.ref && <p className="rounded bg-muted p-2 text-xs whitespace-pre-wrap">#{draft.ref.seq} · {draft.ref.text}</p>}
                            <div className="grid grid-cols-2 gap-3">
                                <div className="grid gap-1"><Label>{t('shiftlog.category_label')}</Label>
                                    <Select value={draft.category} onValueChange={(v) => setDraft({ ...draft, category: v })} disabled={draft.mode === 'handover'}>
                                        <SelectTrigger><SelectValue /></SelectTrigger>
                                        <SelectContent>{CATEGORIES.map((c) => <SelectItem key={c} value={c}>{t(`shiftlog.category.${c}`)}</SelectItem>)}</SelectContent>
                                    </Select>
                                </div>
                                <div className="grid gap-1"><Label>{t('shiftlog.site')}</Label>
                                    <Select value={draft.site} onValueChange={(v) => setDraft({ ...draft, site: v })}>
                                        <SelectTrigger><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value={ALL}>{t('shiftlog.no_site')}</SelectItem>
                                            {sites.map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </div>
                            </div>
                            <div className="grid gap-1"><Label>{t('shiftlog.text')}</Label>
                                <Textarea rows={5} value={draft.text} onChange={(e) => setDraft({ ...draft, text: e.target.value })} />
                            </div>
                            {draft.mode === 'handover' && (
                                <div className="grid gap-1"><Label>{t('shiftlog.open_items')}</Label>
                                    <Textarea rows={4} value={draft.items} onChange={(e) => setDraft({ ...draft, items: e.target.value })} placeholder={t('shiftlog.open_items_hint')} />
                                </div>
                            )}
                            <div className="grid gap-1"><Label>{t('shiftlog.links')}</Label>
                                <Input value={draft.links} onChange={(e) => setDraft({ ...draft, links: e.target.value })} placeholder="tag:12 alarm:345 work_order:4 nc:2 equipment:3" />
                            </div>
                            <p className="text-xs text-muted-foreground">{t('shiftlog.append_only')}</p>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setDraft(null)}>{t('common.cancel')}</Button>
                        <Button onClick={submit} disabled={add.isPending || !draft?.text.trim()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>

            <Dialog open={!!acking} onOpenChange={(o) => !o && setAcking(null)}>
                <DialogContent className="max-w-lg">
                    <DialogHeader><DialogTitle>{t('shiftlog.ack_title')}</DialogTitle></DialogHeader>
                    {acking && (
                        <div className="grid gap-3 text-sm">
                            <p className="whitespace-pre-wrap">{acking.text}</p>
                            {acking.open_items.length > 0 && <ul className="list-disc pl-5">{acking.open_items.map((it, i) => <li key={i}>{it}</li>)}</ul>}
                            <div className="grid gap-1"><Label>{t('shiftlog.ack_comment')}</Label>
                                <Textarea rows={3} value={ackComment} onChange={(e) => setAckComment(e.target.value)} />
                            </div>
                            <p className="text-xs text-muted-foreground">{t('shiftlog.ack_note', { user: user?.username })}</p>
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
                <DialogHeader><DialogTitle>{t('shiftlog.settings_title')}</DialogTitle></DialogHeader>
                <p className="text-sm text-muted-foreground">{t('shiftlog.settings_hint')}</p>
                {value && (
                    <div className="grid gap-3">
                        {SETTING_KEYS.map((k) => (
                            <label key={k} className="flex items-center justify-between gap-3 text-sm">
                                <span>{t(`shiftlog.auto.${k}`)}</span>
                                <Switch checked={value[k]} onCheckedChange={(v) => setEdit({ ...value, [k]: v })} />
                            </label>
                        ))}
                    </div>
                )}
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => value && save.mutate(value)} disabled={!value || save.isPending}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
