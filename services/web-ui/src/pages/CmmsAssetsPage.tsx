import { useMemo, useState, type ReactNode } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { cmmsApi, type CmmsAsset, type CmmsPlan, type Reliability } from '@/api/buildings';
import { AssetCreateDialog, PlanCreateDialog } from '@/components/buildings/WorkOrderAssetDialogs';
import { When } from '@/components/buildings/WorkOrderParts';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { useCustomList } from '@/components/custom-fields/useCustomList';
import { CalendarCheck, ChevronRight, Plus, Wrench } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ColumnVisibilityMenu, DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { InfoTip } from '@/components/verticals/kit';
import { useColumnVisibility, usePagination } from '@/hooks/useDataTable';
import { apiError, lastDays, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The asset registry (linked to the machines, the HVAC units and the
// gates) with its reliability, MTBF and MTTR over the last 90 days; and, in
// the other tab, the maintenance plans with where each stands.

const Dash = () => <span className="text-muted-foreground">–</span>;
/** A figure with its unit, lighter; a dash when there is none. */
const Figure = ({ v, unit }: { v: string; unit: string }) => (v === '–' ? <Dash /> : <>{v} <span className="text-muted-foreground">{unit}</span></>);

const CodeAndPlace = ({ a }: { a: CmmsAsset }) => (
    <span className="block text-xs text-muted-foreground"><span className="font-mono">{a.code}</span>{a.location && <span className="ml-2">{a.location}</span>}</span>
);

export default function CmmsAssetsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [params, setParams] = useSearchParams();
    const tab = params.get('tab') === 'plans' ? 'plans' : 'assets';
    const [creating, setCreating] = useState<'asset' | 'plan' | null>(null);
    const [opened, setOpened] = useState<number | null>(null);
    // The assets' own fields: columns, filters, the new asset's form, each asset's card.
    const custom = useCustomList('cmms_asset', !!selectedOrgId);
    const cf = useCustomForm('cmms_asset', { enabled: !!selectedOrgId && isAdmin });
    const assets = useQuery({ queryKey: ['cmms-assets', selectedOrgId, custom.query], queryFn: () => cmmsApi.assets(custom.query), enabled: !!selectedOrgId });
    const plans = useQuery({ queryKey: ['cmms-plans', selectedOrgId], queryFn: cmmsApi.plans, enabled: !!selectedOrgId });
    const p90 = lastDays(90);
    const kpis = useQuery({ queryKey: ['cmms-kpis-90', selectedOrgId], queryFn: () => cmmsApi.kpis(p90.from, p90.to), enabled: !!selectedOrgId });
    const [search, setSearch] = useState('');
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (assets.data ?? []).filter((a) => !q || [a.code, a.name, a.location].some((v) => v?.toLowerCase().includes(q)));
    }, [assets.data, search]);
    const page = usePagination(rows, 25);
    const cols = useColumnVisibility('cmms-assets', [
        { id: 'criticality', label: t('bld.cmms.criticality') },
        { id: 'run_hours', label: t('bld.cmms.run_hours') },
        { id: 'open', label: t('bld.cmms.open_wos') },
        { id: 'failures', label: t('bld.cmms.failures') },
        { id: 'mtbf', label: 'MTBF' },
        { id: 'mttr', label: 'MTTR' },
        ...custom.columns,
    ]);
    const vis = cols.isVisible;
    const customShown = custom.defs.filter((d) => vis(`cf.${d.key}`));
    const addAsset = useMutation({
        mutationFn: cmmsApi.saveAsset,
        onSuccess: () => {
            cf.reset();
            qc.invalidateQueries({ queryKey: ['cmms-assets'] });
            setCreating(null);
            toast.success(t('vx.cmms.asset_added'));
        },
        onError: (e) => { if (!cf.serverErrors(e)) toast.error(apiError(e)); },
    });
    const addPlan = useMutation({
        mutationFn: cmmsApi.savePlan,
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['cmms-plans'] });
            setCreating(null);
            toast.success(t('vx.cmms.plan_added'));
        },
        onError: (e) => toast.error(apiError(e)),
    });
    const header = {
        title: t('bld.cmms.assets_title'),
        description: t('vx.cmms.assets_help'),
        breadcrumbs: [{ label: t('bld.cmms.title'), to: '/cmms' }, { label: t('bld.cmms.assets') }],
    };
    if (!selectedOrgId) {
        return (
            <div className="space-y-4">
                <PageHeader {...header} />
                <p className="text-sm text-muted-foreground">{t('bld.pick_org')}</p>
            </div>
        );
    }
    const lang = i18n.language;
    const rel = new Map((kpis.data?.reliability ?? []).map((r) => [r.asset_id, r]));
    const openAsset = (assets.data ?? []).find((a) => a.id === opened);
    const newOne = tab === 'assets'
        ? <Button onClick={() => setCreating('asset')}><Plus className="size-4" aria-hidden />{t('vx.cmms.add_asset')}</Button>
        : <Button onClick={() => setCreating('plan')} disabled={!assets.data?.length}><Plus className="size-4" aria-hidden />{t('vx.cmms.new_plan')}</Button>;
    return (
        <div className="space-y-4">
            <PageHeader {...header} actions={isAdmin && newOne} />
            <Tabs value={tab} onValueChange={(v) => setParams((p) => { if (v === 'plans') p.set('tab', v); else p.delete('tab'); return p; }, { replace: true })}>
                <TabsList>
                    <TabsTrigger value="assets">{t('bld.cmms.assets')} <span className="font-normal text-muted-foreground">{assets.data?.length}</span></TabsTrigger>
                    <TabsTrigger value="plans">{t('bld.cmms.plans')} <span className="font-normal text-muted-foreground">{plans.data?.length}</span></TabsTrigger>
                </TabsList>

                <TabsContent value="assets" className="space-y-3">
                    <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.cmms.asset_search')}
                        filters={custom.defs.length > 0 && <CustomFilterMenu list={custom} />}
                        actions={<>
                            {custom.defs.length > 0 && <CustomCsvButtons entity="cmms_asset" query={custom.query} canImport={isAdmin} onImported={() => void assets.refetch()} />}
                            <div className="max-sm:hidden"><ColumnVisibilityMenu {...cols} /></div>
                        </>} />
                    <ActiveCustomFilters list={custom} />
                    <QueryState isLoading={assets.isLoading} error={assets.data ? null : assets.error} onRetry={() => void assets.refetch()} errorTitle={t('vx.cmms.assets_failed')}>
                        {rows.length === 0 ? (
                            <div className="rounded-lg border bg-card">
                                {search || custom.active
                                    ? <EmptyState icon={Wrench} title={t('vx.cmms.no_asset_match')} />
                                    : <EmptyState icon={Wrench} title={t('vx.cmms.no_assets')} description={t('vx.cmms.no_assets_hint')}
                                        action={isAdmin && <Button variant="outline" onClick={() => setCreating('asset')}>{t('vx.cmms.add_asset')}</Button>} />}
                            </div>
                        ) : (
                            <>
                                {/* On a phone a row says which asset it is; its figures are one touch away. */}
                                <ul className="divide-y overflow-hidden rounded-lg border bg-card sm:hidden">
                                    {page.visible.map((a) => (
                                        <li key={a.id}>
                                            <button type="button" onClick={() => setOpened(a.id)}
                                                className="flex min-h-14 w-full items-center gap-3 px-4 py-3 text-left active:bg-accent focus-visible:-outline-offset-2">
                                                <span className="min-w-0 flex-1">
                                                    <span className="block text-base font-medium leading-snug">{a.name}</span>
                                                    <CodeAndPlace a={a} />
                                                    {a.open_work_orders > 0 && <span className="block pt-0.5 text-sm">{t('vx.cmms.open_orders', { count: a.open_work_orders })}</span>}
                                                </span>
                                                <ChevronRight size={20} className="text-muted-foreground" aria-hidden />
                                            </button>
                                        </li>
                                    ))}
                                </ul>
                                <div className="overflow-x-auto rounded-lg border bg-card max-sm:hidden">
                                    <Table>
                                        <TableHeader>
                                            <TableRow>
                                                <TableHead>{t('bld.cmms.asset')}</TableHead>
                                                {vis('criticality') && <TableHead><span className="inline-flex items-center gap-1">{t('bld.cmms.criticality')}<InfoTip>{t('vx.cmms.criticality_help')}</InfoTip></span></TableHead>}
                                                {vis('run_hours') && <TableHead className="text-right">{t('bld.cmms.run_hours')}</TableHead>}
                                                {vis('open') && <TableHead className="text-right">{t('bld.cmms.open_wos')}</TableHead>}
                                                {vis('failures') && <TableHead className="text-right"><span className="inline-flex items-center gap-1">{t('bld.cmms.failures')}<InfoTip>{t('vx.cmms.last_90')}</InfoTip></span></TableHead>}
                                                {vis('mtbf') && <TableHead className="text-right"><span className="inline-flex items-center gap-1">MTBF<InfoTip>{t('vx.downtime.kpi.mtbf')}</InfoTip></span></TableHead>}
                                                {vis('mttr') && <TableHead className="text-right"><span className="inline-flex items-center gap-1">MTTR<InfoTip>{t('vx.downtime.kpi.mttr')}</InfoTip></span></TableHead>}
                                                {customShown.map((d) => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                            </TableRow>
                                        </TableHeader>
                                        <TableBody>
                                            {page.visible.map((a) => {
                                                const r = rel.get(a.id);
                                                return (
                                                    <TableRow key={a.id} className="cursor-pointer" onClick={() => setOpened(a.id)}>
                                                        <TableCell>
                                                            {/* No handler of its own: the click reaches the row. */}
                                                            <button type="button" className="block text-left font-medium hover:underline">{a.name}</button>
                                                            <CodeAndPlace a={a} />
                                                        </TableCell>
                                                        {vis('criticality') && <TableCell>{a.criticality} <span className="text-muted-foreground">{t('vx.cmms.criticality_of')}</span></TableCell>}
                                                        {vis('run_hours') && <TableCell className="text-right"><Figure v={num(a.run_hours, lang, 0)} unit="h" /></TableCell>}
                                                        {vis('open') && <TableCell className="text-right">{a.open_work_orders || <Dash />}</TableCell>}
                                                        {vis('failures') && <TableCell className="text-right">{r?.failures || <Dash />}</TableCell>}
                                                        {vis('mtbf') && <TableCell className="text-right"><Figure v={num(r?.mtbf_hours, lang, 0)} unit="h" /></TableCell>}
                                                        {vis('mttr') && <TableCell className="text-right"><Figure v={num(r?.mttr_hours, lang, 1)} unit="h" /></TableCell>}
                                                        {customShown.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={a.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                                    </TableRow>
                                                );
                                            })}
                                        </TableBody>
                                    </Table>
                                </div>
                                <DataTablePagination {...page} />
                            </>
                        )}
                    </QueryState>
                </TabsContent>

                <TabsContent value="plans" className="space-y-3">
                    <p className="text-sm text-muted-foreground">{t('vx.cmms.plans_help')}</p>
                    <QueryState isLoading={plans.isLoading} error={plans.data ? null : plans.error} onRetry={() => void plans.refetch()} errorTitle={t('vx.cmms.plans_failed')}>
                        {(plans.data ?? []).length === 0 ? (
                            <div className="rounded-lg border bg-card">
                                <EmptyState icon={CalendarCheck} title={t('vx.cmms.no_plans')} description={t('vx.cmms.no_plans_hint')}
                                    action={isAdmin && !!assets.data?.length && <Button variant="outline" onClick={() => setCreating('plan')}>{t('vx.cmms.new_plan')}</Button>} />
                            </div>
                        ) : <PlanTable plans={plans.data ?? []} />}
                    </QueryState>
                </TabsContent>
            </Tabs>

            {creating === 'asset' && <AssetCreateDialog cf={cf} saving={addAsset.isPending} onSave={(a) => addAsset.mutate(a)} onClose={() => { cf.reset(); setCreating(null); }} />}
            {creating === 'plan' && <PlanCreateDialog assets={assets.data ?? []} saving={addPlan.isPending} onSave={(p) => addPlan.mutate(p)} onClose={() => setCreating(null)} />}
            <Dialog open={!!openAsset} onOpenChange={(o) => { if (!o) setOpened(null); }}>
                <DialogContent className="max-w-2xl">
                    {openAsset && (
                        <AssetSheet a={openAsset} r={rel.get(openAsset.id)} plans={(plans.data ?? []).filter((p) => p.asset_id === openAsset.id)}>
                            {custom.defs.length > 0 && <CustomFieldsCard entity="cmms_asset" id={openAsset.id} plain onSaved={() => qc.invalidateQueries({ queryKey: ['cmms-assets'] })} />}
                        </AssetSheet>
                    )}
                </DialogContent>
            </Dialog>
        </div>
    );
}

/** How often: every 90 days, every 3.000 run hours. */
function useEvery() {
    const { t, i18n } = useTranslation();
    return (p: CmmsPlan) => (p.kind === 'calendar' ? t('vx.cmms.every_days', { count: p.interval_days ?? 0 })
        : t(p.kind === 'cycles' ? 'vx.cmms.every_cycles' : 'vx.cmms.every_hours', { n: num(p.interval_value, i18n.language, 0) }));
}

/** When it is next due: a date, or what is left on the counter. */
function NextTime({ p }: { p: CmmsPlan }) {
    const { t, i18n } = useTranslation();
    if (!p.enabled) return <Dash />;
    if (p.due) return <StatusBadge tone="warning">{t('bld.cmms.due')}</StatusBadge>;
    if (p.kind === 'calendar') return p.due_at ? <When at={p.due_at} day /> : <Dash />;
    if (p.remaining === undefined || p.remaining === null) return <Dash />;
    return <>{t(p.kind === 'cycles' ? 'vx.cmms.in_cycles' : 'vx.cmms.in_hours', { n: num(p.remaining, i18n.language, 0) })}</>;
}

function PlanTable({ plans }: { plans: CmmsPlan[] }) {
    const { t } = useTranslation();
    const every = useEvery();
    // The ones due first, then by date; the ones on a counter after, and last the ones switched off.
    const rank = (p: CmmsPlan) => (!p.enabled ? 3 : p.due ? 0 : p.due_at ? 1 : 2);
    const sorted = [...plans].sort((a, b) => rank(a) - rank(b) || (a.due_at ?? '').localeCompare(b.due_at ?? ''));
    const order = (p: CmmsPlan) => p.open_work_order && (
        <Button asChild size="sm" variant="outline"><Link to={`/cmms?wo=${p.open_work_order}`}>{t('vx.cmms.plan_order')}</Link></Button>
    );
    return (
        <>
            <ul className="divide-y overflow-hidden rounded-lg border bg-card sm:hidden">
                {sorted.map((p) => (
                    <li key={p.id} className="space-y-1 px-4 py-3">
                        <p className="text-base font-medium leading-snug">{p.title}</p>
                        <p className="text-sm text-muted-foreground">{p.asset}</p>
                        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-sm">
                            <span>{every(p)}</span>
                            {p.enabled ? <span className="text-muted-foreground"><NextTime p={p} /></span> : <StatusBadge tone="neutral">{t('vx.cmms.plan_off')}</StatusBadge>}
                            {order(p)}
                        </div>
                    </li>
                ))}
            </ul>
            <div className="overflow-x-auto rounded-lg border bg-card max-sm:hidden">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('vx.cmms.plan')}</TableHead>
                            <TableHead>{t('bld.cmms.asset')}</TableHead>
                            <TableHead>{t('vx.cmms.how_often')}</TableHead>
                            <TableHead>{t('bld.cmms.next')}</TableHead>
                            <TableHead>{t('bld.cmms.status_field')}</TableHead>
                            <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {sorted.map((p) => (
                            <TableRow key={p.id}>
                                <TableCell className="font-medium">{p.title}</TableCell>
                                <TableCell>{p.asset}</TableCell>
                                <TableCell>{every(p)}</TableCell>
                                <TableCell><NextTime p={p} /></TableCell>
                                <TableCell><StatusBadge tone={p.enabled ? 'good' : 'neutral'}>{t(p.enabled ? 'vx.cmms.plan_on' : 'vx.cmms.plan_off')}</StatusBadge></TableCell>
                                <TableCell className="text-right">{order(p)}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </>
    );
}

/** An asset in full: its plate, how it behaves, its plans and its own fields. */
function AssetSheet({ a, r, plans, children }: { a: CmmsAsset; r?: Reliability; plans: CmmsPlan[]; children: ReactNode }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const every = useEvery();
    return (
        <>
                <DialogHeader>
                    <span className="font-mono text-xs text-muted-foreground">{a.code}</span>
                    <DialogTitle>{a.name}</DialogTitle>
                </DialogHeader>
                <div className="space-y-5 border-t pt-2">
                    <div className="grid gap-x-8 sm:grid-cols-2">
                        <DetailList>
                            <DetailItem label={t('vx.cmms.asset_kind')}>{a.kind}</DetailItem>
                            <DetailItem label={t('vx.cmms.asset_location')}>{a.location}</DetailItem>
                            <DetailItem label={t('vx.cmms.asset_maker')}>{a.manufacturer}</DetailItem>
                            <DetailItem label={t('vx.cmms.asset_model')}>{a.model}</DetailItem>
                            <DetailItem label={t('vx.cmms.asset_serial')}>{a.serial}</DetailItem>
                            <DetailItem label={t('vx.cmms.asset_installed')}>{a.installed_on && <When at={a.installed_on} day />}</DetailItem>
                        </DetailList>
                        <DetailList className="content-start max-sm:border-t">
                            <DetailItem label={t('bld.cmms.criticality')}>{a.criticality} <span className="font-normal text-muted-foreground">{t('vx.cmms.criticality_of')}</span></DetailItem>
                            <DetailItem label={t('bld.cmms.run_hours')}><Figure v={num(a.run_hours, lang, 0)} unit="h" /></DetailItem>
                            <DetailItem label={t('bld.cmms.open_wos')}>{String(a.open_work_orders)}</DetailItem>
                            <DetailItem label={t('vx.cmms.failures_90')}>{String(r?.failures ?? 0)}</DetailItem>
                            <DetailItem label="MTBF"><Figure v={num(r?.mtbf_hours, lang, 0)} unit="h" /></DetailItem>
                            <DetailItem label="MTTR"><Figure v={num(r?.mttr_hours, lang, 1)} unit="h" /></DetailItem>
                        </DetailList>
                    </div>
                    {a.notes && <p className="whitespace-pre-wrap text-sm">{a.notes}</p>}
                    <section className="border-t pt-4">
                        <h3 className="text-sm font-semibold">{t('bld.cmms.plans')}</h3>
                        {plans.length === 0 ? <p className="pt-1 text-sm text-muted-foreground">{t('vx.cmms.no_plans')}</p> : (
                            <DetailList>
                                {plans.map((p) => (
                                    <DetailItem key={p.id} label={<span className="text-foreground">{p.title}</span>}>
                                        <NextTime p={p} /><span className="block font-normal text-muted-foreground">{every(p)}</span>
                                    </DetailItem>
                                ))}
                            </DetailList>
                        )}
                    </section>
                    {children}
                </div>
        </>
    );
}
