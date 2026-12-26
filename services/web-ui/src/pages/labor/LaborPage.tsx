import { Fragment, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronDown, ChevronRight, Pencil, Plus, Timer } from '@/components/icons';
import { toast } from 'sonner';
import { laborApi, type CorrectInput, type Entry } from '@/api/labor';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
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
import { InfoTip, KpiGrid, KpiTile } from '@/components/verticals/kit';
import { LinkPicker } from '@/components/custom-fields/CustomFieldInput';
import LaborClock from '@/components/labor/LaborClock';
import { showApiError } from '@/lib/api-error-handler';
import { decHours, efficiencyTone, fmtHours } from '@/lib/labor';
import { money } from '@/lib/qualityNc';
import { saveBlob } from '@/lib/download';
import { fmtNum, fmtWhen, fromLocalInput, toLocalInput } from '@/lib/mesFormat';
import { daysAgoIso } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { NativeSelect } from '@/components/ui/native-select';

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
    const [order, setOrder] = useState<number | null>(entry?.order_id ?? null);
    const [reason, setReason] = useState('');
    const save = useMutation({
        mutationFn: (voiding: boolean) => {
            const body: CorrectInput = { reason, start_at: fromLocalInput(start), end_at: fromLocalInput(end), activity };
            if (order) body.order_id = order;
            if (voiding) return laborApi.correct(entryId, { reason, void: true });
            if (creating) return laborApi.addEntry({ ...body, operator_id: operator || undefined });
            return laborApi.correct(entryId, body);
        },
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['lab-entries'] }); qc.invalidateQueries({ queryKey: ['lab-summary'] }); toast.success(t('lab.corrected')); onClose(); },
        onError: (e) => showApiError(e, t('lab.correct_failed')),
    });
    const why = reason.trim().length >= 3;
    // On the same local clock they compare as they are written; an entry
    // already there may have lasted less than a minute.
    const now = toLocalInput(new Date());
    const wrong = start > now || end > now ? t('lab.in_future')
        : !start || !end ? undefined
            : end < start || (creating && end === start) ? t('lab.end_before_start')
                : new Date(end).getTime() - new Date(start).getTime() > 24 * 3600_000 ? t('lab.over_a_day') : undefined;
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{creating ? t('lab.add_entry') : t('lab.correct')}</DialogTitle>
                    <DialogDescription>{creating ? t('lab.add_help') : [entry?.operator, entry?.activity_name, entry?.order_code].filter(Boolean).join(', ')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    {creating && (
                        <Field label={t('lab.operator')} htmlFor="c-op" className="sm:col-span-2">
                            <NativeSelect id="c-op" className="w-full" value={operator} onChange={(e) => setOperator(e.target.value ? Number(e.target.value) : '')}>
                                <option value="">{t('qnc.pick_person')}</option>{(ops.data ?? []).filter((o) => o.active).map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
                            </NativeSelect>
                        </Field>
                    )}
                    <Field label={t('lab.start')} htmlFor="c-start"><Input id="c-start" type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} /></Field>
                    <Field label={t('lab.end')} htmlFor="c-end" error={wrong}><Input id="c-end" type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} /></Field>
                    <Field label={t('lab.activity')} htmlFor="c-act">
                        <NativeSelect id="c-act" className="w-full" value={activity} onChange={(e) => setActivity(e.target.value)}>
                            {(acts.data ?? []).map((a) => <option key={a.id} value={a.code}>{a.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('lab.order_id')} htmlFor="c-order" optional><LinkPicker id="c-order" entity="production_order" value={order} onChange={(v) => setOrder(v == null ? null : Number(v))} /></Field>
                    <Field label={t('lab.reason')} htmlFor="c-reason" hint={t('lab.reason_hint')} className="sm:col-span-2">
                        <Textarea id="c-reason" rows={2} value={reason} onChange={(e) => setReason(e.target.value)} placeholder={t('lab.reason_placeholder')} />
                    </Field>
                </div>
                {(detail.data?.changes ?? []).length > 0 && (
                    <div className="space-y-1 border-t pt-4 text-sm">
                        <h3 className="font-semibold">{t('lab.changes')}</h3>
                        <ul className="divide-y">{(detail.data?.changes ?? []).map((c, i) => (
                            <li key={i} className="py-1.5"><span className="font-medium">{t(`lab.change.${c.action}`)}</span><span className="text-muted-foreground">, {c.by}, {fmtWhen(c.at)}</span><span className="block">{c.reason}</span></li>
                        ))}</ul>
                    </div>
                )}
                <DialogFooter>
                    {!creating && <Button variant="outline" className="text-destructive hover:text-destructive sm:mr-auto" disabled={!why || save.isPending} onClick={() => save.mutate(true)}>{t('lab.void')}</Button>}
                    <Button variant="outline" onClick={onClose}>{creating ? t('common.cancel') : t('common.back')}</Button>
                    <Button disabled={!why || !!wrong || save.isPending || (creating && (!operator || !start || !end))} onClick={() => save.mutate(false)}>{t('lab.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** The currency of the costs, which only an administrator sees. */
function useCurrency(admin: boolean | undefined): string {
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['lab-settings', selectedOrgId], queryFn: laborApi.settings, enabled: !!selectedOrgId && !!admin, staleTime: 5 * 60_000 });
    return q.data?.currency || 'EUR';
}

function Empty({ title }: { title: string }) {
    const { t } = useTranslation();
    return <div className="rounded-lg border bg-card"><EmptyState icon={Timer} title={title} description={t('lab.empty_hint')} /></div>;
}

function Register() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const me = useQuery({ queryKey: ['lab-me', selectedOrgId], queryFn: laborApi.me, enabled: !!selectedOrgId });
    const [from, setFrom] = useState(() => toLocalInput(new Date(Date.now() - 7 * 86_400_000)).slice(0, 10));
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
    const currency = useCurrency(me.data?.admin);
    const total = rows.reduce((s, e) => s + e.credited_s, 0);
    const cost = rows.reduce((s, e) => s + (e.cost ?? 0), 0);
    return (
        <div className="space-y-3">
            <Toolbar>
                <div className="flex items-center gap-2 max-sm:w-full">
                    <Input type="date" aria-label={t('lab.from')} value={from} onChange={(e) => setFrom(e.target.value)} className="min-w-0 flex-1 max-sm:pl-2.5 max-sm:pr-1.5 sm:w-40 sm:flex-none" />
                    <span className="text-sm text-muted-foreground">{t('lab.to').toLowerCase()}</span>
                    <Input type="date" aria-label={t('lab.to')} value={to} onChange={(e) => setTo(e.target.value)} className="min-w-0 flex-1 max-sm:pl-2.5 max-sm:pr-1.5 sm:w-40 sm:flex-none" />
                </div>
                <div className="flex flex-wrap gap-2 sm:ml-auto">
                    <Button variant="outline" disabled={exportCsv.isPending} onClick={() => exportCsv.mutate()}>{t('lab.export')}</Button>
                    {canCorrect && <Button variant="outline" onClick={() => setAdding(true)}><Plus className="size-4" aria-hidden />{t('lab.add_entry')}</Button>}
                </div>
            </Toolbar>
            <div className="flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1 text-sm">
                <p className="text-muted-foreground">{me.data?.admin ? t('lab.scope.admin') : me.data?.supervisor ? t('lab.scope.supervisor') : t('lab.scope.own')}</p>
                {rows.length > 0 && (
                    <p>{t(q.hasMore ? 'lab.total_loaded' : 'lab.total')} <span className="font-semibold">{fmtHours(total)}</span>
                        {me.data?.admin && <span className="ml-3 font-semibold">{money(cost, currency, i18n.language)}</span>}</p>
                )}
            </div>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <Empty title={t('lab.no_entries')} /> : (
                    <>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('lab.operator')}</TableHead><TableHead>{t('lab.activity')}</TableHead><TableHead>{t('lab.on')}</TableHead>
                                    <TableHead>{t('lab.start')}</TableHead><TableHead>{t('lab.end')}</TableHead>
                                    <TableHead className="text-right">{t('lab.clock_h')}</TableHead><TableHead className="text-right">{t('lab.credited_h')}</TableHead>
                                    {me.data?.admin && <TableHead className="text-right">{t('lab.cost')}</TableHead>}{canCorrect && <TableHead className="w-12"><span className="sr-only">{t('common.actions')}</span></TableHead>}
                                </TableRow></TableHeader>
                                <TableBody>
                                    {page.visible.map((e) => {
                                        const on = [e.order_code || e.work_order, e.operation_name].filter(Boolean).join(', ');
                                        return (
                                            <TableRow key={e.id}>
                                                <TableCell className="font-medium">{e.operator}</TableCell>
                                                <TableCell>{e.activity_name}</TableCell>
                                                <TableCell className="max-w-72">
                                                    <span>{on || e.asset || '–'}{on && e.asset && <span className="block text-muted-foreground">{e.asset}</span>}</span>
                                                </TableCell>
                                                <TableCell className="whitespace-nowrap">{fmtWhen(e.start_at)}</TableCell>
                                                <TableCell>
                                                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1 max-sm:justify-end">
                                                        {e.end_at ? <span className="whitespace-nowrap">{fmtWhen(e.end_at)}</span> : <ToneBadge tone="info">{t('lab.running_now')}</ToneBadge>}
                                                        {e.auto_stopped && (e.stop_reason === 'max_open_hours'
                                                            ? <ToneBadge tone="warning">{t('lab.stop_reason.max_open_hours')}</ToneBadge>
                                                            : <span className="text-muted-foreground">{t(`lab.stop_reason.${e.stop_reason}`, { defaultValue: e.stop_reason })}</span>)}
                                                        {e.corrected && <Badge variant="outline">{t('lab.corrected_badge')}</Badge>}
                                                    </span>
                                                </TableCell>
                                                <TableCell className="text-right text-muted-foreground">{fmtHours(e.elapsed_s)}</TableCell>
                                                <TableCell className="text-right font-medium">{fmtHours(e.credited_s)}</TableCell>
                                                {me.data?.admin && <TableCell className="whitespace-nowrap text-right">{money(e.cost ?? 0, currency, i18n.language)}</TableCell>}
                                                {canCorrect && <TableCell className="text-right"><IconButton icon={Pencil} label={t('lab.correct_title', { who: e.operator })} onClick={() => setCorrecting(e)} /></TableCell>}
                                            </TableRow>
                                        );
                                    })}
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
    const costs = rows.some((r) => r.cost !== undefined);
    const currency = useCurrency(costs);
    const tot = rows.reduce((a, r) => ({ d: a.d + r.direct_s, s: a.s + r.setup_s, i: a.i + r.indirect_s }), { d: 0, s: 0, i: 0 });
    const all = tot.d + tot.s + tot.i;
    const label = (s: string) => (group === 'day' && /^\d{4}-\d{2}-\d{2}/.test(s) ? new Date(`${s.slice(0, 10)}T12:00:00`).toLocaleDateString(i18n.language, { weekday: 'short', day: 'numeric', month: 'short' }) : s) || t('lab.unnamed');
    return (
        <div className="space-y-4">
            <Toolbar>
                <NativeSelect aria-label={t('lab.group_by')} value={group} onChange={(e) => setGroup(e.target.value as (typeof GROUPS)[number])}>
                    {GROUPS.map((g) => <option key={g} value={g}>{t(`lab.by.${g}`)}</option>)}
                </NativeSelect>
                <NativeSelect aria-label={t('lab.period')} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {[1, 7, 30, 90].map((d) => <option key={d} value={d}>{t('qnc.last_days', { count: d })}</option>)}
                </NativeSelect>
            </Toolbar>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <Empty title={t('lab.no_entries')} /> : (
                    <>
                        <KpiGrid className="xl:grid-cols-4">
                            <KpiTile label={t('lab.direct')} value={fmtNum(decHours(tot.d), 1)} unit="h" />
                            <KpiTile label={t('lab.setup')} value={fmtNum(decHours(tot.s), 1)} unit="h" />
                            <KpiTile label={t('lab.indirect')} value={fmtNum(decHours(tot.i), 1)} unit="h" />
                            <KpiTile label={t('lab.indirect_share')} value={all > 0 ? fmtNum((tot.i / all) * 100, 0) : '–'} unit={all > 0 ? '%' : undefined} help={t('lab.indirect_share_help')} />
                        </KpiGrid>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow><TableHead>{t(`lab.by.${group}`)}</TableHead><TableHead className="text-right">{t('lab.direct')}</TableHead>
                                    <TableHead className="text-right">{t('lab.setup')}</TableHead><TableHead className="text-right">{t('lab.indirect')}</TableHead>
                                    <TableHead className="text-right">{t('lab.total')}</TableHead>{costs && <TableHead className="text-right">{t('lab.cost')}</TableHead>}</TableRow></TableHeader>
                                <TableBody>{rows.map((r) => (
                                    <TableRow key={r.key || '–'}><TableCell className="font-medium">{label(r.label)}</TableCell><TableCell className="text-right">{fmtHours(r.direct_s)}</TableCell>
                                        <TableCell className="text-right">{fmtHours(r.setup_s)}</TableCell><TableCell className="text-right">{fmtHours(r.indirect_s)}</TableCell>
                                        <TableCell className="text-right font-medium">{fmtHours(r.total_s)}</TableCell>
                                        {costs && <TableCell className="whitespace-nowrap text-right">{money(r.cost, currency, i18n.language)}</TableCell>}</TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                    </>
                )}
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
    const costs = rows.some((r) => r.cost !== undefined);
    // On target it is a plain figure: only what falls short asks for attention.
    // With no standard time to measure against, 0 % would read as a fault.
    const rate = (e: number | null, standard: number) => {
        if (e == null || standard <= 0) return '–';
        const tone = efficiencyTone(e);
        const text = `${fmtNum(e, 1)} %`;
        return tone === 'warning' || tone === 'critical' ? <ToneBadge tone={tone}>{text}</ToneBadge> : text;
    };
    return (
        <div className="space-y-3">
            <Toolbar>
                <NativeSelect aria-label={t('lab.period')} value={days} onChange={(e) => setDays(Number(e.target.value))}>
                    {[7, 30, 90].map((d) => <option key={d} value={d}>{t('qnc.last_days', { count: d })}</option>)}
                </NativeSelect>
                <span className="inline-flex items-center gap-1 text-sm text-muted-foreground">{t('lab.eff_help')}<InfoTip>{t('lab.eff_formula')}</InfoTip></span>
            </Toolbar>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <Empty title={t('lab.no_orders')} /> : (
                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('lab.order')}</TableHead><TableHead>{t('lab.item')}</TableHead>
                                <TableHead className="text-right">{t('lab.standard_h')}</TableHead><TableHead className="text-right">{t('lab.actual_h')}</TableHead>
                                <TableHead className="text-right">{t('lab.efficiency')}</TableHead>{costs && <TableHead className="text-right">{t('lab.cost')}</TableHead>}</TableRow></TableHeader>
                            <TableBody>{rows.map((o) => {
                                const shown = open === o.order_id;
                                const Chevron = shown ? ChevronDown : ChevronRight;
                                return (
                                    <Fragment key={o.order_id}>
                                        <TableRow>
                                            <TableCell>
                                                <button type="button" aria-expanded={shown} onClick={() => setOpen(shown ? null : o.order_id)}
                                                    className="-ml-1 inline-flex min-h-8 items-center gap-1 rounded-sm pr-1 font-medium hover:underline max-sm:min-h-11 max-sm:text-base">
                                                    <Chevron className="size-4 text-muted-foreground" aria-hidden />{o.code}
                                                </button>
                                            </TableCell>
                                            <TableCell>{o.item}</TableCell>
                                            <TableCell className="text-right">{fmtHours(o.standard_s)}</TableCell><TableCell className="text-right">{fmtHours(o.actual_s)}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right">{rate(o.efficiency, o.standard_s)}</TableCell>
                                            {costs && <TableCell className="whitespace-nowrap text-right">{money(o.cost, o.currency ?? 'EUR', i18n.language)}</TableCell>}
                                        </TableRow>
                                        {shown && o.operations.map((op, i) => (
                                            <TableRow key={i} className="bg-muted/50">
                                                <TableCell className="pl-9! max-sm:pl-0!">{op.seq ? `${op.seq} ` : ''}{op.name}</TableCell>
                                                <TableCell><span>{op.machine}<span className="block text-muted-foreground">{t('lab.operators_n', { count: op.operators })}</span></span></TableCell>
                                                <TableCell className="text-right">{fmtHours(op.standard_s)}</TableCell><TableCell className="text-right">{fmtHours(op.actual_s)}</TableCell>
                                                <TableCell className="whitespace-nowrap text-right">{rate(op.efficiency, op.standard_s)}</TableCell>
                                                {costs && <TableCell className="whitespace-nowrap text-right">{money(op.cost, o.currency ?? 'EUR', i18n.language)}</TableCell>}
                                            </TableRow>
                                        ))}
                                    </Fragment>
                                );
                            })}</TableBody>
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
            <PageHeader title={t('lab.title')} description={t('lab.help')} />
            <Tabs value={tabs.includes(tab) ? tab : 'clock'} onValueChange={(v) => setParams({ tab: v })}>
                <TabsList>
                    {tabs.map((x) => <TabsTrigger key={x} value={x}>{t(`lab.tab.${x}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="clock" className="pt-3"><LaborClock source="web" wide /></TabsContent>
                <TabsContent value="register" className="pt-3"><Register /></TabsContent>
                <TabsContent value="summary" className="pt-3"><Summary /></TabsContent>
                <TabsContent value="efficiency" className="pt-3"><Efficiency /></TabsContent>
            </Tabs>
        </div>
    );
}
