import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import api from '@/api/client';
import { Info } from '@/components/icons';
import { DownloadCard, type MadeFile } from '@/components/reports/DownloadCard';
import { HistoryExportCard } from '@/components/reports/HistoryExportCard';
import ScheduledReportsPanel from '@/components/reports/ScheduledReportsPanel';
import { SecurityDownloads } from '@/components/reports/SecurityDownloads';
import { PeriodPicker } from '@/components/trend/PeriodPicker';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { PageSkeleton } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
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

export default function ReportsPage() {
    const { t } = useTranslation();
    const orgId = useNavigationStore((s) => s.selectedOrgId);
    const tz = useKnownPlantZone();
    return (
        <div className="space-y-6">
            <PageHeader title={t('reportsPage.title')} description={t('reportsPage.subtitle')} />
            <Tabs defaultValue="exports">
                <TabsList>
                    <TabsTrigger value="exports">{t('scheduledReports.tabs.exports')}</TabsTrigger>
                    <TabsTrigger value="scheduled">{t('scheduledReports.tabs.scheduled')}</TabsTrigger>
                </TabsList>
                <TabsContent value="exports">{tz ? <Exports key={orgId} tz={tz} /> : <PageSkeleton variant="cards" rows={3} />}</TabsContent>
                <TabsContent value="scheduled"><ScheduledReportsPanel /></TabsContent>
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
        <div className="space-y-6">
            {(mayExport || ofAll) && (
                <Toolbar>
                    <PeriodPicker value={period} tz={tz} onChange={(p) => { setNow(Date.now()); setPeriod(p); }} />
                    {'preset' in period && <span className="text-sm text-muted-foreground first-letter:capitalize">{periodWords(span, tz, lang, t)}</span>}
                </Toolbar>
            )}
            {mayExport ? <HistoryExportCard span={span} tz={tz} />
                : <Alert variant="info"><Info aria-hidden /><AlertDescription>{t('historyTools.export.not_allowed')}</AlertDescription></Alert>}
            <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
                {mayExport && (
                    <DownloadCard title={t('reportsPage.alarms_title')} description={t('reportsPage.alarms_desc')} button={t('reportsPage.download_csv')} blocked={tooLong}
                        file={(signal) => download('/reports/alarms.csv', `${t('reportsPage.alarms_file')}-${days}.csv`, range, signal)} />
                )}
                <DownloadCard title={t('reportsPage.service_title')} description={t('reportsPage.service_desc')} button={t('reportsPage.download_report')}
                    file={(signal) => download('/reports/service-report.html', `${t('reportsPage.service_file')}-${month}.html`, { month }, signal)}>
                    <Field label={t('reportsPage.month')} htmlFor="report-month">
                        <NativeSelect id="report-month" value={month} onChange={(e) => setMonth(e.target.value)} className="w-full sm:w-64">
                            {months.map((m, i) => <option key={m} value={m}>{i === 0 ? t('reportsPage.month_so_far', { month: monthName(m) }) : monthName(m)}</option>)}
                        </NativeSelect>
                    </Field>
                </DownloadCard>
                {/* The server gives it to the administrator of the whole installation only. */}
                {ofAll && (
                    <DownloadCard title={t('reportsPage.audit_title')} description={t('reportsPage.audit_desc')} button={t('reportsPage.download_csv')} blocked={tooLong}
                        file={(signal) => download('/reports/audit.csv', `${t('reportsPage.audit_file')}-${days}.csv`, range, signal)} />
                )}
            </div>
            {isAdmin && (
                <section className="space-y-3" aria-labelledby="reports-security">
                    <h2 id="reports-security" className="text-base font-semibold">{t('reportsPage.compliance_title')}</h2>
                    <SecurityDownloads tz={tz} />
                </section>
            )}
        </div>
    );
}
