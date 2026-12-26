import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Download, FileText } from '@/components/icons';

import { tenantBillingApi, type Cycle, type MeterResult, type Statement } from '@/api/tenantBilling';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { InfoTip, Section } from '@/components/verticals/kit';
import { PickOrg } from '@/components/buildings/common';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { toLocalInput } from '@/lib/buildings';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { fmtDay, fmtWhen } from '@/lib/mesFormat';
import { money, periodOf, previousPeriod, statementNote, statementTone } from '@/lib/tenantBilling';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { bandName } from './bandName';

// Tenant statements (docs/modules/TENANT_BILLING.md): preview a period,
// store its drafts, issue them (numbered, frozen), correct an issued one
// with a credit or debit note, PDF per tenant and CSV for accounting.
// Allocation statements, not electronic invoices.

/** The day of the person at the desk, not of Greenwich. */
const today = () => toLocalInput(new Date()).slice(0, 10);

const CYCLES: Cycle[] = ['monthly', 'bimonthly', 'quarterly', 'custom'];

/** "17 dic 2026 – 23 dic 2026" */
const periodText = (s: Pick<Statement, 'period_from' | 'period_to'>) => `${fmtDay(s.period_from)} – ${fmtDay(s.period_to)}`;

function Reading({ r }: { r: MeterResult['start'] }) {
    const { i18n } = useTranslation();
    if (!r) return <span className="text-muted-foreground">–</span>;
    return (
        <span className="block">
            {r.value.toLocaleString(i18n.language, { maximumFractionDigits: 3 })}
            <span className="block text-xs text-muted-foreground">{fmtWhen(r.at)}</span>
        </span>
    );
}

const noteText = (note: string, t: TFunction) => {
    const known = statementNote(note);
    return known ? t(known.key, { a: known.a, b: known.b }) : note;
};

function StatementView({ st }: { st: Statement }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const num = (v: number, d = 3) => v.toLocaleString(i18n.language, { maximumFractionDigits: d });
    return (
        <div className="space-y-6 text-sm">
            {st.warnings.length > 0 && (
                <Alert variant="warning"><AlertTriangle aria-hidden />
                    <AlertDescription><ul className="space-y-1">{st.warnings.map((w, i) => <li key={i} className="first-letter:uppercase">{noteText(w, t)}</li>)}</ul></AlertDescription>
                </Alert>
            )}
            <DetailList columns={2}>
                <DetailItem label={t('tb.tenant')}>{st.tenant.name}</DetailItem>
                <DetailItem label={t('tb.period')}>{periodText(st)}</DetailItem>
                <DetailItem label={t('tb.vat_number')}>{st.tenant.vat_number}</DetailItem>
                <DetailItem label={t('tb.fiscal_code')}>{st.tenant.fiscal_code}</DetailItem>
            </DetailList>
            <section className="space-y-2">
                <h3 className="font-semibold">{t('tb.items')}</h3>
                <div className="overflow-hidden rounded-lg border">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('tb.item')}</TableHead><TableHead>{t('tb.band')}</TableHead><TableHead className="text-right">{t('tb.quantity')}</TableHead>
                            <TableHead className="text-right">{t('tb.price')}</TableHead><TableHead className="text-right">{t('tb.vat')}</TableHead><TableHead className="text-right">{t('tb.amount')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>
                            {st.lines.map((l, i) => (
                                <TableRow key={i}>
                                    <TableCell>
                                        <div>
                                            <span className="font-medium">{l.text || l.rule || t(`tb.utility.${l.utility}`)}</span>
                                            <span className="block text-xs text-muted-foreground">
                                                {[!l.text && l.rule ? t(`tb.utility.${l.utility}`) : '', l.method ? `${t(`tb.method_${l.method}`)}${l.share_pct !== undefined ? ` ${num(l.share_pct, 2)} %` : ''}` : ''].filter(Boolean).join(', ')}
                                            </span>
                                            {/* A phone has two figures per item: how much and what it costs. */}
                                            <span className="block text-xs text-muted-foreground sm:hidden">
                                                {[l.band && bandName(t, l.band), t('tb.quantity_at', { q: `${num(l.quantity)} ${l.unit ?? ''}`.trim(), price: num(l.price, 5) }), `${t('tb.vat')} ${l.vat_pct} %`].filter(Boolean).join(', ')}
                                            </span>
                                            {l.estimated && <StatusBadge tone="warning" dot={false}>{t('tb.estimated')}</StatusBadge>}
                                        </div>
                                    </TableCell>
                                    <TableCell className="max-sm:hidden!">{l.band && bandName(t, l.band)}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right max-sm:hidden!"><span>{num(l.quantity)} <span className="text-muted-foreground">{l.unit}</span></span></TableCell>
                                    <TableCell className="text-right max-sm:hidden!">{num(l.price, 5)}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right max-sm:hidden!">{l.vat_pct} %</TableCell>
                                    <TableCell className="whitespace-nowrap text-right font-medium">{money(l.amount, st.currency, lang)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
                <DetailList className="ml-auto sm:w-72 sm:pr-4">
                    <DetailItem label={t('tb.net')}>{money(st.totals.net, st.currency, lang)}</DetailItem>
                    <DetailItem label={t('tb.vat')}>{money(st.totals.vat, st.currency, lang)}</DetailItem>
                    <DetailItem label={t('tb.total')}><span className="text-lg font-semibold">{money(st.totals.total, st.currency, lang)}</span></DetailItem>
                </DetailList>
            </section>
            {st.meters.length > 0 && (
                <section className="space-y-2">
                    <h3 className="font-semibold">{t('tb.meters_read')}</h3>
                    <div className="overflow-hidden rounded-lg border">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('tb.meter')}</TableHead><TableHead className="text-right">{t('tb.start_reading')}</TableHead>
                                <TableHead className="text-right">{t('tb.end_reading')}</TableHead><TableHead className="text-right">{t('tb.consumption')}</TableHead>
                                <TableHead>{t('tb.method')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {st.meters.map((m) => (
                                    <TableRow key={m.meter_id}>
                                        <TableCell className="font-medium">{m.name}</TableCell>
                                        <TableCell className="text-right"><Reading r={m.start} /></TableCell>
                                        <TableCell className="text-right"><Reading r={m.end} /></TableCell>
                                        <TableCell className="whitespace-nowrap text-right">{m.method === 'missing' ? <span className="text-muted-foreground">–</span> : <span>{num(m.quantity)} <span className="text-muted-foreground">{m.unit}</span></span>}</TableCell>
                                        <TableCell>
                                            <div>
                                                {m.estimated ? <StatusBadge tone="warning" dot={false}>{t(`tb.cons_${m.method}`)}</StatusBadge> : t(`tb.cons_${m.method}`)}
                                                {(m.replacements?.length ?? 0) > 0 && <span className="block text-xs text-muted-foreground">{t('tb.replacements', { n: m.replacements?.length })}</span>}
                                                {(m.rollovers ?? 0) > 0 && <span className="block text-xs text-muted-foreground">{t('tb.rollover')}</span>}
                                                {m.note && <span className="block text-xs text-muted-foreground first-letter:uppercase">{noteText(m.note, t)}</span>}
                                            </div>
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </section>
            )}
        </div>
    );
}

export default function TenantBillingPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    const [cycle, setCycle] = useState<Cycle>('monthly');
    const first = previousPeriod('monthly', today());
    const [from, setFrom] = useState(first.from);
    const [to, setTo] = useState(first.to);
    const [status, setStatus] = useState<'all' | 'draft' | 'issued'>('all');
    const [previewed, setPreviewed] = useState<{ of: string; rows: Statement[] } | null>(null);
    const [viewing, setViewing] = useState<Statement | null>(null);
    const list = useQuery({ queryKey: ['tb-statements', selectedOrgId, site, status], enabled: !!selectedOrgId,
        queryFn: () => tenantBillingApi.statements({ site_id: site || undefined, status: status === 'all' ? undefined : status }) });
    const refresh = () => qc.invalidateQueries({ queryKey: ['tb-statements'] });
    const period = { site_id: site, from, to, lang };
    // The figures belong to the site and the period they were asked for.
    const asked = `${site} ${from} ${to}`;
    const preview = previewed?.of === asked ? previewed.rows : null;
    const doPreview = useMutation({ mutationFn: async () => ({ of: asked, rows: await tenantBillingApi.preview(period) }), onSuccess: setPreviewed, onError: (e) => showApiError(e) });
    const generate = useMutation({
        mutationFn: () => tenantBillingApi.generate(period),
        onSuccess: (r) => {
            refresh();
            setPreviewed(null);
            showApiSuccess(t('tb.generated', { count: r.statements.length }) + (r.skipped_issued.length ? ` ${t('tb.skipped', { names: r.skipped_issued.join(', ') })}` : ''));
        },
        onError: (e) => showApiError(e),
    });
    const act = useMutation({
        mutationFn: async ({ kind, id }: { kind: 'issue' | 'recompute' | 'correct' | 'delete'; id: number }) => {
            if (kind === 'issue') return tenantBillingApi.issue(id);
            if (kind === 'recompute') return tenantBillingApi.recompute(id);
            if (kind === 'correct') return tenantBillingApi.correct(id, {});
            return tenantBillingApi.deleteStatement(id);
        },
        onSuccess: (_, { kind }) => { refresh(); showApiSuccess(t(`tb.done_${kind}`)); },
        onError: (e) => showApiError(e),
    });
    const pdf = async (s: Statement) => {
        try {
            saveBlob(await tenantBillingApi.pdf(s.id, lang), `rendiconto-${s.number || `bozza-${s.id}`}.pdf`);
        } catch (e) { showApiError(e); }
    };
    const csv = async () => {
        try {
            saveBlob(await tenantBillingApi.csv({ site_id: site || undefined, from, to }), 'rendiconti-inquilini.csv');
        } catch (e) { showApiError(e); }
    };
    const pickCycle = (c: Cycle) => {
        setCycle(c);
        if (c !== 'custom') {
            const p = previousPeriod(c, today());
            setFrom(p.from);
            setTo(p.to);
        }
    };
    const issue = async (s: Statement) => {
        if (!await confirmAction({ title: t('tb.confirm_issue', { name: s.tenant_name }), description: t('tb.issue_warning'), confirmLabel: t('tb.issue') })) return;
        setViewing(null);
        act.mutate({ kind: 'issue', id: s.id });
    };
    const rowActions = (s: Statement): RowAction[] => {
        const actions: RowAction[] = [{ id: 'pdf', label: t('tb.pdf'), onSelect: () => void pdf(s) }];
        if (isAdmin && s.status === 'draft') {
            actions.unshift({ id: 'issue', label: t('tb.issue'), primary: true, onSelect: () => void issue(s) });
            if (s.kind === 'statement') actions.push({ id: 'recompute', label: t('tb.recompute'), onSelect: () => act.mutate({ kind: 'recompute', id: s.id }) });
            actions.push({ id: 'delete', label: t('tb.delete_draft'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
                if (await confirmAction({ title: t('tb.confirm_delete_draft'), destructive: true })) act.mutate({ kind: 'delete', id: s.id });
            })() });
        }
        if (isAdmin && s.status === 'issued' && s.kind === 'statement') {
            actions.push({ id: 'correct', label: t('tb.correct'), onSelect: () => void (async () => {
                if (await confirmAction({ title: t('tb.confirm_correct', { number: s.number }), description: t('tb.correct_hint'), confirmLabel: t('tb.correct_go') })) act.mutate({ kind: 'correct', id: s.id });
            })() });
        }
        return actions;
    };
    if (!selectedOrgId) return <PickOrg title={t('tb.title')} />;
    const rows = list.data ?? [];
    // Under a filter the statement that a note corrects may not be in the list.
    const numberOf = (id: number) => [...rows, ...qc.getQueryData<Statement[]>(['tb-statements', selectedOrgId, site, 'all']) ?? []].find((r) => r.id === id)?.number;
    const ready = !!site && !!from && !!to;
    return (
        <div className="space-y-6">
            <PageHeader title={t('tb.title')} description={t('tb.hint')}
                actions={<Button variant="outline" asChild><Link to="/tenant-billing/setup">{t('tb.setup_title')}</Link></Button>} />

            <Section title={<span className="inline-flex items-center gap-1">{t('tb.period_title')}<InfoTip label={t('tb.not_einvoice_label')}>{t('tb.not_einvoice')}</InfoTip></span>}>
                <Card className="divide-y">
                    <div className="flex flex-wrap items-end gap-x-4 gap-y-3 p-4 max-sm:px-3">
                        <Field label={t('tb.site')} className="max-sm:w-full"><SiteSelect value={site} onChange={setSite} className="w-full sm:w-52" /></Field>
                        <Field label={t('tb.cycle')} className="max-sm:w-full">
                            <Select value={cycle} onValueChange={(v) => pickCycle(v as Cycle)}>
                                <SelectTrigger className="w-full sm:w-40" aria-label={t('tb.cycle')}><SelectValue /></SelectTrigger>
                                <SelectContent>{CYCLES.map((c) => <SelectItem key={c} value={c}>{t(`tb.cycle_${c}`)}</SelectItem>)}</SelectContent>
                            </Select>
                        </Field>
                        <div className="grid grid-cols-2 gap-x-4 gap-y-3 max-sm:w-full max-sm:gap-x-2">
                            <Field label={t('tb.from')} htmlFor="tb-from"><Input id="tb-from" type="date" className="min-w-0 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0 sm:w-40" value={from} onChange={(e) => {
                                setFrom(e.target.value);
                                if (cycle !== 'custom' && e.target.value) setTo(periodOf(cycle, e.target.value).to);
                            }} /></Field>
                            <Field label={t('tb.to')} htmlFor="tb-to"><Input id="tb-to" type="date" className="min-w-0 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0 sm:w-40" value={to} onChange={(e) => setTo(e.target.value)} /></Field>
                        </div>
                        <div className="flex flex-wrap gap-2 max-sm:grid max-sm:w-full max-sm:grid-cols-2 xl:ml-auto">
                            <Button variant="outline" onClick={() => void csv()}><Download size={16} aria-hidden />{t('tb.csv')}</Button>
                            <Button variant="outline" disabled={!ready || doPreview.isPending} onClick={() => doPreview.mutate()}>{t('tb.preview')}</Button>
                            {isAdmin && <Button className="max-sm:order-first max-sm:col-span-2" disabled={!ready || generate.isPending} onClick={() => generate.mutate()}>{t('tb.generate')}</Button>}
                        </div>
                        {!site && <p className="basis-full text-sm text-muted-foreground">{t('tb.need_site')}</p>}
                    </div>
                    {preview && (
                        <div className="max-sm:p-3">
                            <div className="flex items-center justify-between gap-4 px-4 py-2.5 max-sm:px-1">
                                <h3 className="text-sm font-semibold">{t('tb.preview_title')}</h3>
                                <Button size="sm" variant="ghost" onClick={() => setPreviewed(null)}>{t('common.close')}</Button>
                            </div>
                            {preview.length === 0 ? <p className="px-4 pb-4 text-sm text-muted-foreground max-sm:px-1">{t('tb.no_tenants_period')}</p> : (
                                <Table>
                                    <TableHeader className="border-t"><TableRow>
                                        <TableHead>{t('tb.tenant')}</TableHead><TableHead className="text-right">{t('tb.net')}</TableHead><TableHead className="text-right">{t('tb.total')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {preview.map((s) => (
                                            <TableRow key={s.tenant_id}>
                                                <TableCell><span className="flex flex-wrap items-center gap-2"><span className="font-medium">{s.tenant_name}</span>{s.estimated && <StatusBadge tone="warning" dot={false}>{t('tb.estimated')}</StatusBadge>}</span></TableCell>
                                                <TableCell className="text-right">{money(s.totals.net, s.currency, lang)}</TableCell>
                                                <TableCell className="text-right font-medium">{money(s.totals.total, s.currency, lang)}</TableCell>
                                                <TableCell className="text-right"><Button size="sm" variant="ghost" onClick={() => setViewing(s)}>{t('tb.details')}</Button></TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            )}
                        </div>
                    )}
                </Card>
            </Section>

            <Section title={t('tb.statements')} actions={(
                <Segmented value={status} onValueChange={setStatus} label={t('tb.status')} options={[
                    { value: 'all', label: t('tb.all') }, { value: 'draft', label: t('tb.drafts') }, { value: 'issued', label: t('tb.issued') },
                ]} />
            )}>
                <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                    {rows.length === 0 ? <Card><EmptyState icon={FileText} title={t('tb.no_statements')} description={t(status === 'all' ? 'tb.no_statements_hint' : 'tb.no_statements_filter')} /></Card> : (
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('tb.tenant')}</TableHead><TableHead>{t('tb.document')}</TableHead><TableHead>{t('tb.period')}</TableHead><TableHead>{t('tb.status')}</TableHead>
                                    <TableHead className="text-right">{t('tb.total')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow></TableHeader>
                                <TableBody>
                                    {rows.map((s) => (
                                        <TableRow key={s.id} className="cursor-pointer" onClick={() => setViewing(s)}>
                                            <TableCell>
                                                <span className="flex flex-wrap items-center gap-2">
                                                    <button type="button" className="text-left font-medium hover:underline">{s.tenant_name}</button>
                                                    {s.estimated && <StatusBadge tone="warning" dot={false}>{t('tb.estimated')}</StatusBadge>}
                                                </span>
                                            </TableCell>
                                            <TableCell>
                                                <div>
                                                    {t(`tb.kind_${s.kind}`)} {s.number}
                                                    {s.ref_id && numberOf(s.ref_id) ? <span className="block text-xs text-muted-foreground">{t('tb.corrects', { ref: numberOf(s.ref_id) })}</span> : null}
                                                </div>
                                            </TableCell>
                                            <TableCell>{periodText(s)}</TableCell>
                                            <TableCell><StatusBadge tone={statementTone({ status: s.status, kind: 'statement', estimated: false })}>{t(`tb.status_${s.status}`)}</StatusBadge></TableCell>
                                            <TableCell className="whitespace-nowrap text-right font-medium">{money(s.totals.total, s.currency, lang)}</TableCell>
                                            <TableCell className="text-right"><RowActions label={s.tenant_name} actions={rowActions(s)} /></TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
            </Section>

            {viewing && (
                <Dialog open onOpenChange={(o) => !o && setViewing(null)}>
                    <DialogContent className="max-w-4xl">
                        <DialogHeader>
                            <DialogTitle>{t(`tb.kind_${viewing.kind}`)} {viewing.number}</DialogTitle>
                            <DialogDescription>{!viewing.id ? t('tb.preview_hint') : viewing.status === 'issued' ? t('tb.frozen') : t('tb.draft_hint')}</DialogDescription>
                        </DialogHeader>
                        <StatementView st={viewing} />
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setViewing(null)}>{t('common.close')}</Button>
                            {!!viewing.id && <Button variant="outline" onClick={() => void pdf(viewing)}><Download size={16} aria-hidden />{t('tb.pdf')}</Button>}
                            {!!viewing.id && isAdmin && viewing.status === 'draft' && <Button onClick={() => void issue(viewing)}>{t('tb.issue')}</Button>}
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </div>
    );
}
