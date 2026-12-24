import { useMemo, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Building2, Download } from '@/components/icons';

import api from '@/api/client';
import { infrastructureApi } from '@/api/infrastructure';
import { saveBlob } from '@/api/reports';
import { securityApi } from '@/api/security';
import { tagsApi } from '@/api/tags';
import ArchiveTab from '@/components/reports/ArchiveTab';
import ReportSettingsTab from '@/components/reports/ReportSettingsTab';
import SchedulesTab from '@/components/reports/SchedulesTab';
import TagMultiPicker from '@/components/reports/TagMultiPicker';
import TemplatesTab from '@/components/reports/TemplatesTab';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The inputs speak the operator's local time; the API gets UTC.
const toLocalInput = (d: Date) => {
    const pad = (n: number) => `${n}`.padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
};
const fromLocalInput = (s: string): string => new Date(s).toISOString();

const defaultEnd = () => toLocalInput(new Date());
const defaultStart = () => {
    const d = new Date();
    d.setHours(d.getHours() - 24);
    return toLocalInput(d);
};

// The month just ended: the service report is made on the first for the month before.
const lastMonth = (): string => {
    const d = new Date();
    d.setUTCDate(1);
    d.setUTCMonth(d.getUTCMonth() - 1);
    return d.toISOString().slice(0, 7);
};
const thisMonth = (): string => new Date().toISOString().slice(0, 7);

const today = () => toLocalInput(new Date()).slice(0, 10);
const stamped = (kind: string) => `${kind}-${Date.now()}.csv`;
const csvBlob = (rows: string[][]) =>
    new Blob([rows.map((r) => r.map((f) => `"${f.replace(/"/g, '""')}"`).join(',')).join('\n')], { type: 'text/csv' });
const jsonBlob = (v: unknown) => new Blob([JSON.stringify(v, null, 2)], { type: 'application/json' });

/** One file that can be downloaded: what it is, its settings, its button. */
function ExportRow({ title, description, children, action }: { title: string; description: string; children?: ReactNode; action: ReactNode }) {
    return (
        <div className="grid items-start gap-x-6 gap-y-3 p-4 md:grid-cols-[13rem_minmax(0,1fr)_auto]">
            <h3 className="text-sm font-medium">{title}</h3>
            <div className="min-w-0 space-y-3 max-md:-mt-2">
                <p className="max-w-[72ch] text-sm text-muted-foreground">{description}</p>
                {children}
            </div>
            {action}
        </div>
    );
}

const ReportsPage = () => {
    const { isAdmin, isGlobalAdmin } = useAuthStore();
    const { t: tr, i18n } = useTranslation();

    const orgId = useNavigationStore((s) => s.selectedOrgId);

    const [view, setView] = useState('exports');
    const [start, setStart] = useState(defaultStart());
    const [end, setEnd] = useState(defaultEnd());
    const [selectedTags, setSelectedTags] = useState<number[]>([]);
    const [busy, setBusy] = useState<string | null>(null);
    const [reportMonth, setReportMonth] = useState(lastMonth());

    const { data: tags = [] } = useQuery({
        queryKey: ['tags-with-hierarchy'],
        queryFn: tagsApi.getAllWithHierarchy,
        staleTime: 60_000,
    });

    const range = useMemo(() => {
        try {
            return { start: fromLocalInput(start), end: fromLocalInput(end) };
        } catch {
            return null;
        }
    }, [start, end]);

    /** Makes a file and saves it; the button that asked says so meanwhile. */
    const run = async (key: string, make: () => Promise<{ blob: Blob; name: string }>) => {
        setBusy(key);
        try {
            const { blob, name } = await make();
            saveBlob(blob, name);
        } catch (e) {
            showApiError(e, tr('reportsPage.export_failed'));
        } finally {
            setBusy(null);
        }
    };

    // Through the axios client, which adds the Authorization header: a URL with
    // the token in it would stay in the browser's history.
    const download = async (path: string, filename: string, params: Record<string, string>) => {
        if (!range) {
            showApiError(new Error('Invalid date range'), tr('reportsPage.invalid_range'));
            return;
        }
        await run(path, async () => {
            const res = await api.get(path, {
                params: { ...params, start: range.start, end: range.end },
                responseType: 'blob',
            });
            return { blob: new Blob([res.data], { type: 'text/csv' }), name: filename };
        });
    };

    const button = (key: string, onClick: () => void, label: string, variant: 'default' | 'outline' = 'outline') => (
        <Button variant={variant} className="md:min-w-36" onClick={onClick} disabled={busy === key}>
            <Download size={16} aria-hidden /> {busy === key ? tr('reportsPage.preparing') : label}
        </Button>
    );
    const yesNo = (v: boolean) => (v ? tr('reportsPage.csv_yes') : tr('reportsPage.csv_no'));

    const posture = async () => {
        const [overview, compliance] = await Promise.all([securityApi.overview(), securityApi.compliance()]);
        const report = {
            type: 'SECURITY_POSTURE_SELF_ASSESSMENT',
            disclaimer:
                'Autovalutazione automatica dei controlli di sicurezza della piattaforma. ' +
                'NON costituisce una certificazione né una dichiarazione di conformità ' +
                'normativa: i controlli con stato "not_assessed" riguardano misure ' +
                'organizzative che il software non può accertare e restano in capo al ' +
                'titolare dell\'impianto.',
            generated_at: new Date().toISOString(),
            security_score: overview.score,
            checks_passed: overview.checks_passed,
            checks_evaluated: overview.checks_evaluated,
            checks_not_assessed: overview.checks_not_assessed,
            checks: overview.checks,
            failed_logins_24h: overview.failed_logins_24h,
            locked_accounts: overview.locked_accounts,
            controlli: compliance.map(c => ({ id: c.id, name: c.name, state: c.state, detail: c.detail })),
        };
        return { blob: jsonBlob(report), name: `security-posture-${today()}.json` };
    };
    const securityEvents = async () => {
        const events = await securityApi.events(50);
        const headers = ['id', 'type', 'severity', 'actor', 'resource', 'date'].map((k) => tr(`reportsPage.csv_${k}`));
        const rows = events.map(e => [
            String(e.id), e.event_type, e.severity, e.actor ?? '', e.resource ?? '', new Date(e.created_at).toLocaleString(i18n.language),
        ]);
        return { blob: csvBlob([headers, ...rows]), name: `security-events-${today()}.csv` };
    };
    const inventory = async () => {
        const { gateways } = await infrastructureApi.list();
        const col = (k: string) => tr(`reportsPage.csv_${k}`);
        const headers = [col('id'), col('name'), col('org'), col('driver'), col('host'), col('port'), col('online'), 'TLS', col('auth'), col('version'), col('tags')];
        const rows = gateways.map(g => [
            String(g.id), g.name, g.org_name, g.driver_type, g.host, String(g.port), yesNo(g.online), yesNo(g.tls_enabled), yesNo(g.mqtt_auth),
            g.agent_version ?? '', String(g.tag_count),
        ]);
        return { blob: csvBlob([headers, ...rows]), name: `gateway-inventory-${today()}.csv` };
    };

    return (
        <div className="space-y-6">
            <PageHeader title={tr('reportsPage.title')} description={tr('reportsPage.subtitle')} />

            <Tabs value={view} onValueChange={setView}>
                <TabsList>
                    <TabsTrigger value="exports">{tr('scheduledReports.tabs.exports')}</TabsTrigger>
                    <TabsTrigger value="archive">{tr('scheduledReports.tabs.archive')}</TabsTrigger>
                    <TabsTrigger value="schedules">{tr('scheduledReports.tabs.schedules')}</TabsTrigger>
                    <TabsTrigger value="templates">{tr('scheduledReports.tabs.templates')}</TabsTrigger>
                    <TabsTrigger value="settings">{tr('scheduledReports.tabs.settings')}</TabsTrigger>
                </TabsList>

                <TabsContent value="exports" className="mt-6 space-y-8">
                    <Section title={tr('reportsPage.data_title')} description={tr('reportsPage.range_hint')}>
                        <div className="divide-y rounded-lg border bg-card">
                            <div className="flex flex-wrap gap-4 p-4">
                                <Field label={tr('reportsPage.start')} htmlFor="rep-start" className="w-full sm:w-64">
                                    <Input id="rep-start" type="datetime-local" value={start} onChange={(e) => setStart(e.target.value)} />
                                </Field>
                                <Field label={tr('reportsPage.end')} htmlFor="rep-end" className="w-full sm:w-64">
                                    <Input id="rep-end" type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} />
                                </Field>
                            </div>
                            <ExportRow
                                title={tr('reportsPage.history_title')}
                                description={tr('reportsPage.history_desc')}
                                action={button('/reports/history.csv', () => void download('/reports/history.csv', stamped('history'),
                                    selectedTags.length ? { tag_ids: selectedTags.join(',') } : {}), tr('reportsPage.download_csv'), 'default')}
                            >
                                <div className="space-y-2" role="group" aria-label={tr('reportsPage.tag_filter_title')}>
                                    <div className="flex min-h-8 flex-wrap items-center justify-between gap-2 text-sm font-medium">
                                        {selectedTags.length === 0
                                            ? tr('reportsPage.all_tags_included')
                                            : tr('reportsPage.tags_selected', { count: selectedTags.length })}
                                        {selectedTags.length > 0 && (
                                            <Button variant="ghost" size="sm" onClick={() => setSelectedTags([])}>{tr('reportsPage.clear')}</Button>
                                        )}
                                    </div>
                                    <TagMultiPicker tags={tags} value={selectedTags} onChange={setSelectedTags} browse />
                                </div>
                            </ExportRow>
                            <ExportRow
                                title={tr('reportsPage.alarms_title')}
                                description={tr('reportsPage.alarms_desc')}
                                action={button('/reports/alarms.csv', () => void download('/reports/alarms.csv', stamped('alarms'), {}), tr('reportsPage.download_csv'))}
                            />
                            {/* The server gives it to the global admin only; an org admin would get a 403. */}
                            {isGlobalAdmin() && (
                                <ExportRow
                                    title={tr('reportsPage.audit_title')}
                                    description={tr('reportsPage.audit_desc')}
                                    action={button('/reports/audit.csv', () => void download('/reports/audit.csv', stamped('audit'), {}), tr('reportsPage.download_csv'))}
                                />
                            )}
                        </div>
                    </Section>

                    <Section title={tr('reportsPage.documents_title')}>
                        <div className="divide-y rounded-lg border bg-card">
                            <ExportRow
                                title={tr('reportsPage.service_title')}
                                description={tr('reportsPage.service_desc')}
                                action={button('/reports/service-report.html', () => void download('/reports/service-report.html',
                                    `rapporto-servizio-${reportMonth}.html`, { month: reportMonth }), tr('reportsPage.download_report'))}
                            >
                                <Field label={tr('reportsPage.month')} htmlFor="rep-month" hint={tr('reportsPage.month_hint')} className="max-w-sm">
                                    <Input id="rep-month" type="month" value={reportMonth} max={thisMonth()} className="sm:w-48"
                                        onChange={(e) => setReportMonth(e.target.value)} />
                                </Field>
                            </ExportRow>
                            {isAdmin() && (
                                <>
                                    <ExportRow title={tr('reportsPage.posture_title')} description={tr('reportsPage.posture_desc')}
                                        action={button('posture', () => void run('posture', posture), tr('reportsPage.download_json'))} />
                                    <ExportRow title={tr('reportsPage.score_title')} description={tr('reportsPage.score_desc')}
                                        action={button('score', () => void run('score', async () => ({
                                            blob: jsonBlob(await securityApi.overview()), name: `security-score-${today()}.json`,
                                        })), tr('reportsPage.download_json'))} />
                                    <ExportRow title={tr('reportsPage.sec_events_title')} description={tr('reportsPage.sec_events_desc')}
                                        action={button('events', () => void run('events', securityEvents), tr('reportsPage.download_csv'))} />
                                    <ExportRow title={tr('reportsPage.inventory_title')} description={tr('reportsPage.inventory_desc')}
                                        action={button('inventory', () => void run('inventory', inventory), tr('reportsPage.download_csv'))} />
                                </>
                            )}
                        </div>
                    </Section>
                </TabsContent>

                {/* A report belongs to an organization: the global administrator chooses one first. */}
                {view !== 'exports' && !orgId ? (
                    <EmptyState icon={Building2} title={tr('scheduledReports.pick_org')} className="mt-6 rounded-lg border bg-card" />
                ) : (
                    <>
                        <TabsContent value="archive" className="mt-6"><ArchiveTab /></TabsContent>
                        <TabsContent value="schedules" className="mt-6"><SchedulesTab onTemplates={() => setView('templates')} /></TabsContent>
                        <TabsContent value="templates" className="mt-6"><TemplatesTab onArchive={() => setView('archive')} /></TabsContent>
                        <TabsContent value="settings" className="mt-6"><ReportSettingsTab /></TabsContent>
                    </>
                )}
            </Tabs>
        </div>
    );
};

export default ReportsPage;
