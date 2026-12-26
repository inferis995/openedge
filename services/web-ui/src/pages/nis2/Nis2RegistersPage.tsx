import { useCallback, useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, ClipboardCheck, Download } from '@/components/icons';
import { nis2RegistersApi, type Deadline, type DeadlineKind } from '@/api/nis2Registers';
import { OrgPicker } from '@/components/assessment/common';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, QueryState } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import { cn } from '@/lib/utils';
import { DueDay, None } from './common';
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
/** The deadlines in sight, as tall as the figures beside them. */
const DUE_SHOWN = 3;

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
    const [allDue, setAllDue] = useState(false);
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
    // Opened on a tab that is beyond the edge of a phone: bring its name in sight.
    const strip = useRef<HTMLDivElement>(null);
    const ready = !!meta.data && !!settings.data;
    useEffect(() => {
        const name = strip.current?.querySelector<HTMLElement>('[data-state=active]');
        if (strip.current && name) strip.current.scrollLeft = name.offsetLeft - 24;
    }, [tab, ready]);
    if (!org) return <EmptyState icon={ClipboardCheck} title={t('nis2.pick_org')} />;
    const manager = !!me.data?.manager;
    const s = summary.data;
    const st = settings.data;
    const getReport = async (format: 'pdf' | 'xlsx', l: string) => {
        try { download(await nis2RegistersApi.report(org, l, format), `nis2-registers-${l}.${format}`); } catch (e) { showApiError(e, t('nis2reg.report_failed')); }
    };
    const error = me.error ?? meta.error ?? settings.error;
    const props = meta.data && { org, manager, meta: meta.data, open, setOpen };
    const items = due.data ?? [];
    // Beside the figures while short, under them once all of it is asked for.
    const beside = (items.length > 0 && !allDue) || !!due.error;
    return (
        <div className="space-y-6">
            <PageHeader title={t('nis2reg.title')} description={t('nis2reg.help')} secondaryActions={<>
                <OrgPicker />
                {st && meta.data && <Button variant="outline" onClick={() => setConfiguring(true)}>{t('nis2reg.set.title')}</Button>}
                <DropdownMenu>
                    <DropdownMenuTrigger asChild><Button variant="outline"><Download className="size-4" aria-hidden />{t('nis2reg.report')}</Button></DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                        <DropdownMenuItem onClick={() => void getReport('pdf', lang)}>{t('nis2reg.report_pdf')}</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void getReport('xlsx', lang)}>{t('nis2reg.report_excel')}</DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void getReport('pdf', lang === 'it' ? 'en' : 'it')}>{t('nis2reg.report_pdf_other')}</DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            </>} />
            {st && !st.listed_on && st.entity_type !== 'not_in_scope' && (
                <Alert variant="warning"><AlertTriangle aria-hidden />
                    <AlertDescription>{t('nis2reg.not_listed')} {manager && <button type="button" className="font-medium underline underline-offset-2" onClick={() => setConfiguring(true)}>{t('nis2reg.set_listed')}</button>}</AlertDescription>
                </Alert>
            )}
            <div className={cn('grid grid-cols-[minmax(0,1fr)] gap-4', beside && 'lg:grid-cols-2')}>
                <KpiGrid className={beside ? 'xl:grid-cols-3' : undefined}>
                    <KpiTile label={t('nis2reg.kpi.overdue')} value={s?.overdue ?? <None />} tone={s?.overdue ? 'critical' : undefined} help={t('nis2reg.kpi.overdue_help')} />
                    <KpiTile label={t('nis2reg.kpi.due_30')} value={s?.due_30 ?? <None />} tone={s?.due_30 ? 'warning' : undefined} />
                    <KpiTile label={t('nis2reg.kpi.documents')} value={s?.approved_documents ?? <None />} unit={s && t('nis2reg.kpi.of', { count: s.expected_documents })} help={t('nis2reg.kpi.documents_help')} />
                    <KpiTile label={t('nis2reg.kpi.suppliers')} value={s?.relevant_suppliers ?? <None />} period={s?.suppliers_to_assess ? t('nis2reg.kpi.to_assess', { count: s.suppliers_to_assess }) : undefined} />
                    <KpiTile label={t('nis2reg.kpi.trained')} value={s?.trained ?? <None />} period={s?.without_training ? t('nis2reg.kpi.without', { count: s.without_training }) : undefined} />
                    <KpiTile label={t('nis2reg.kpi.services')} value={s?.services ?? <None />} />
                </KpiGrid>
                {due.error ? <ErrorState title={t('nis2reg.due.failed')} error={due.error} onRetry={() => void due.refetch()} className="py-4" />
                    : items.length > 0 && <DueList items={items} all={allDue} setAll={setAllDue} onOpen={(d) => go(TAB_OF[d.kind], d.item.slice(d.item.indexOf(':') + 1))} />}
            </div>
            <QueryState isLoading={!error && (me.isLoading || meta.isLoading || settings.isLoading)} error={error} onRetry={() => { void me.refetch(); void meta.refetch(); void settings.refetch(); }}>
                {props && st && <Tabs value={tab} onValueChange={(v) => go(v as TabKey)}>
                    <TabsList ref={strip}>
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

/** What is late or falls due next, whatever the register: the first ones, the rest on request. */
function DueList({ items, all, setAll, onOpen }: { items: Deadline[]; all: boolean; setAll: (v: boolean) => void; onOpen: (d: Deadline) => void }) {
    const { t } = useTranslation();
    const tx = useText();
    return (
        <section className="rounded-lg border bg-card" aria-label={t('nis2reg.due.title')}>
            <div className="flex min-h-10 items-center justify-between gap-3 px-4 pt-1">
                <h2 className="text-sm font-semibold">{t('nis2reg.due.title')}</h2>
                {items.length > DUE_SHOWN && <Button variant="link" size="sm" className="px-0" onClick={() => setAll(!all)}>{all ? t('nis2reg.due.less') : t('nis2reg.due.more', { count: items.length - DUE_SHOWN })}</Button>}
            </div>
            <ul className="divide-y">
                {(all ? items : items.slice(0, DUE_SHOWN)).map((d) => {
                    // A yearly duty carries its year: it belongs to the name.
                    const year = d.kind === 'duty' && !!d.detail && /^\d{4}$/.test(d.detail);
                    const facts = [t(`nis2reg.due.kind.${d.kind}`), year || d.detail === d.owner_name ? '' : d.detail, d.owner_name].filter(Boolean).join(', ');
                    return (
                        <li key={d.item} className="flex items-center justify-between gap-4 px-4 py-2 text-sm">
                            <div className="min-w-0">
                                <button type="button" className="line-clamp-2 text-left font-medium hover:underline sm:line-clamp-1" onClick={() => onOpen(d)}>{tx(d.title)}{year && ` ${d.detail}`}</button>
                                <div className="truncate text-xs text-muted-foreground">{facts}</div>
                            </div>
                            <div className="shrink-0 text-right"><DueDay day={d.due} overdue={d.overdue} /></div>
                        </li>
                    );
                })}
            </ul>
        </section>
    );
}

function DisclaimerText({ text, version, updated }: { text: { it: string; en: string }; version: string; updated: string }) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    return <p className="max-w-[110ch] text-xs text-muted-foreground">{tx(text)} {t('nis2reg.catalog_version', { version, updated: day(updated) })}</p>;
}
