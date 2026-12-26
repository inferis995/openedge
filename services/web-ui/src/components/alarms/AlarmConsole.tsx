import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import i18n from '@/i18n';
import { toast } from 'sonner';
import { Archive, ArchiveRestore, BellOff, CheckCircle2, Info } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { PriorityMark, type PriorityLevel } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { AlarmTrendLink } from '@/components/alarms/AlarmTrendLink';
import { AlarmStateBadge } from '@/components/alarms/SeverityBadge';
import { useRealtime } from '@/hooks/useRealtime';
import { showApiError } from '@/lib/api-error-handler';
import { timeAgo } from '@/lib/relativeTime';
import { formatLiveValue } from '@/lib/format';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import {
    ALARM_STATES, HIDDEN_STATES, alarmWorkflowApi, formatSeconds, isAlarmEvent, stateRank,
    type AlarmState, type ConsoleAlarm, type ItemResult,
} from '@/api/alarmWorkflow';

/** Priority 1 (critical) to 4 (low). Switched off once the alarm is back to normal. */
function PriorityBadge({ priority, active = true }: { priority: number; active?: boolean }) {
    const { t } = useTranslation();
    const level = Math.min(4, Math.max(1, priority)) as PriorityLevel;
    return <PriorityMark level={level} active={active} label={t(`alarmwf.priority.${priority}`)} className="size-[1.375rem]" />;
}

function reportResults(results: ItemResult[], okKey: string) {
    const ok = results.filter(r => r.ok).length;
    const failed = results.filter(r => !r.ok);
    if (ok > 0) toast.success(i18n.t(okKey, { count: ok }));
    for (const f of failed.slice(0, 3)) {
        toast.error(i18n.t(`alarmwf.code.${f.code}`, { defaultValue: f.error || f.code || '' }), { description: `#${f.id ?? f.event_id ?? ''}` });
    }
}

export default function AlarmConsole() {
    const { t, i18n } = useTranslation();
    const { user, isAdmin } = useAuthStore();
    const { selectedOrgId } = useNavigationStore();
    const orgId = user?.org_id ?? selectedOrgId ?? undefined;
    const qc = useQueryClient();

    const [states, setStates] = useState<Set<AlarmState>>(new Set());
    const [priorities, setPriorities] = useState<Set<number>>(new Set());
    const [area, setArea] = useState('all');
    const [machine, setMachine] = useState('all');
    const [query, setQuery] = useState('');
    const [showHidden, setShowHidden] = useState(false);
    const [selected, setSelected] = useState<Set<number>>(new Set());
    const [ackFor, setAckFor] = useState<number[] | null>(null);
    const [shelveFor, setShelveFor] = useState<number[] | null>(null);
    const [detailId, setDetailId] = useState<number | null>(null);

    const { data: rows = [], isLoading } = useQuery({
        queryKey: ['alarm-console', orgId],
        queryFn: () => alarmWorkflowApi.console({ include_hidden: true }),
        enabled: !!orgId,
        refetchInterval: 30_000,
    });

    // Live: every transition of the organization's alarms comes on the
    // realtime socket; the console reloads, at most twice a second.
    const reloadTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
    const onEvent = useCallback((ev: { kind: string }) => {
        if (!isAlarmEvent(ev) || reloadTimer.current) return;
        reloadTimer.current = setTimeout(() => {
            reloadTimer.current = undefined;
            void qc.invalidateQueries({ queryKey: ['alarm-console'] });
            void qc.invalidateQueries({ queryKey: ['alarm-detail'] });
        }, 500);
    }, [qc]);
    const noTags = useMemo(() => new Set<number>([-1]), []);
    const { connected } = useRealtime(orgId, noTags, undefined, onEvent);
    useEffect(() => () => { if (reloadTimer.current) clearTimeout(reloadTimer.current); }, []);

    const areas = useMemo(() => [...new Map(rows.map(r => [r.area_id, r.area])).entries()].sort((a, b) => a[1].localeCompare(b[1])), [rows]);
    const machines = useMemo(() => [...new Map(rows.flatMap(r => (r.asset_id ? [[r.asset_id, r.machine || ''] as const] : []))).entries()]
        .sort((a, b) => a[1].localeCompare(b[1])), [rows]);

    const visible = useMemo(() => {
        const q = query.trim().toLowerCase();
        return rows.filter(r => {
            if (states.size > 0 ? !states.has(r.state) : (!showHidden && HIDDEN_STATES.includes(r.state))) return false;
            if (priorities.size > 0 && !priorities.has(r.priority)) return false;
            if (area !== 'all' && String(r.area_id) !== area) return false;
            if (machine !== 'all' && String(r.asset_id ?? '') !== machine) return false;
            if (q && !`${r.tag} ${r.message} ${r.machine ?? ''}`.toLowerCase().includes(q)) return false;
            return true;
        }).sort((a, b) => stateRank(a.state) - stateRank(b.state) || a.priority - b.priority
            || Date.parse(b.raised_at) - Date.parse(a.raised_at));
    }, [rows, states, priorities, area, machine, query, showHidden]);

    const counts = useMemo(() => {
        const c: Record<string, number> = {};
        for (const r of rows) c[r.state] = (c[r.state] ?? 0) + 1;
        return c;
    }, [rows]);

    const reload = () => { void qc.invalidateQueries({ queryKey: ['alarm-console'] }); setSelected(new Set()); };
    const toggle = <T,>(set: Set<T>, v: T, setter: (s: Set<T>) => void) => {
        const n = new Set(set);
        if (n.has(v)) n.delete(v); else n.add(v);
        setter(n);
    };
    const selectedRows = visible.filter(r => selected.has(r.id));
    const allSelected = visible.length > 0 && visible.every(r => selected.has(r.id));

    const unshelve = async (ids: number[]) => {
        try {
            const r = await alarmWorkflowApi.unshelve(ids);
            reportResults(r.results, 'alarmwf.unshelved_ok');
            reload();
        } catch (e) { showApiError(e); }
    };

    const state = (r: ConsoleAlarm) => (
        <>
            <AlarmStateBadge state={r.state} />
            {r.shelf?.until && <div className="mt-0.5 text-xs text-muted-foreground">{t('alarmwf.until', { time: new Date(r.shelf.until).toLocaleTimeString(i18n.language) })}</div>}
            {r.state === 'DSUPR' && r.suppressed_reason && <div className="mt-0.5 truncate text-xs text-muted-foreground">{r.suppressed_reason}</div>}
        </>
    );
    const response = (r: ConsoleAlarm) => (r.acked_at ? <span className="text-muted-foreground">{t('alarmwf.acked_by', { user: r.acked_by })}</span>
        : r.overdue ? <StatusBadge tone="critical">{t('alarmwf.overdue')}</StatusBadge>
            : <span className="text-muted-foreground">{t('alarmwf.target', { time: formatSeconds(r.response_target_s) })}</span>);

    return (
        <div className="flex flex-col h-full">
            <div className="space-y-2 border-b px-4 py-3">
                <Toolbar>
                    {ALARM_STATES.map(s => (
                        <FilterChip key={s} pressed={states.has(s)} onPressedChange={() => toggle(states, s, setStates)}
                            count={counts[s] ?? 0} title={t(`alarmwf.state_help.${s}`)}>{t(`alarmwf.state.${s}`)}</FilterChip>
                    ))}
                    <StatusBadge tone={connected ? 'good' : 'warning'} className="ml-auto">{connected ? t('alarmwf.live') : t('alarmwf.not_live')}</StatusBadge>
                </Toolbar>
                <Toolbar>
                    <SearchInput value={query} onValueChange={setQuery} placeholder={t('alarmwf.search')} className="sm:w-56" />
                    {([1, 2, 3, 4] as const).map(p => (
                        <FilterChip key={p} pressed={priorities.has(p)} onPressedChange={() => toggle(priorities, p, setPriorities)}
                            title={t(`alarmwf.priority.${p}`)} aria-label={t(`alarmwf.priority.${p}`)} className="px-2"><PriorityMark level={p} /></FilterChip>
                    ))}
                    <Select value={area} onValueChange={setArea}>
                        <SelectTrigger className="w-40" aria-label={t('alarmwf.area')}><SelectValue placeholder={t('alarmwf.area')} /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('alarmwf.all_areas')}</SelectItem>
                            {areas.map(([id, name]) => <SelectItem key={id} value={String(id)}>{name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    <Select value={machine} onValueChange={setMachine}>
                        <SelectTrigger className="w-44" aria-label={t('alarmwf.machine')}><SelectValue placeholder={t('alarmwf.machine')} /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('alarmwf.all_machines')}</SelectItem>
                            {machines.map(([id, name]) => <SelectItem key={id} value={String(id)}>{name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    <label className="flex items-center gap-2 text-sm">
                        <Switch checked={showHidden} onCheckedChange={setShowHidden} disabled={states.size > 0} />
                        {t('alarmwf.show_hidden')}
                    </label>
                </Toolbar>
            </div>

            {selected.size > 0 && (
                <div className="flex flex-wrap items-center gap-2 px-4 py-2 border-b bg-primary/8">
                    <span className="text-sm font-medium">{t('alarmwf.selected', { count: selected.size })}</span>
                    <Button size="sm" onClick={() => setAckFor([...selected])}>
                        <CheckCircle2 size={16} /> {t('alarmwf.ack')}
                    </Button>
                    <Button size="sm" variant="outline" onClick={() => setShelveFor([...selected])}>
                        <Archive size={16} /> {t('alarmwf.shelve')}
                    </Button>
                    {selectedRows.some(r => r.state === 'SHLVD') && (
                        <Button size="sm" variant="outline" onClick={() => unshelve(selectedRows.filter(r => r.state === 'SHLVD').map(r => r.id))}>
                            <ArchiveRestore size={16} /> {t('alarmwf.unshelve')}
                        </Button>
                    )}
                    <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>{t('alarmwf.deselect')}</Button>
                </div>
            )}

            <div className="flex-1 overflow-auto">
                <Table className="min-w-[640px] table-fixed min-[1400px]:min-w-[960px]">
                    <TableHeader>
                        <TableRow>
                            <TableHead className="w-12">
                                <Checkbox aria-label={t('alarmwf.select_all')} checked={allSelected} disabled={visible.length === 0}
                                    onCheckedChange={v => setSelected(v ? new Set(visible.map(r => r.id)) : new Set())} />
                            </TableHead>
                            <TableHead className="w-16">{t('alarmwf.col_priority')}</TableHead>
                            <TableHead className="w-48 max-[1400px]:hidden">{t('alarmwf.col_state')}</TableHead>
                            <TableHead>{t('alarmwf.col_alarm')}</TableHead>
                            <TableHead className="w-20 text-right max-[1400px]:hidden">{t('alarmwf.col_value')}</TableHead>
                            <TableHead className="w-28">{t('alarmwf.col_raised')}</TableHead>
                            <TableHead className="w-28 max-[1400px]:hidden">{t('alarmwf.col_response')}</TableHead>
                            <TableHead className="w-60 text-right"><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {!isLoading && visible.length === 0 && (
                            <TableRow><TableCell colSpan={8}>
                                <EmptyState icon={BellOff} title={t('alarmwf.empty')} description={t('alarmwf.empty_desc')} />
                            </TableCell></TableRow>
                        )}
                        {visible.map(r => (
                            <TableRow key={r.id} className={cn(selected.has(r.id) && 'bg-muted/40', r.state === 'UNACK' && r.priority === 1 && 'bg-status-critical/5')}>
                                <TableCell><Checkbox aria-label={t('alarmwf.select_one', { name: r.message || r.tag })} checked={selected.has(r.id)} onCheckedChange={() => toggle(selected, r.id, setSelected)} /></TableCell>
                                <TableCell><PriorityBadge priority={r.priority} active={r.state === 'UNACK' || r.state === 'ACKED'} /></TableCell>
                                <TableCell className="max-[1400px]:hidden">{state(r)}</TableCell>
                                <TableCell>
                                    <div className="line-clamp-2 font-medium" title={r.message || r.tag}>{r.message || r.tag}</div>
                                    <div className="truncate text-xs text-muted-foreground">
                                        {[r.message ? r.tag : '', r.site, r.area, r.machine].filter(Boolean).join(', ')}
                                        {r.escalation && r.escalation.level > 0 && !r.escalation.stopped_at && <span className="ml-2 font-medium text-status-warning">{t('alarmwf.escalated_level', { level: r.escalation.level })}</span>}
                                    </div>
                                    {/* On a tablet the actions stay on the screen, and the state goes under its alarm. */}
                                    <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs min-[1400px]:hidden">
                                        <div>{state(r)}</div>
                                        {r.value != null && <span>{t('alarmwf.col_value')}: {formatLiveValue(r.value, 2)}</span>}
                                        {response(r)}
                                    </div>
                                </TableCell>
                                <TableCell className="text-right tabular-nums max-[1400px]:hidden">{r.value != null ? formatLiveValue(r.value, 2) : '–'}</TableCell>
                                <TableCell className="text-sm" title={new Date(r.raised_at).toLocaleString(i18n.language)}>{timeAgo(Date.parse(r.raised_at), i18n.language)}</TableCell>
                                <TableCell className="text-xs max-[1400px]:hidden">{response(r)}</TableCell>
                                <TableCell className="text-right whitespace-nowrap">
                                    {!r.acked_at && r.state !== 'OOSRV' && (
                                        <Button size="sm" variant="outline" onClick={() => setAckFor([r.id])}>
                                            <CheckCircle2 size={16} /> {t('alarmwf.ack')}
                                        </Button>
                                    )}
                                    {r.state === 'SHLVD' ? (
                                        <IconButton size="sm" icon={ArchiveRestore} label={t('alarmwf.unshelve')} onClick={() => unshelve([r.id])} />
                                    ) : r.state !== 'OOSRV' && (
                                        <IconButton size="sm" icon={Archive} label={t('alarmwf.shelve')} onClick={() => setShelveFor([r.id])} />
                                    )}
                                    <AlarmTrendLink iconOnly tagId={r.tag_id} from={r.raised_at} to={r.cleared_at} />
                                    <IconButton size="sm" icon={Info} label={t('alarmwf.details')} onClick={() => setDetailId(r.id)} />
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>

            {ackFor && <AckDialog key={ackFor.join(',')} rows={rows} ids={ackFor} onClose={() => setAckFor(null)} onDone={reload} />}
            {shelveFor && <ShelveDialog key={shelveFor.join(',')} rows={rows} ids={shelveFor} onClose={() => setShelveFor(null)} onDone={reload} />}
            <AlarmDetailDialog id={detailId} onClose={() => setDetailId(null)} onChanged={reload} isAdmin={isAdmin()} />
        </div>
    );
}

function AckDialog({ rows, ids, onClose, onDone }: { rows: ConsoleAlarm[]; ids: number[] | null; onClose: () => void; onDone: () => void }) {
    const { t } = useTranslation();
    const [comment, setComment] = useState('');
    const [busy, setBusy] = useState(false);
    const required = !!ids && rows.some(r => ids.includes(r.id) && r.comment_required);
    const submit = async () => {
        if (!ids) return;
        setBusy(true);
        try {
            const r = await alarmWorkflowApi.ack(ids, comment);
            reportResults(r.results, 'alarmwf.acked_ok');
            onDone();
            onClose();
        } catch (e) { showApiError(e); } finally { setBusy(false); }
    };
    return (
        <Dialog open={!!ids} onOpenChange={o => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('alarmwf.ack_title', { count: ids?.length ?? 0 })}</DialogTitle>
                    <DialogDescription>{required ? t('alarmwf.comment_required_desc') : t('alarmwf.comment_optional_desc')}</DialogDescription>
                </DialogHeader>
                <Textarea value={comment} onChange={e => setComment(e.target.value)} placeholder={t('alarmwf.comment_placeholder')} rows={3} autoFocus />
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={submit} disabled={busy || (required && comment.trim() === '')}>{t('alarmwf.ack')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

const SHELVE_CHOICES = [15, 30, 60, 120, 240, 480, 1440];

function ShelveDialog({ rows, ids, onClose, onDone }: { rows: ConsoleAlarm[]; ids: number[] | null; onClose: () => void; onDone: () => void }) {
    const { t } = useTranslation();
    const [minutes, setMinutes] = useState('60');
    const [reason, setReason] = useState('');
    const [busy, setBusy] = useState(false);
    const { data: settings } = useQuery({ queryKey: ['alarm-settings'], queryFn: alarmWorkflowApi.settings, enabled: !!ids });
    // The longest the strictest of the selected alarms allows.
    const max = useMemo(() => {
        if (!ids || !settings) return undefined;
        const ps = rows.filter(r => ids.includes(r.id)).map(r => settings.max_shelve_minutes[String(r.priority)] ?? 0).filter(x => x > 0);
        return ps.length ? Math.min(...ps) : undefined;
    }, [ids, rows, settings]);
    const submit = async () => {
        if (!ids) return;
        setBusy(true);
        try {
            const r = await alarmWorkflowApi.shelve(ids, Number(minutes), reason);
            reportResults(r.results, 'alarmwf.shelved_ok');
            onDone();
            onClose();
        } catch (e) { showApiError(e); } finally { setBusy(false); }
    };
    return (
        <Dialog open={!!ids} onOpenChange={o => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('alarmwf.shelve_title', { count: ids?.length ?? 0 })}</DialogTitle>
                    <DialogDescription>{t('alarmwf.shelve_desc')}{max ? ' ' + t('alarmwf.shelve_max', { time: formatSeconds(max * 60) }) : ''}</DialogDescription>
                </DialogHeader>
                <div className="space-y-3">
                    <div className="space-y-1">
                        <Label htmlFor="shelve-for">{t('alarmwf.shelve_for')}</Label>
                        <Select value={minutes} onValueChange={setMinutes}>
                            <SelectTrigger id="shelve-for"><SelectValue /></SelectTrigger>
                            <SelectContent>
                                {SHELVE_CHOICES.map(m => (
                                    <SelectItem key={m} value={String(m)} disabled={max !== undefined && m > max}>{formatSeconds(m * 60)}</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </div>
                    <div className="space-y-1">
                        <Label htmlFor="shelve-reason">{t('alarmwf.reason')}</Label>
                        <Textarea id="shelve-reason" value={reason} onChange={e => setReason(e.target.value)} placeholder={t('alarmwf.reason_placeholder')} rows={2} />
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={submit} disabled={busy || reason.trim() === ''}>{t('alarmwf.shelve')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function AlarmDetailDialog({ id, onClose, onChanged, isAdmin }: { id: number | null; onClose: () => void; onChanged: () => void; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [note, setNote] = useState('');
    const { data: d } = useQuery({ queryKey: ['alarm-detail', id], queryFn: () => alarmWorkflowApi.get(id ?? 0), enabled: id !== null });
    const fmt = (s?: string) => (s ? new Date(s).toLocaleString(i18n.language) : '–');
    const stateText = (s: string) => t(`alarmwf.state.${s}`, { defaultValue: s });
    // What the server itself writes, not a person.
    const commentText = (c: string) => (c === 'by hand' ? t('alarmwf.system_comment.by_hand') : c === 'expired' ? t('alarmwf.system_comment.expired') : c);
    const stopText = (why: string) => t(`alarmwf.stop_reason.${why.toLowerCase().replace(/ /g, '_')}`, { defaultValue: why });
    const act = async (f: () => Promise<void>, ok: string) => {
        try {
            await f();
            toast.success(t(ok));
            setNote('');
            void qc.invalidateQueries({ queryKey: ['alarm-detail', id] });
            onChanged();
        } catch (e) { showApiError(e); }
    };
    return (
        <Dialog open={id !== null} onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-2xl max-h-[85vh] overflow-y-auto">
                {d && <>
                    <DialogHeader>
                        <DialogTitle className="flex items-center gap-2"><PriorityBadge priority={d.priority} /> {d.message || d.tag}</DialogTitle>
                        <DialogDescription className="flex items-center gap-2"><AlarmStateBadge state={d.state} /> {[d.message ? d.tag : '', d.site, d.area, d.machine].filter(Boolean).join(', ')}</DialogDescription>
                    </DialogHeader>
                    <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
                        <dt className="text-muted-foreground">{t('alarmwf.col_raised')}</dt><dd>{fmt(d.raised_at)}</dd>
                        <dt className="text-muted-foreground">{t('alarmwf.cleared')}</dt><dd>{fmt(d.cleared_at)}</dd>
                        <dt className="text-muted-foreground">{t('alarmwf.acked')}</dt><dd>{d.acked_at ? `${fmt(d.acked_at)}, ${d.acked_by}${d.ack_comment ? `: ${d.ack_comment}` : ''}` : '–'}</dd>
                        <dt className="text-muted-foreground">{t('alarmwf.col_response')}</dt><dd>{formatSeconds(d.response_target_s)}</dd>
                        {d.shelf && <><dt className="text-muted-foreground">{t(`alarmwf.state.${d.shelf.kind === 'shelved' ? 'SHLVD' : 'OOSRV'}`)}</dt>
                            <dd>{d.shelf.by}, {d.shelf.reason}{d.shelf.until ? `, ${t('alarmwf.until', { time: fmt(d.shelf.until) })}` : ''}</dd></>}
                        {d.escalation && <><dt className="text-muted-foreground">{t('alarmwf.escalation')}</dt>
                            <dd>{d.escalation.policy}, {t('alarmwf.escalated_level', { level: d.escalation.level })}{d.escalation.stop_reason ? `, ${t('alarmwf.stopped', { why: stopText(d.escalation.stop_reason) })}` : d.escalation.next_at ? `, ${t('alarmwf.next_at', { time: fmt(d.escalation.next_at) })}` : ''}</dd></>}
                    </dl>
                    {(d.cause || d.consequence || d.corrective_action) && (
                        <div className="rounded-md border p-3 text-sm space-y-1 bg-muted/30">
                            {d.cause && <p><span className="font-medium">{t('alarmwf.cause')}:</span> {d.cause}</p>}
                            {d.consequence && <p><span className="font-medium">{t('alarmwf.consequence')}:</span> {d.consequence}</p>}
                            {d.corrective_action && <p><span className="font-medium">{t('alarmwf.corrective_action')}:</span> {d.corrective_action}</p>}
                        </div>
                    )}
                    <div>
                        <h4 className="text-sm font-semibold mb-2">{t('alarmwf.log')}</h4>
                        <ol className="space-y-1.5 text-sm border-l pl-3">
                            {d.transitions.map(tr => (
                                <li key={tr.id}>
                                    <span className="tabular-nums text-muted-foreground">{fmt(tr.at)}</span>{' '}
                                    <span className="font-medium">{t(`alarmwf.action.${tr.action}`, { defaultValue: tr.action })}</span>
                                    {tr.to && tr.from !== tr.to && <span className="text-muted-foreground"> {t('alarmwf.from_to', { from: stateText(tr.from), to: stateText(tr.to) })}</span>}
                                    {tr.by && <span className="text-muted-foreground">, {tr.by === 'process' ? t('alarmwf.by_process') : tr.by === 'system' ? t('alarmwf.by_system') : tr.by}</span>}
                                    {tr.comment && <div className="text-muted-foreground">“{commentText(tr.comment)}”</div>}
                                </li>
                            ))}
                        </ol>
                    </div>
                    <div className="space-y-2">
                        <Textarea value={note} onChange={e => setNote(e.target.value)} placeholder={t('alarmwf.note_placeholder')} rows={2} />
                        <div className="flex gap-2 justify-end">
                            <Button size="sm" variant="outline" disabled={!note.trim()} onClick={() => act(() => alarmWorkflowApi.note(d.id, note), 'alarmwf.note_added')}>{t('alarmwf.add_note')}</Button>
                            {isAdmin && d.state !== 'NORM' && (
                                <Button size="sm" variant="destructive" disabled={!note.trim()} title={t('alarmwf.close_help')}
                                    onClick={() => act(() => alarmWorkflowApi.close(d.id, note), 'alarmwf.closed')}>{t('alarmwf.close')}</Button>
                            )}
                            {isAdmin && d.state !== 'OOSRV' && d.state !== 'NORM' && (
                                <Button size="sm" variant="outline" disabled={!note.trim()}
                                    onClick={() => act(async () => { await alarmWorkflowApi.outOfService([d.id], note); }, 'alarmwf.removed')}>{t('alarmwf.out_of_service')}</Button>
                            )}
                            {isAdmin && d.state === 'OOSRV' && (
                                <Button size="sm" variant="outline" onClick={() => act(async () => { await alarmWorkflowApi.returnToService([d.id]); }, 'alarmwf.restored')}>{t('alarmwf.return_to_service')}</Button>
                            )}
                        </div>
                    </div>
                </>}
            </DialogContent>
        </Dialog>
    );
}
