import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Calculator, Download, Eye, FileText, Lock, RefreshCw, Trash2, Undo2 } from '@/components/icons';

import { tenantBillingApi, type Cycle, type Statement } from '@/api/tenantBilling';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { saveBlob } from '@/lib/download';
import { money, periodOf, previousPeriod, statementTone } from '@/lib/tenantBilling';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Tenant statements (docs/modules/TENANT_BILLING.md): preview a period,
// store its drafts, issue them (numbered, frozen), correct an issued one
// with a credit or debit note, PDF per tenant and CSV for accounting.
// Allocation statements, not electronic invoices.

const today = () => new Date().toISOString().slice(0, 10);

function StatementView({ st }: { st: Statement }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const num = (v: number, d = 3) => v.toLocaleString(i18n.language, { maximumFractionDigits: d });
    return (
        <div className="space-y-3 text-sm">
            <div className="grid gap-1 sm:grid-cols-2 text-xs">
                <p><span className="text-muted-foreground">{t('tb.tenant')}:</span> {st.tenant.name}</p>
                <p><span className="text-muted-foreground">{t('tb.vat_number')}:</span> {st.tenant.vat_number || '—'} · {st.tenant.fiscal_code || '—'}</p>
                <p><span className="text-muted-foreground">{t('tb.period')}:</span> {st.period_from} – {st.period_to}</p>
                <p><span className="text-muted-foreground">{t('tb.status')}:</span> {t(`tb.status_${st.status}`)} {st.number}</p>
            </div>
            {st.meters.length > 0 && (
                <Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('tb.meter')}</TableHead><TableHead className="text-right">{t('tb.start_reading')}</TableHead>
                        <TableHead className="text-right">{t('tb.end_reading')}</TableHead><TableHead className="text-right">{t('tb.consumption')}</TableHead>
                        <TableHead>{t('tb.method')}</TableHead>
                    </TableRow></TableHeader>
                    <TableBody>
                        {st.meters.map((m) => (
                            <TableRow key={m.meter_id}>
                                <TableCell className="text-xs">{m.name}</TableCell>
                                <TableCell className="text-right text-xs tabular-nums" title={m.start?.at}>{m.start ? num(m.start.value) : '—'}</TableCell>
                                <TableCell className="text-right text-xs tabular-nums" title={m.end?.at}>{m.end ? num(m.end.value) : '—'}</TableCell>
                                <TableCell className="text-right text-xs tabular-nums">{num(m.quantity)} {m.unit}</TableCell>
                                <TableCell className="text-xs">
                                    {m.estimated ? <StatusBadge tone="warning" dot={false}>{t(`tb.cons_${m.method}`)}</StatusBadge> : t(`tb.cons_${m.method}`)}
                                    {(m.replacements?.length ?? 0) > 0 && ` · ${t('tb.replacements', { n: m.replacements?.length })}`}
                                    {(m.rollovers ?? 0) > 0 && ` · ${t('tb.rollover')}`}
                                    {m.note && <span className="block text-muted-foreground">{m.note}</span>}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            )}
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('tb.item')}</TableHead><TableHead>{t('tb.band')}</TableHead><TableHead className="text-right">{t('tb.quantity')}</TableHead>
                    <TableHead className="text-right">{t('tb.price')}</TableHead><TableHead className="text-right">{t('tb.amount')}</TableHead><TableHead className="text-right">{t('tb.vat')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {st.lines.map((l, i) => (
                        <TableRow key={i}>
                            <TableCell className="text-xs">{l.text || `${t(`tb.utility.${l.utility}`)} — ${l.rule}`}
                                {l.method && <span className="block text-muted-foreground">{t(`tb.method_${l.method}`)} {l.share_pct?.toLocaleString(i18n.language, { maximumFractionDigits: 2 })} %</span>}
                                {l.estimated && <StatusBadge tone="warning" dot={false}>{t('tb.estimated')}</StatusBadge>}</TableCell>
                            <TableCell className="text-xs">{l.band === 'flat' ? t('tb.flat') : l.band}</TableCell>
                            <TableCell className="text-right text-xs tabular-nums">{num(l.quantity)} {l.unit}</TableCell>
                            <TableCell className="text-right text-xs tabular-nums">{num(l.price, 5)}</TableCell>
                            <TableCell className="text-right text-xs tabular-nums">{money(l.amount, st.currency, lang)}</TableCell>
                            <TableCell className="text-right text-xs tabular-nums">{l.vat_pct} %</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            <div className="flex flex-wrap justify-end gap-4 text-sm">
                <span>{t('tb.net')}: <b>{money(st.totals.net, st.currency, lang)}</b></span>
                <span>{t('tb.vat')}: <b>{money(st.totals.vat, st.currency, lang)}</b></span>
                <span>{t('tb.total')}: <b>{money(st.totals.total, st.currency, lang)}</b></span>
            </div>
            {st.warnings.length > 0 && (
                <ul className="list-disc pl-5 text-xs text-status-warning">{st.warnings.map((w, i) => <li key={i}>{w}</li>)}</ul>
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
    const [preview, setPreview] = useState<Statement[] | null>(null);
    const [viewing, setViewing] = useState<Statement | null>(null);
    const list = useQuery({ queryKey: ['tb-statements', selectedOrgId, site, status], enabled: !!selectedOrgId,
        queryFn: () => tenantBillingApi.statements({ site_id: site || undefined, status: status === 'all' ? undefined : status }) });
    const refresh = () => qc.invalidateQueries({ queryKey: ['tb-statements'] });
    const period = { site_id: site, from, to, lang };
    const doPreview = useMutation({ mutationFn: () => tenantBillingApi.preview(period), onSuccess: setPreview, onError: (e) => showApiError(e) });
    const generate = useMutation({
        mutationFn: () => tenantBillingApi.generate(period),
        onSuccess: (r) => {
            refresh();
            setPreview(null);
            showApiSuccess(t('tb.generated', { n: r.statements.length }) + (r.skipped_issued.length ? ` ${t('tb.skipped', { names: r.skipped_issued.join(', ') })}` : ''));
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
        onSuccess: () => { refresh(); showApiSuccess(t('tb.done')); },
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
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('tb.pick_org')}</p>;
    const rows = list.data ?? [];
    return (
        <div className="space-y-4">
            <PageHeader title={t('tb.title')} icon={FileText} description={t('tb.hint')}
                actions={<Button variant="outline" className="gap-1" onClick={() => void csv()}><Download size={16} />{t('tb.csv')}</Button>} />
            <p className="text-xs text-muted-foreground">{t('tb.not_einvoice')}</p>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('tb.period_title')}</CardTitle></CardHeader>
                <CardContent className="flex flex-wrap items-end gap-3">
                    <div className="grid gap-1"><Label>{t('tb.site')}</Label><SiteSelect value={site} onChange={setSite} /></div>
                    <div className="grid gap-1"><Label>{t('tb.cycle')}</Label>
                        <Select value={cycle} onValueChange={(v) => pickCycle(v as Cycle)}>
                            <SelectTrigger className="w-40"><SelectValue /></SelectTrigger>
                            <SelectContent>{(['monthly', 'bimonthly', 'quarterly', 'custom'] as Cycle[]).map((c) => <SelectItem key={c} value={c}>{t(`tb.cycle_${c}`)}</SelectItem>)}</SelectContent>
                        </Select></div>
                    <div className="grid gap-1"><Label htmlFor="tb-from">{t('tb.from')}</Label><Input id="tb-from" type="date" className="w-40" value={from} onChange={(e) => {
                        setFrom(e.target.value);
                        if (cycle !== 'custom' && e.target.value) setTo(periodOf(cycle, e.target.value).to);
                    }} /></div>
                    <div className="grid gap-1"><Label htmlFor="tb-to">{t('tb.to')}</Label><Input id="tb-to" type="date" className="w-40" value={to} onChange={(e) => setTo(e.target.value)} /></div>
                    <Button variant="outline" className="gap-1" disabled={!site || !from || !to || doPreview.isPending} onClick={() => doPreview.mutate()}><Eye size={16} />{t('tb.preview')}</Button>
                    {isAdmin && <Button className="gap-1" disabled={!site || !from || !to || generate.isPending} onClick={() => generate.mutate()}><Calculator size={16} />{t('tb.generate')}</Button>}
                </CardContent>
            </Card>
            {preview && (
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('tb.preview_title', { n: preview.length })}</CardTitle></CardHeader>
                    <CardContent>
                        {preview.length === 0 ? <p className="text-sm text-muted-foreground">{t('tb.no_tenants_period')}</p> : (
                            <Table><TableBody>
                                {preview.map((s) => (
                                    <TableRow key={s.tenant_id}>
                                        <TableCell className="text-sm">{s.tenant_name} {s.estimated && <StatusBadge tone="warning" dot={false}>{t('tb.estimated')}</StatusBadge>}</TableCell>
                                        <TableCell className="text-right tabular-nums">{money(s.totals.total, s.currency, lang)}</TableCell>
                                        <TableCell className="text-right"><Button size="sm" variant="ghost" onClick={() => setViewing(s)}>{t('tb.details')}</Button></TableCell>
                                    </TableRow>
                                ))}
                            </TableBody></Table>
                        )}
                    </CardContent>
                </Card>
            )}
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base flex items-center gap-2">{t('tb.statements')}
                    <Select value={status} onValueChange={(v) => setStatus(v as typeof status)}>
                        <SelectTrigger className="w-36 ml-auto"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('tb.all')}</SelectItem>
                            <SelectItem value="draft">{t('tb.status_draft')}</SelectItem>
                            <SelectItem value="issued">{t('tb.status_issued')}</SelectItem>
                        </SelectContent>
                    </Select>
                </CardTitle></CardHeader>
                <CardContent>
                    <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                        {rows.length === 0 ? <EmptyState icon={FileText} title={t('tb.no_statements')} description={t('tb.no_statements_hint')} /> : (
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('tb.number')}</TableHead><TableHead>{t('tb.tenant')}</TableHead><TableHead>{t('tb.period')}</TableHead>
                                    <TableHead className="text-right">{t('tb.total')}</TableHead><TableHead />
                                </TableRow></TableHeader>
                                <TableBody>
                                    {rows.map((s) => (
                                        <TableRow key={s.id}>
                                            <TableCell className="text-xs">
                                                <StatusBadge tone={statementTone(s)}>{s.number || t(`tb.status_${s.status}`)}</StatusBadge>
                                                <span className="block text-muted-foreground mt-1">{t(`tb.kind_${s.kind}`)}{s.ref_id ? ` #${s.ref_id}` : ''}</span>
                                            </TableCell>
                                            <TableCell className="text-sm">{s.tenant_name} {s.estimated && <StatusBadge tone="warning" dot={false}>{t('tb.estimated')}</StatusBadge>}</TableCell>
                                            <TableCell className="text-xs">{s.period_from} – {s.period_to}</TableCell>
                                            <TableCell className="text-right tabular-nums">{money(s.totals.total, s.currency, lang)}</TableCell>
                                            <TableCell className="text-right whitespace-nowrap">
                                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('tb.details')} onClick={() => setViewing(s)}><Eye size={16} /></Button>
                                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('tb.pdf')} onClick={() => void pdf(s)}><Download size={16} /></Button>
                                                {isAdmin && s.status === 'draft' && <>
                                                    {s.kind === 'statement' && <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('tb.recompute')} onClick={() => act.mutate({ kind: 'recompute', id: s.id })}><RefreshCw size={16} /></Button>}
                                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('tb.issue')} onClick={async () => {
                                                        if (await confirmAction({ title: t('tb.confirm_issue', { name: s.tenant_name }), description: t('tb.issue_warning') })) act.mutate({ kind: 'issue', id: s.id });
                                                    }}><Lock size={16} /></Button>
                                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.delete')} onClick={async () => {
                                                        if (await confirmAction({ title: t('tb.confirm_delete_draft'), destructive: true })) act.mutate({ kind: 'delete', id: s.id });
                                                    }}><Trash2 size={16} /></Button>
                                                </>}
                                                {isAdmin && s.status === 'issued' && s.kind === 'statement' && (
                                                    <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('tb.correct')} title={t('tb.correct')} onClick={async () => {
                                                        if (await confirmAction({ title: t('tb.confirm_correct', { number: s.number }), description: t('tb.correct_hint') })) act.mutate({ kind: 'correct', id: s.id });
                                                    }}><Undo2 size={16} /></Button>
                                                )}
                                            </TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        )}
                    </QueryState>
                </CardContent>
            </Card>
            {viewing && (
                <Dialog open onOpenChange={(o) => !o && setViewing(null)}>
                    <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
                        <DialogHeader>
                            <DialogTitle>{t(`tb.kind_${viewing.kind}`)} {viewing.number}</DialogTitle>
                            <DialogDescription>{viewing.status === 'issued' ? t('tb.frozen') : t('tb.draft_hint')}</DialogDescription>
                        </DialogHeader>
                        <StatementView st={viewing} />
                    </DialogContent>
                </Dialog>
            )}
        </div>
    );
}
