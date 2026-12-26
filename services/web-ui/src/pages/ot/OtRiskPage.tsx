import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Flame, Plus, X } from '@/components/icons';
import { otApi } from '@/api/otAssets';
import { riskApi, type Risk } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { MatrixLegend, RiskMatrix, RiskScore, type PickedCell } from '@/components/ot/risk/RiskMatrix';
import { ReviewsTab } from '@/components/ot/risk/ReviewsTab';
import { ZoneLevels } from '@/components/ot/risk/ZoneLevels';
import { RiskDialog } from '@/components/ot/RiskDialog';
import { usePagination } from '@/hooks/useDataTable';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import { cn } from '@/lib/utils';

/** What the register waits for: a colour only where a person has to decide. */
function RiskState({ r }: { r: Risk }) {
    const { t } = useTranslation();
    if (r.acceptance_valid) return <span>{t('otrisk.st.accepted')}</span>;
    if (r.status === 'accepted') return <StatusBadge tone="warning">{t('otrisk.st.lapsed')}</StatusBadge>;
    if (r.needs_decision) return <StatusBadge tone="warning">{t('otrisk.st.decide')}</StatusBadge>;
    return <span className="text-muted-foreground">{t('otrisk.st.assessed')}</span>;
}

const inCell = (r: Risk, c: PickedCell) => (c.view === 'inherent' ? r.likelihood === c.likelihood && r.result.impact === c.impact
    : r.result.residual_likelihood === c.likelihood && r.result.residual_impact === c.impact);

/**
 * Sicurezza OT › Analisi del rischio (IEC 62443-3-2): the matrix of the
 * zones' and conduits' risks before and after the countermeasures, whose
 * cells filter the register under it; the SL-T each zone's risks call for;
 * the reviews.
 */
export default function OtRiskPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const [editing, setEditing] = useState<Risk | 'new' | null>(null);
    const [q, setQ] = useState('');
    const [cell, setCell] = useState<PickedCell | null>(null);
    const [undecided, setUndecided] = useState(false);
    const [view, setView] = useState<PickedCell['view']>('residual');
    const list = useQuery({ queryKey: ['otrisk', 'list', org], queryFn: () => riskApi.list(org as number), enabled: !!org });
    const scales = useQuery({ queryKey: ['otrisk', 'scales', org], queryFn: () => riskApi.settings(org as number), enabled: !!org });
    const threats = useQuery({ queryKey: ['otrisk', 'threats', org], queryFn: () => riskApi.threats(org as number), enabled: !!org });
    const heat = useQuery({ queryKey: ['otrisk', 'heat', org], queryFn: () => riskApi.heatmap(org as number), enabled: !!org });
    const conduits = useQuery({ queryKey: ['ota', 'conduits', org], queryFn: () => otApi.conduits(org as number), enabled: !!org });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['otrisk'] });
    const all = useMemo(() => list.data?.risks ?? [], [list.data]);
    const rows = useMemo(() => all.filter((r) => (!cell || inCell(r, cell)) && (!undecided || r.needs_decision)
        && (!q || `${r.number} ${r.title} ${r.zone_name} ${r.conduit_name}`.toLowerCase().includes(q.toLowerCase()))), [all, cell, undecided, q]);
    const page = usePagination(rows, 25);
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const sum = list.data?.summary;
    const sc = scales.data;
    const filtered = !!q || !!cell || undecided;
    const clear = () => { setQ(''); setCell(null); setUndecided(false); };
    const getReport = async (format: 'pdf' | 'xlsx', l: string) => {
        try { download(await riskApi.report(org, l, format), `ot-risk-${l}.${format}`); } catch (e) { showApiError(e, t('otrisk.report_failed')); }
    };
    // A conduit often has no name of its own: the two zones it joins say which it is.
    const where = (r: Risk) => {
        if (!r.conduit_id) return r.zone_name;
        const c = (conduits.data ?? []).find((x) => x.id === r.conduit_id);
        return t('otrisk.conduit_of', { name: r.conduit_name || (c ? t('otrisk.between', { a: c.zone_a_name, b: c.zone_b_name }) : `#${r.conduit_id}`) });
    };
    // Without the scales there is no form to fill: say so instead of a button that does nothing.
    const error = (list.data ? undefined : list.error) ?? (sc ? undefined : scales.error);
    return (
        <div className="space-y-6">
            <PageHeader title={t('otrisk.title')} description={t('otrisk.help')} secondaryActions={<>
                <OrgPicker />
                <DropdownMenu>
                    <DropdownMenuTrigger asChild><Button variant="outline"><Download className="size-4" aria-hidden />{t('otrisk.report')}</Button></DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem onSelect={() => void getReport('pdf', lang)}>PDF</DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => void getReport('pdf', lang === 'it' ? 'en' : 'it')}>{t('otrisk.report_other')}</DropdownMenuItem>
                        <DropdownMenuItem onSelect={() => void getReport('xlsx', lang)}>Excel</DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            </>} actions={writer && <Button disabled={!sc} onClick={() => setEditing('new')}><Plus className="size-4" aria-hidden />{t('otrisk.new')}</Button>} />
            <QueryState isLoading={list.isLoading || scales.isLoading} error={error} onRetry={() => { void list.refetch(); void scales.refetch(); }}>
                {all.length > 0 && (
                    <KpiGrid className="md:grid-cols-5 xl:grid-cols-5 max-md:*:last:col-span-2">
                        <KpiTile label={t('otrisk.kpi.decision')} value={sum?.needs_decision ?? '–'} tone={sum?.needs_decision ? 'warning' : undefined} help={t('otrisk.kpi.decision_help')} />
                        <KpiTile label={t('otrisk.kpi.above')} value={sum?.above_tolerable ?? '–'} help={t('otrisk.kpi.above_help', { n: sc?.tolerable ?? '' })} />
                        <KpiTile label={t('otrisk.kpi.high')} value={sum ? (sum.inherent_bands.high ?? 0) + (sum.inherent_bands.critical ?? 0) : '–'} help={t('otrisk.kpi.high_help')} />
                        <KpiTile label={t('otrisk.kpi.accepted')} value={sum?.accepted ?? '–'} />
                        <KpiTile label={t('otrisk.kpi.risks')} value={sum?.risks ?? '–'} />
                    </KpiGrid>
                )}
                <Tabs defaultValue="register">
                    <TabsList>
                        <TabsTrigger value="register">{t('otrisk.tab.register')}</TabsTrigger>
                        <TabsTrigger value="levels">{t('otrisk.tab.levels')}</TabsTrigger>
                        <TabsTrigger value="trend">{t('otrisk.tab.trend')}</TabsTrigger>
                    </TabsList>
                    <TabsContent value="register" className="space-y-4">
                        {all.length === 0 ? (
                            <div className="rounded-lg border bg-card"><EmptyState icon={Flame} title={t('otrisk.empty')} description={t('otrisk.empty_help')}
                                action={writer ? <Button variant="outline" onClick={() => setEditing('new')}>{t('otrisk.new')}</Button> : undefined} /></div>
                        ) : (
                            <>
                                {sc && (
                                    <section aria-label={t('otrisk.matrix')} className="space-y-4 rounded-lg border bg-card p-4">
                                        <Segmented className="md:hidden" value={view} onValueChange={setView} label={t('otrisk.matrix')} options={[
                                            { value: 'residual', label: t('otrisk.after') }, { value: 'inherent', label: t('otrisk.before') }]} />
                                        <QueryState isLoading={heat.isLoading} error={heat.data ? undefined : heat.error} onRetry={() => void heat.refetch()}>
                                            {heat.data && <div className="grid grid-cols-[minmax(0,1fr)] gap-x-10 gap-y-6 md:grid-cols-2">
                                                <RiskMatrix view="inherent" cells={heat.data.inherent} scales={sc} title={t('otrisk.inherent_title')} picked={cell} onPick={setCell} className={cn(view !== 'inherent' && 'max-md:hidden')} />
                                                <RiskMatrix view="residual" cells={heat.data.residual} scales={sc} title={t('otrisk.residual_title')} picked={cell} onPick={setCell} className={cn(view !== 'residual' && 'max-md:hidden')} />
                                            </div>}
                                        </QueryState>
                                        <MatrixLegend scales={sc} className="border-t pt-3" />
                                    </section>
                                )}
                                <Toolbar>
                                    <SearchInput value={q} onValueChange={setQ} placeholder={t('otrisk.search')} />
                                    <FilterChip pressed={undecided} onPressedChange={setUndecided} count={all.filter((r) => r.needs_decision).length}>{t('otrisk.st.decide')}</FilterChip>
                                    {cell && <Button variant="outline" onClick={() => setCell(null)} aria-label={t('otrisk.clear_cell')} title={t('otrisk.clear_cell')}>
                                        {t(cell.view === 'inherent' ? 'otrisk.in_cell_before' : 'otrisk.in_cell_after', { l: cell.likelihood, i: cell.impact })}<X className="size-4" aria-hidden /></Button>}
                                </Toolbar>
                                {rows.length === 0 ? (
                                    <div className="rounded-lg border bg-card"><EmptyState icon={Flame} title={t('empty.no_match')}
                                        action={filtered ? <Button variant="outline" onClick={clear}>{t('tagsPage.clear_filters')}</Button> : undefined} /></div>
                                ) : (
                                    <>
                                        <ul className="divide-y rounded-lg border bg-card sm:hidden">{page.visible.map((r) => (
                                            <li key={r.id}>
                                                <button type="button" className="block w-full px-4 py-3 text-left" onClick={() => setEditing(r)}>
                                                    <span className="block font-medium">{r.title}</span>
                                                    <span className="block text-xs text-muted-foreground">{r.number}, {where(r)}</span>
                                                    <span className="mt-1.5 flex items-center justify-between gap-3 text-sm">
                                                        {sc && <span className="inline-flex items-center gap-2"><span className="text-muted-foreground">{t('otrisk.residual_short')}</span><RiskScore score={r.result.residual} scales={sc} /></span>}
                                                        <RiskState r={r} />
                                                    </span>
                                                </button>
                                            </li>
                                        ))}</ul>
                                        <div className="overflow-hidden rounded-lg border bg-card max-sm:hidden"><Table>
                                            <TableHeader><TableRow>
                                                <TableHead>{t('otrisk.number')}</TableHead><TableHead>{t('otrisk.risk')}</TableHead>
                                                <TableHead>{t('otrisk.inherent')}</TableHead><TableHead>{t('otrisk.residual')}</TableHead>
                                                <TableHead>{t('otrisk.treatment')}</TableHead><TableHead>{t('otrisk.owner')}</TableHead><TableHead>{t('otrisk.state')}</TableHead>
                                            </TableRow></TableHeader>
                                            <TableBody>{page.visible.map((r) => (
                                                <TableRow key={r.id} className="cursor-pointer" onClick={() => setEditing(r)}>
                                                    <TableCell className="whitespace-nowrap text-muted-foreground">{r.number}</TableCell>
                                                    <TableCell><div>
                                                        <button type="button" className="text-left font-medium hover:underline">{r.title}</button>
                                                        <span className="block text-xs text-muted-foreground">{where(r)}</span>
                                                    </div></TableCell>
                                                    <TableCell>{sc && <RiskScore score={r.result.inherent} scales={sc} />}</TableCell>
                                                    <TableCell>{sc && <RiskScore score={r.result.residual} scales={sc} />}</TableCell>
                                                    <TableCell><div>{r.treatment ? t(`otrisk.tr.${r.treatment}`) : <span className="text-muted-foreground">–</span>}
                                                        {r.actions.length > 0 && <span className="block text-xs text-muted-foreground">{t('otrisk.n_actions', { count: r.actions.length })}</span>}</div></TableCell>
                                                    <TableCell>{r.owner_name || <span className="text-muted-foreground">–</span>}</TableCell>
                                                    <TableCell><RiskState r={r} /></TableCell>
                                                </TableRow>
                                            ))}</TableBody>
                                        </Table></div>
                                        <DataTablePagination {...page} />
                                    </>
                                )}
                            </>
                        )}
                    </TabsContent>
                    <TabsContent value="levels"><ZoneLevels org={org} writer={writer} lang={lang} /></TabsContent>
                    <TabsContent value="trend"><ReviewsTab org={org} writer={writer} /></TabsContent>
                </Tabs>
            </QueryState>
            {editing && sc && (
                <RiskDialog org={org} risk={editing === 'new' ? null : editing} scales={sc} threats={threats.data ?? []} writer={writer}
                    onClose={() => setEditing(null)} onSaved={(r) => { refresh(); setEditing(r); }} />
            )}
        </div>
    );
}
