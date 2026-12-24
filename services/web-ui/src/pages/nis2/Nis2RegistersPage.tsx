import { useCallback, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ClipboardCheck, Download, Settings2 } from '@/components/icons';
import { nis2RegistersApi, type Deadline, type DeadlineKind } from '@/api/nis2Registers';
import { OrgPicker } from '@/components/assessment/common';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import { DueBadge } from './common';
import { DocumentsTab } from './DocumentsTab';
import { DutiesTab } from './DutiesTab';
import { ServicesTab } from './ServicesTab';
import { SettingsDialog } from './SettingsDialog';
import { useDay, useLang, useText } from './shared';
import { SuppliersTab } from './SuppliersTab';
import { TrainingTab } from './TrainingTab';

const TABS = ['duties', 'documents', 'suppliers', 'training', 'services'] as const;
type TabKey = (typeof TABS)[number];
const TAB_OF: Record<DeadlineKind, TabKey> = { duty: 'duties', document: 'documents', supplier: 'suppliers', contract: 'suppliers', training: 'training' };

/**
 * Sicurezza OT › Registri NIS2: what ACN asks an entity to show. One tab per
 * register, in the address (?tab=), so that the assessment and the
 * reminders can point to one.
 */
export default function Nis2RegistersPage() {
    const { t } = useTranslation();
    const { org } = useAssessmentOrg();
    const lang = useLang();
    const [params, setParams] = useSearchParams();
    const [configuring, setConfiguring] = useState(false);
    const tab = TABS.find((x) => x === params.get('tab')) ?? 'duties';
    const open = params.get('open') ?? '';
    const go = useCallback((to: TabKey, item = '') => setParams(item ? { tab: to, open: item } : { tab: to }, { replace: true }), [setParams]);
    const setOpen = useCallback((id: string | number) => go(tab, String(id)), [go, tab]);
    const enabled = !!org;
    const me = useQuery({ queryKey: ['nis2reg', 'me', org], queryFn: () => nis2RegistersApi.me(org as number), enabled });
    const meta = useQuery({ queryKey: ['nis2reg', 'meta', org], queryFn: () => nis2RegistersApi.meta(org as number), enabled });
    const settings = useQuery({ queryKey: ['nis2reg', 'settings', org], queryFn: () => nis2RegistersApi.settings(org as number), enabled });
    const summary = useQuery({ queryKey: ['nis2reg', 'summary', org], queryFn: () => nis2RegistersApi.summary(org as number), enabled });
    const due = useQuery({ queryKey: ['nis2reg', 'deadlines', org], queryFn: () => nis2RegistersApi.deadlines(org as number, 60), enabled });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const manager = !!me.data?.manager;
    const s = summary.data;
    const st = settings.data;
    const getReport = async (format: 'pdf' | 'xlsx', l: string) => {
        try { download(await nis2RegistersApi.report(org, l, format), `nis2-registers-${l}.${format}`); } catch (e) { showApiError(e, t('nis2reg.report_failed')); }
    };
    const error = me.error ?? meta.error ?? settings.error;
    const props = meta.data && { org, manager, meta: meta.data, open, setOpen };
    return (
        <div className="space-y-4">
            <PageHeader title={t('nis2reg.title')} icon={ClipboardCheck} description={t('nis2reg.help')} secondaryActions={<>
                <OrgPicker />
                {st && meta.data && <Button variant="outline" size="sm" onClick={() => setConfiguring(true)}><Settings2 className="mr-1 size-4" aria-hidden />{t('nis2reg.set.title')}</Button>}
                <DropdownMenu>
                    <DropdownMenuTrigger asChild><Button variant="outline" size="sm"><Download className="mr-1 size-4" aria-hidden />{t('nis2reg.report')}</Button></DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem onClick={() => void getReport('pdf', lang)}>PDF</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void getReport('xlsx', lang)}>Excel</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void getReport('pdf', lang === 'it' ? 'en' : 'it')}>PDF ({lang === 'it' ? 'English' : 'italiano'})</DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            </>} />
            {st && !st.listed_on && st.entity_type !== 'not_in_scope' && (
                <div role="status" className="flex items-start gap-2 rounded-md border border-status-warning/40 bg-status-warning/10 p-3 text-sm">
                    <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden />
                    <span>{t('nis2reg.not_listed')} {manager && <button type="button" className="font-medium underline" onClick={() => setConfiguring(true)}>{t('nis2reg.set_listed')}</button>}</span>
                </div>
            )}
            <KpiGrid>
                <KpiTile label={t('nis2reg.kpi.overdue')} value={s?.overdue ?? '—'} tone={s?.overdue ? 'critical' : undefined} help={t('nis2reg.kpi.overdue_help')} />
                <KpiTile label={t('nis2reg.kpi.due_30')} value={s?.due_30 ?? '—'} tone={s?.due_30 ? 'warning' : undefined} />
                <KpiTile label={t('nis2reg.kpi.documents')} value={s ? `${s.approved_documents}/${s.expected_documents}` : '—'} help={t('nis2reg.kpi.documents_help')} />
                <KpiTile label={t('nis2reg.kpi.suppliers')} value={s?.relevant_suppliers ?? '—'} period={s?.suppliers_to_assess ? t('nis2reg.kpi.to_assess', { count: s.suppliers_to_assess }) : undefined} />
                <KpiTile label={t('nis2reg.kpi.trained')} value={s?.trained ?? '—'} period={s?.without_training ? t('nis2reg.kpi.without', { count: s.without_training }) : undefined} />
                <KpiTile label={t('nis2reg.kpi.services')} value={s?.services ?? '—'} />
            </KpiGrid>
            {(due.data ?? []).length > 0 && <DueList items={due.data ?? []} onOpen={(d) => go(TAB_OF[d.kind], d.item.slice(d.item.indexOf(':') + 1))} />}
            <QueryState isLoading={!error && (me.isLoading || meta.isLoading || settings.isLoading)} error={error} onRetry={() => { void me.refetch(); void meta.refetch(); void settings.refetch(); }}>
                {props && st && <Tabs value={tab} onValueChange={(v) => go(v as TabKey)}>
                    <TabsList className="max-w-full justify-start overflow-x-auto">
                        {TABS.map((k) => <TabsTrigger key={k} value={k}>{t(`nis2reg.tab.${k}`)}</TabsTrigger>)}
                    </TabsList>
                    <TabsContent value="duties"><DutiesTab key={org} {...props} /></TabsContent>
                    <TabsContent value="documents"><DocumentsTab key={org} {...props} /></TabsContent>
                    <TabsContent value="suppliers"><SuppliersTab key={org} {...props} /></TabsContent>
                    <TabsContent value="training"><TrainingTab key={org} {...props} /></TabsContent>
                    <TabsContent value="services"><ServicesTab key={org} {...props} settings={st} /></TabsContent>
                </Tabs>}
            </QueryState>
            {meta.data && <DisclaimerText text={meta.data.catalog.disclaimer} version={meta.data.catalog.version} updated={meta.data.catalog.updated} />}
            {configuring && st && meta.data && <SettingsDialog org={org} manager={manager} meta={meta.data} settings={st} onClose={() => setConfiguring(false)} />}
        </div>
    );
}

/** What falls due next, whatever the register: the first ones, the rest on request. */
function DueList({ items, onOpen }: { items: Deadline[]; onOpen: (d: Deadline) => void }) {
    const { t } = useTranslation();
    const tx = useText();
    const [all, setAll] = useState(false);
    const shown = all ? items : items.slice(0, 3);
    return (
        <section className="space-y-2 rounded-md border p-3" aria-label={t('nis2reg.due.title')}>
            <h2 className="text-sm font-semibold">{t('nis2reg.due.title')}</h2>
            <ul className="divide-y">
                {shown.map((d) => (
                    <li key={d.item} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5 text-sm">
                        <span className="w-24 text-xs text-muted-foreground">{t(`nis2reg.due.kind.${d.kind}`)}</span>
                        <button type="button" className="min-w-0 flex-1 text-left hover:underline" onClick={() => onOpen(d)}>{tx(d.title)}{d.detail && <span className="text-muted-foreground"> · {d.detail}</span>}</button>
                        {d.owner_name && <span className="text-xs text-muted-foreground">{d.owner_name}</span>}
                        <DueBadge day={d.due} overdue={d.overdue} />
                    </li>
                ))}
            </ul>
            {items.length > 3 && <Button variant="ghost" size="sm" onClick={() => setAll(!all)}>{all ? t('nis2reg.due.less') : t('nis2reg.due.more', { count: items.length - 3 })}</Button>}
        </section>
    );
}

function DisclaimerText({ text, version, updated }: { text: { it: string; en: string }; version: string; updated: string }) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    return <p className="text-xs text-muted-foreground">{tx(text)} {t('nis2reg.catalog_version', { version, updated: day(updated) })}</p>;
}
