import { useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, History, Pencil, Plus, Timer } from 'lucide-react';
import { toast } from 'sonner';
import { laborApi, type CorrectInput, type Entry } from '@/api/labor';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { EmptyState } from '@/components/ui/empty-state';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { DataTablePagination } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { useCursorList } from '@/hooks/useCursorList';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import LaborClock from '@/components/labor/LaborClock';
import { showApiError } from '@/lib/api-error-handler';
import { decHours, efficiencyTone, fmtHours } from '@/lib/labor';
import { money } from '@/lib/qualityNc';
import { saveBlob } from '@/lib/download';
import { fmtNum, fmtTime, fromLocalInput, toLocalInput } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';

const GROUPS = ['operator', 'activity', 'order', 'machine', 'area', 'day'] as const;

/** A supervisor's correction: new times or activity, or void; the reason
 * stays with it for good. */
function CorrectDialog({ entry, creating, onClose }: { entry?: Entry; creating?: boolean; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const acts = useQuery({ queryKey: ['lab-acts-all'], queryFn: () => laborApi.activities(true) });
    const ops = useQuery({ queryKey: ['lab-operators'], queryFn: laborApi.operators, enabled: !!creating });
    const entryId = entry?.id ?? 0;
    const detail = useQuery({ queryKey: ['lab-entry', entryId], queryFn: () => laborApi.entry(entryId), enabled: entryId > 0 });
    const [start, setStart] = useState(entry ? toLocalInput(new Date(entry.start_at)) : '');
    const [end, setEnd] = useState(entry?.end_at ? toLocalInput(new Date(entry.end_at)) : '');
    const [activity, setActivity] = useState(entry?.activity ?? 'production');
    const [operator, setOperator] = useState<number | ''>('');
    const [order, setOrder] = useState(entry?.order_id ? String(entry.order_id) : '');
    const [reason, setReason] = useState('');
    const save = useMutation({
        mutationFn: (voiding: boolean) => {
            const body: CorrectInput = { reason, start_at: fromLocalInput(start), end_at: fromLocalInput(end), activity };
            if (order) body.order_id = Number(order);
            if (voiding) return laborApi.correct(entryId, { reason, void: true });
            if (creating) return laborApi.addEntry({ ...body, operator_id: operator || undefined });
            return laborApi.correct(entryId, body);
        },
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['lab-entries'] }); qc.invalidateQueries({ queryKey: ['lab-summary'] }); toast.success(t('lab.corrected')); onClose(); },
        onError: (e) => showApiError(e, t('lab.correct_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-lg overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{creating ? t('lab.add_entry') : t('lab.correct_title', { who: entry?.operator })}</DialogTitle>
                    <DialogDescription>{t('lab.correct_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">
                    {creating && (
                        <div className="grid gap-1 sm:col-span-2"><Label htmlFor="c-op">{t('lab.operator')}</Label>
                            <select id="c-op" className="h-10 rounded-md border border-input bg-background px-3 text-sm" value={operator} onChange={(e) => setOperator(e.target.value ? Number(e.target.value) : '')}>
                                <option value="">—</option>{(ops.data ?? []).filter((o) => o.active).map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
                            </select></div>
                    )}
                    <div className="grid gap-1"><Label htmlFor="c-start">{t('lab.start')}</Label><Input id="c-start" type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} /></div>
                    <div className="grid gap-1"><Label htmlFor="c-end">{t('lab.end')}</Label><Input id="c-end" type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} /></div>
                    <div className="grid gap-1"><Label htmlFor="c-act">{t('lab.activity')}</Label>
                        <select id="c-act" className="h-10 rounded-md border border-input bg-background px-3 text-sm" value={activity} onChange={(e) => setActivity(e.target.value)}>
                            {(acts.data ?? []).map((a) => <option key={a.id} value={a.code}>{a.name}</option>)}
                        </select></div>
                    <div className="grid gap-1"><Label htmlFor="c-order">{t('lab.order_id')}</Label><Input id="c-order" inputMode="numeric" value={order} onChange={(e) => setOrder(e.target.value)} /></div>
                    <div className="grid gap-1 sm:col-span-2"><Label htmlFor="c-reason">{t('lab.reason')}</Label>
                        <Textarea id="c-reason" rows={2} value={reason} onChange={(e) => setReason(e.target.value)} placeholder={t('lab.reason_placeholder')} /></div>
                </div>
                {(detail.data?.changes ?? []).length > 0 && (
                    <div className="space-y-1"><div className="flex items-center gap-1 text-sm font-medium"><History className="h-4 w-4" aria-hidden />{t('lab.changes')}</div>
                        <ul className="space-y-1 text-xs">{(detail.data?.changes ?? []).map((c, i) => <li key={i}>{fmtTime(c.at)} · {c.by} · {t(`lab.change.${c.action}`)}: {c.reason}</li>)}</ul></div>
                )}
                <DialogFooter className="gap-2">
                    {!creating && <Button variant="destructive" disabled={reason.trim().length < 3 || save.isPending} onClick={() => save.mutate(true)}>{t('lab.void')}</Button>}
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={reason.trim().length < 3 || save.isPending || (creating && (!operator || !start || !end))} onClick={() => save.mutate(false)}>{t('lab.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function Register() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const me = useQuery({ queryKey: ['lab-me', selectedOrgId], queryFn: laborApi.me, enabled: !!selectedOrgId });
    const [from, setFrom] = useState(daysAgoIso(7).slice(0, 10));
    const [to, setTo] = useState('');
    const [correcting, setCorrecting] = useState<Entry | null>(null);
    const [adding, setAdding] = useState(false);
    const filter = { from, to: to || undefined };
    const q = useCursorList(['lab-entries', selectedOrgId, from, to], (cursor) => laborApi.entriesPage(filter, cursor),
        { enabled: !!selectedOrgId, refetchInterval: 60_000 });
    const rows = q.rows;
    const page = usePagination(rows, 50);
    const canCorrect = !!(me.data?.admin || me.data?.supervisor);
    const exportCsv = useMutation({ mutationFn: () => laborApi.exportCsv(filter), onSuccess: (b) => saveBlob(b, `ore-operatore-${from}.csv`), onError: (e) => showApiError(e) });
    const total = rows.reduce((s, e) => s + e.credited_s, 0);
    const cost = rows.reduce((s, e) => s + (e.cost ?? 0), 0);
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-end gap-2">
                <div className="grid gap-1"><Label htmlFor="r-from">{t('lab.from')}</Label><Input id="r-from" type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></div>
                <div className="grid gap-1"><Label htmlFor="r-to">{t('lab.to')}</Label><Input id="r-to" type="date" value={to} onChange={(e) => setTo(e.target.value)} /></div>
                <Button variant="outline" className="gap-1" disabled={exportCsv.isPending} onClick={() => exportCsv.mutate()}><Download className="h-4 w-4" aria-hidden />CSV</Button>
                {canCorrect && <Button variant="outline" className="gap-1" onClick={() => setAdding(true)}><Plus className="h-4 w-4" aria-hidden />{t('lab.add_entry')}</Button>}
                <div className="ml-auto text-sm">{t('lab.total')} <b className="tabular-nums">{fmtHours(total)}</b>{me.data?.admin && <> · {money(cost, 'EUR', i18n.language)}</>}</div>
            </div>
            <p className="text-xs text-muted-foreground">{me.data?.admin ? t('lab.scope.admin') : me.data?.supervisor ? t('lab.scope.supervisor') : t('lab.scope.own')}</p>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <EmptyState icon={Timer} title={t('lab.no_entries')} className="rounded-md border" /> : (
                    <>
                        <div className="overflow-x-auto rounded-md border">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('lab.operator')}</TableHead><TableHead>{t('lab.activity')}</TableHead><TableHead>{t('lab.on')}</TableHead>
                                    <TableHead>{t('lab.start')}</TableHead><TableHead>{t('lab.end')}</TableHead>
                                    <TableHead className="text-right">{t('lab.clock_h')}</TableHead><TableHead className="text-right">{t('lab.credited_h')}</TableHead>
                                    {me.data?.admin && <TableHead className="text-right">{t('lab.cost')}</TableHead>}<TableHead />
                                </TableRow></TableHeader>
                                <TableBody>
                                    {page.visible.map((e) => (
                                        <TableRow key={e.id}>
                                            <TableCell className="font-medium">{e.operator}</TableCell>
                                            <TableCell>{e.activity_name}</TableCell>
                                            <TableCell className="max-w-56 truncate">{[e.order_code, e.operation_name, e.work_order, e.asset].filter(Boolean).join(' · ') || '—'}</TableCell>
                                            <TableCell className="whitespace-nowrap">{fmtTime(e.start_at)}</TableCell>
                                            <TableCell className="whitespace-nowrap">{e.end_at ? fmtTime(e.end_at) : <ToneBadge tone="good">{t('lab.running_now')}</ToneBadge>}
                                                {e.auto_stopped && <ToneBadge tone="warning" dot={false} className="ml-1">{t(`lab.stop_reason.${e.stop_reason}`, { defaultValue: e.stop_reason })}</ToneBadge>}
                                                {e.corrected && <ToneBadge tone="info" dot={false} className="ml-1">{t('lab.corrected_badge')}</ToneBadge>}</TableCell>
                                            <TableCell className="text-right tabular-nums">{fmtHours(e.elapsed_s)}</TableCell>
                                            <TableCell className="text-right tabular-nums">{fmtHours(e.credited_s)}</TableCell>
                                            {me.data?.admin && <TableCell className="text-right tabular-nums">{money(e.cost ?? 0, 'EUR', i18n.language)}</TableCell>}
                                            <TableCell className="text-right">{canCorrect && (
                                                <Button size="icon" variant="ghost" aria-label={t('lab.correct_title', { who: e.operator })} onClick={() => setCorrecting(e)}><Pencil className="h-4 w-4" aria-hidden /></Button>)}</TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <DataTablePagination {...page} more={q} />
                    </>
                )}
            </QueryState>
            {correcting && <CorrectDialog entry={correcting} onClose={() => setCorrecting(null)} />}
            {adding && <CorrectDialog creating onClose={() => setAdding(false)} />}
        </div>
    );
}

function Summary() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [group, setGroup] = useState<(typeof GROUPS)[number]>('operator');
    const [days, setDays] = useState(7);
    const q = useQuery({ queryKey: ['lab-summary', selectedOrgId, group, days], queryFn: () => laborApi.summary(group, daysAgoIso(days)), enabled: !!selectedOrgId });
    const rows = q.data?.rows ?? [];
    const sel = 'h-9 rounded-md border border-input bg-background px-2 text-sm';
    const tot = rows.reduce((a, r) => ({ d: a.d + r.direct_s, s: a.s + r.setup_s, i: a.i + r.indirect_s }), { d: 0, s: 0, i: 0 });
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap gap-2">
                <select aria-label={t('lab.group_by')} className={sel} value={group} onChange={(e) => setGroup(e.target.value as (typeof GROUPS)[number])}>
                    {GROUPS.map((g) => <option key={g} value={g}>{t(`lab.by.${g}`)}</option>)}
                </select>
                <select aria-label={t('lab.period')} className={sel} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {[1, 7, 30, 90].map((d) => <option key={d} value={d}>{t('qnc.last_days', { count: d })}</option>)}
                </select>
            </div>
            <KpiGrid className="xl:grid-cols-4">
                <KpiTile label={t('lab.direct')} value={fmtNum(decHours(tot.d), 1)} unit="h" />
                <KpiTile label={t('lab.setup')} value={fmtNum(decHours(tot.s), 1)} unit="h" />
                <KpiTile label={t('lab.indirect')} value={fmtNum(decHours(tot.i), 1)} unit="h" />
                <KpiTile label={t('lab.indirect_share')} value={tot.d + tot.s + tot.i > 0 ? fmtNum((tot.i / (tot.d + tot.s + tot.i)) * 100, 0) : '—'} unit="%" help={t('lab.indirect_share_help')} />
            </KpiGrid>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader><TableRow><TableHead>{t(`lab.by.${group}`)}</TableHead><TableHead className="text-right">{t('lab.direct')}</TableHead>
                            <TableHead className="text-right">{t('lab.setup')}</TableHead><TableHead className="text-right">{t('lab.indirect')}</TableHead>
                            <TableHead className="text-right">{t('lab.total')}</TableHead>{rows.some((r) => r.cost !== undefined) && <TableHead className="text-right">{t('lab.cost')}</TableHead>}</TableRow></TableHeader>
                        <TableBody>{rows.map((r) => (
                            <TableRow key={r.key || '—'}><TableCell>{r.label || '—'}</TableCell><TableCell className="text-right tabular-nums">{fmtHours(r.direct_s)}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmtHours(r.setup_s)}</TableCell><TableCell className="text-right tabular-nums">{fmtHours(r.indirect_s)}</TableCell>
                                <TableCell className="text-right font-medium tabular-nums">{fmtHours(r.total_s)}</TableCell>
                                {r.cost !== undefined && <TableCell className="text-right tabular-nums">{money(r.cost, 'EUR', i18n.language)}</TableCell>}</TableRow>
                        ))}</TableBody>
                    </Table>
                </div>
            </QueryState>
        </div>
    );
}

function Efficiency() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [days, setDays] = useState(30);
    const [open, setOpen] = useState<number | null>(null);
    const q = useQuery({ queryKey: ['lab-eff', selectedOrgId, days], queryFn: () => laborApi.efficiencyOver(daysAgoIso(days)), enabled: !!selectedOrgId });
    const rows = q.data ?? [];
    const pct = (e: number | null) => (e == null ? '—' : `${fmtNum(e, 1)} %`);
    return (
        <div className="space-y-3">
            <p className="text-sm text-muted-foreground">{t('lab.eff_help')}</p>
            <select aria-label={t('lab.period')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={days} onChange={(e) => setDays(Number(e.target.value))}>
                {[7, 30, 90].map((d) => <option key={d} value={d}>{t('qnc.last_days', { count: d })}</option>)}
            </select>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <EmptyState icon={Timer} title={t('lab.no_orders')} className="rounded-md border" /> : (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('lab.order')}</TableHead><TableHead>{t('lab.item')}</TableHead>
                                <TableHead className="text-right">{t('lab.standard_h')}</TableHead><TableHead className="text-right">{t('lab.actual_h')}</TableHead>
                                <TableHead className="text-right">{t('lab.efficiency')}</TableHead>{rows.some((r) => r.cost !== undefined) && <TableHead className="text-right">{t('lab.cost')}</TableHead>}</TableRow></TableHeader>
                            <TableBody>{rows.flatMap((o) => [
                                <TableRow key={o.order_id} className="cursor-pointer" onClick={() => setOpen(open === o.order_id ? null : o.order_id)} aria-expanded={open === o.order_id}>
                                    <TableCell className="font-medium">{o.code}</TableCell><TableCell>{o.item}</TableCell>
                                    <TableCell className="text-right tabular-nums">{fmtHours(o.standard_s)}</TableCell><TableCell className="text-right tabular-nums">{fmtHours(o.actual_s)}</TableCell>
                                    <TableCell className="text-right"><ToneBadge tone={efficiencyTone(o.efficiency)}>{pct(o.efficiency)}</ToneBadge></TableCell>
                                    {o.cost !== undefined && <TableCell className="text-right tabular-nums">{money(o.cost, o.currency ?? 'EUR', i18n.language)}</TableCell>}
                                </TableRow>,
                                ...(open === o.order_id ? o.operations.map((op, i) => (
                                    <TableRow key={`${o.order_id}-${i}`} className="bg-muted/30 text-sm">
                                        <TableCell className="pl-8">{op.seq ? `${op.seq} ` : ''}{op.name}</TableCell><TableCell>{op.machine} · {t('lab.operators_n', { count: op.operators })}</TableCell>
                                        <TableCell className="text-right tabular-nums">{fmtHours(op.standard_s)}</TableCell><TableCell className="text-right tabular-nums">{fmtHours(op.actual_s)}</TableCell>
                                        <TableCell className="text-right">{pct(op.efficiency)}</TableCell>
                                        {op.cost !== undefined && <TableCell className="text-right tabular-nums">{money(op.cost, o.currency ?? 'EUR', i18n.language)}</TableCell>}
                                    </TableRow>
                                )) : []),
                            ])}</TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
        </div>
    );
}

/** Operator labor: clocking oneself, the register (one's own, a
 * supervisor's area, everything for administrators), the hours by group,
 * the efficiency of the orders. */
export default function LaborPage() {
    const { t } = useTranslation();
    const [params, setParams] = useSearchParams();
    const tab = params.get('tab') ?? 'clock';
    const tabs = useMemo(() => ['clock', 'register', 'summary', 'efficiency'], []);
    return (
        <div className="space-y-4">
            <PageHeader title={t('lab.title')} icon={Timer} description={t('lab.help')} />
            <Tabs value={tabs.includes(tab) ? tab : 'clock'} onValueChange={(v) => setParams({ tab: v })}>
                <TabsList className="flex-wrap">
                    {tabs.map((x) => <TabsTrigger key={x} value={x}>{t(`lab.tab.${x}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="clock" className="mx-auto max-w-2xl pt-3"><LaborClock source="web" /></TabsContent>
                <TabsContent value="register" className="pt-3"><Register /></TabsContent>
                <TabsContent value="summary" className="pt-3"><Summary /></TabsContent>
                <TabsContent value="efficiency" className="pt-3"><Efficiency /></TabsContent>
            </Tabs>
        </div>
    );
}
