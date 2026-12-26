import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import api from '@/api/client';
import { Building2, Info } from '@/components/icons';
import ArchiveTab from '@/components/reports/ArchiveTab';
import { DownloadRow, type MadeFile } from '@/components/reports/ExportRow';
import { HistoryExportRow } from '@/components/reports/HistoryExportRow';
import ReportSettingsTab from '@/components/reports/ReportSettingsTab';
import SchedulesTab from '@/components/reports/SchedulesTab';
import { SecurityDownloads } from '@/components/reports/SecurityDownloads';
import TemplatesTab from '@/components/reports/TemplatesTab';
import { PeriodPicker } from '@/components/trend/PeriodPicker';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { PageSkeleton } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Section } from '@/components/verticals/kit';
import { useCanExport } from '@/hooks/useCanExport';
import { useKnownPlantZone } from '@/hooks/usePlantZone';
import { formatLocale, isoDay, periodWords } from '@/lib/historyFormat';
import { resolvePeriod, toWall, type TrendPeriod } from '@/lib/trendPeriod';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** The most the server puts in one file of alarms or of the audit log. */
const LONGEST = 90 * 86400e3;
/** As far back as a service report is asked for. */
const MONTHS = 24;

/** The current month and those before it, as 2026-12. */
function lastMonths(now: number, tz: string): string[] {
    const { year, month } = toWall(now, tz);
    return Array.from({ length: MONTHS + 1 }, (_, i) => new Date(Date.UTC(year, month - 1 - i, 1)).toISOString().slice(0, 7));
}

const download = async (path: string, name: string, params: Record<string, string>, signal: AbortSignal): Promise<MadeFile> =>
    ({ blob: (await api.get<Blob>(path, { params, responseType: 'blob', signal })).data, name });

/** The plant's data as files, and the reports that are made and sent on their own. */
export default function ReportsPage() {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const tz = useKnownPlantZone();
    const [view, setView] = useState('exports');
    return (
        <div className="space-y-6">
            <PageHeader title={t('reportsPage.title')} description={t('reportsPage.subtitle')} />
            <Tabs value={view} onValueChange={setView}>
                <TabsList>
                    {['exports', 'archive', 'schedules', 'templates', 'settings'].map((x) => <TabsTrigger key={x} value={x}>{t(`scheduledReports.tabs.${x}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="exports" className="mt-6">{tz ? <Exports key={orgId} tz={tz} /> : <PageSkeleton rows={5} />}</TabsContent>

                {/* A report belongs to an organization: the global administrator chooses one first. */}
                {view !== 'exports' && !orgId ? (
                    <EmptyState icon={Building2} title={t('scheduledReports.pick_org')} className="mt-6 rounded-lg border bg-card" />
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
}

function Exports({ tz }: { tz: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const mayExport = useCanExport();
    const isAdmin = useAuthStore((s) => s.isAdmin());
    const ofAll = useAuthStore((s) => s.isGlobalAdmin());
    const [now, setNow] = useState(() => Date.now());
    const [period, setPeriod] = useState<TrendPeriod>({ preset: '24h' });
    const span = useMemo(() => resolvePeriod(period, now, tz), [period, now, tz]);
    const months = lastMonths(now, tz);
    const [picked, setMonth] = useState<string | null>(null);
    const month = picked ?? months[1];

    const range = { start: new Date(span.from).toISOString(), end: new Date(span.to).toISOString() };
    const days = `${isoDay(span.from, tz)}_${isoDay(span.to, tz)}`;
    const tooLong = span.to - span.from > LONGEST ? t('reportsPage.too_long', { days: LONGEST / 86400e3 }) : undefined;
    const monthName = (m: string) => new Intl.DateTimeFormat(formatLocale(lang), { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(Date.parse(`${m}-01T00:00:00Z`));

    return (
        <div className="space-y-8">
            <Section title={t('reportsPage.data_title')}>
                {!mayExport && <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('historyTools.export.not_allowed')}</AlertDescription></Alert>}
                {(mayExport || ofAll) && (
                    <div className="divide-y rounded-lg border bg-card">
                        <Toolbar className="p-4">
                            <PeriodPicker value={period} tz={tz} onChange={(p) => { setNow(Date.now()); setPeriod(p); }} />
                            {'preset' in period && <span className="text-sm text-muted-foreground first-letter:capitalize">{periodWords(span, tz, lang, t)}</span>}
                        </Toolbar>
                        {mayExport && <HistoryExportRow span={span} tz={tz} />}
                        {mayExport && (
                            <DownloadRow title={t('reportsPage.alarms_title')} description={t('reportsPage.alarms_desc')} button={t('reportsPage.download_csv')} blocked={tooLong}
                                file={(signal) => download('/reports/alarms.csv', `${t('reportsPage.alarms_file')}-${days}.csv`, range, signal)} />
                        )}
                        {/* The server gives it to the administrator of the whole installation only. */}
                        {ofAll && (
                            <DownloadRow title={t('reportsPage.audit_title')} description={t('reportsPage.audit_desc')} button={t('reportsPage.download_csv')} blocked={tooLong}
                                file={(signal) => download('/reports/audit.csv', `${t('reportsPage.audit_file')}-${days}.csv`, range, signal)} />
                        )}
                    </div>
                )}
            </Section>

            <Section title={t(isAdmin ? 'reportsPage.documents_title' : 'reportsPage.documents')}>
                <div className="divide-y rounded-lg border bg-card">
                    <DownloadRow title={t('reportsPage.service_title')} description={t('reportsPage.service_desc')} button={t('reportsPage.download_report')}
                        file={(signal) => download('/reports/service-report.html', `${t('reportsPage.service_file')}-${month}.html`, { month }, signal)}>
                        <Field label={t('reportsPage.month')} htmlFor="report-month" className="max-w-sm">
                            <NativeSelect id="report-month" value={month} onChange={(e) => setMonth(e.target.value)} className="w-full sm:w-64">
                                {months.map((m, i) => <option key={m} value={m}>{i === 0 ? t('reportsPage.month_so_far', { month: monthName(m) }) : monthName(m)}</option>)}
                            </NativeSelect>
                        </Field>
                    </DownloadRow>
                    {isAdmin && <SecurityDownloads tz={tz} />}
                </div>
            </Section>
        </div>
    );
}
