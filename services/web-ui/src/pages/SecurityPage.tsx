import { useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { securityApi, type ComplianceCheck, type SecurityEvent, type SecurityOverview } from '@/api/security';
import { Download } from '@/components/icons';
import { OutboundPolicyCard } from '@/components/settings/OutboundPolicyCard';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import i18n from '@/i18n';
import { localDay } from '@/lib/automation';
import { toCsv } from '@/lib/csv';
import { timeAgo } from '@/lib/relativeTime';
import type { StatusTone } from '@/lib/status';

function eventTypeLabel(type: string): string {
    const labels: Record<string, string> = {
        login_failed: i18n.t('securityPage.ev_login_failed'),
        account_locked: i18n.t('securityPage.ev_account_locked'),
        account_locked_attempt: i18n.t('securityPage.ev_account_locked_attempt'),
        password_changed: i18n.t('securityPage.ev_password_changed'),
        permission_denied: i18n.t('securityPage.ev_permission_denied'),
        config_changed: i18n.t('securityPage.ev_config_changed'),
        audit_write_failed: i18n.t('securityPage.ev_audit_write_failed'),
        audit_chain_broken: i18n.t('securityPage.ev_audit_chain_broken'),
        ota_failed: i18n.t('securityPage.ev_ota_failed'),
        ota_rolled_back: i18n.t('securityPage.ev_ota_rolled_back'),
        user_created: i18n.t('securityPage.ev_user_created'),
        user_deleted: i18n.t('securityPage.ev_user_deleted'),
    };
    return labels[type] ?? type;
}

const SEVERITY_TONE: Record<string, StatusTone> = { critical: 'critical', high: 'critical', medium: 'warning' };

const BREAKDOWN = [
    'audit_logging', 'rbac_enabled', 'backup_fresh', 'rate_limiting',
    'mfa_any_admin', 'account_lockout_active', 'strong_password_policy', 'mqtt_tls',
] as const;

// What failed first, then what holds, then what only people can say.
const ORDER: ComplianceCheck['state'][] = ['fail', 'pass', 'not_assessed'];
const CHECK_TONE: Record<ComplianceCheck['state'], StatusTone> = { fail: 'critical', pass: 'good', not_assessed: 'neutral' };

function download(content: string, type: string, name: string) {
    const url = URL.createObjectURL(new Blob([content], { type }));
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    a.click();
    URL.revokeObjectURL(url);
}

interface Loaded { overview: SecurityOverview; events: SecurityEvent[]; compliance: ComplianceCheck[] }

const SecurityPage = () => {
    const { t } = useTranslation();
    const [data, setData] = useState<Loaded | null>(null);
    const [error, setError] = useState<unknown>(null);
    const [attempt, setAttempt] = useState(0);

    useEffect(() => {
        let live = true;
        Promise.all([securityApi.overview(), securityApi.events(20), securityApi.compliance()])
            .then(([overview, events, compliance]) => { if (live) { setData({ overview, events, compliance }); setError(null); } })
            .catch((e: unknown) => { if (live) setError(e); });
        return () => { live = false; };
    }, [attempt]);

    if (!data) {
        return (
            <div className="space-y-6">
                <SettingsPageHeader title={t('securityPage.title')} description={t('securityPage.subtitle')} />
                {error ? <ErrorState error={error} onRetry={() => { setError(null); setAttempt((n) => n + 1); }} /> : <PageSkeleton rows={8} />}
            </div>
        );
    }
    const { overview, events, compliance } = data;

    const downloadPostureReport = () => {
        const report = {
            type: 'SECURITY_POSTURE_SELF_ASSESSMENT',
            // Read out of context months later, this line is what keeps the
            // file from being taken for a certificate.
            disclaimer: t('securityPage.disclaimer'),
            generated_at: new Date().toISOString(),
            checks_passed: overview?.checks_passed,
            checks_evaluated: overview?.checks_evaluated,
            checks_not_assessed: overview?.checks_not_assessed,
            checks: overview?.checks,
            security_score: overview?.score,
            failed_logins_24h: overview?.failed_logins_24h,
            security_events_24h: overview?.security_events_24h,
            // Without the article of law the API still returns: a file that
            // quotes it could be shown as proof of compliance.
            controlli: compliance.map(c => ({ id: c.id, name: c.name, state: c.state, detail: c.detail })),
        };
        download(JSON.stringify(report, null, 2), 'application/json', `security-posture-${localDay()}.json`);
    };

    const downloadEventsCSV = () => {
        const headers = [t('securityPage.csv_id'), t('securityPage.csv_type'), t('securityPage.csv_severity'), t('securityPage.csv_actor'), t('securityPage.csv_resource'), t('securityPage.csv_date')];
        const rows = events.map(e => [
            String(e.id),
            eventTypeLabel(e.event_type),
            e.severity,
            e.actor ?? '',
            e.resource ?? '',
            new Date(e.created_at).toLocaleString(i18n.language),
        ]);
        const csv = toCsv([headers, ...rows]);
        download(csv, 'text/csv', `security-events-${localDay()}.csv`);
    };

    const passedCount = compliance.filter(c => c.state === 'pass').length;
    // Out of what the software could assess, not of every row: the
    // organizational measures would make the platform look unfinished on
    // points it will never have a say in.
    const evaluatedCount = compliance.filter(c => c.state !== 'not_assessed').length;
    const notAssessedCount = compliance.length - evaluatedCount;
    const checks = [...compliance].sort((a, b) => ORDER.indexOf(a.state) - ORDER.indexOf(b.state));

    return (
        <div className="space-y-8">
            <SettingsPageHeader
                title={t('securityPage.title')}
                description={t('securityPage.subtitle')}
                actions={(
                    <Button variant="outline" onClick={downloadPostureReport}>
                        <Download size={16} aria-hidden /> {t('securityPage.posture_report')}
                    </Button>
                )}
            />

            <KpiGrid className="grid-cols-1 sm:grid-cols-3 md:grid-cols-3 xl:grid-cols-3">
                <KpiTile label={t('securityPage.score')} value={overview.score} unit="/ 100"
                    tone={overview.score >= 80 ? undefined : overview.score >= 60 ? 'warning' : 'critical'} />
                <KpiTile label={t('securityPage.failed_logins')} value={overview.failed_logins_24h ?? 0} tone={overview.failed_logins_24h ? 'warning' : undefined} />
                <KpiTile label={t('securityPage.locked')} value={overview.locked_accounts ?? 0} tone={overview.locked_accounts ? 'warning' : undefined} />
            </KpiGrid>

            <Section title={t('securityPage.checks')}
                actions={<span className="text-sm text-muted-foreground">{t('securityPage.passed_badge', { passed: passedCount, total: evaluatedCount })}</span>}>
                <ul className="divide-y rounded-lg border bg-card">
                    {checks.map(check => (
                        <li key={check.id} className="grid gap-x-4 gap-y-1 px-4 py-3 text-sm sm:grid-cols-[8.5rem_minmax(0,1fr)_auto] sm:px-5">
                            <span><StatusBadge tone={CHECK_TONE[check.state]}>{t(`securityPage.state_${check.state}`)}</StatusBadge></span>
                            <div className="min-w-0">
                                <p className="font-medium">{check.name}</p>
                                <p className="text-muted-foreground">{check.detail}</p>
                            </div>
                            {check.link && (
                                <Link to={check.link} aria-label={t('securityPage.open_page_of', { name: check.name })}
                                    className="text-primary underline-offset-4 hover:underline">{t('securityPage.open_page')}</Link>
                            )}
                        </li>
                    ))}
                </ul>
                {notAssessedCount > 0 && <p className="max-w-[80ch] text-sm text-muted-foreground">{t('securityPage.not_assessed_note', { count: notAssessedCount })}</p>}
            </Section>

            <Section title={t('securityPage.score_detail')}>
                <div className="rounded-lg border bg-card px-4 py-1 sm:px-5">
                    <DetailList columns={2}>
                        {BREAKDOWN.filter((k) => overview.score_breakdown && k in overview.score_breakdown).map((k) => {
                            const ok = overview.score_breakdown[k];
                            return (
                                <DetailItem key={k} label={t(`securityPage.bd_${k}`)}>
                                    <StatusBadge tone={ok ? 'good' : 'critical'}>{ok ? t('securityPage.active') : t('securityPage.missing')}</StatusBadge>
                                </DetailItem>
                            );
                        })}
                    </DetailList>
                </div>
            </Section>

            <Section title={t('securityPage.events')}
                actions={events.length > 0 && <Button variant="outline" size="sm" onClick={downloadEventsCSV}><Download size={16} aria-hidden /> {t('securityPage.export_csv')}</Button>}>
                {events.length === 0 ? (
                    <p className="rounded-lg border bg-card px-4 py-3 text-sm text-muted-foreground sm:px-5">{t('securityPage.no_events')}</p>
                ) : (
                    <div className="rounded-lg border bg-card max-sm:border-0 max-sm:bg-transparent">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('securityPage.csv_type')}</TableHead>
                                    <TableHead>{t('securityPage.csv_severity')}</TableHead>
                                    <TableHead>{t('securityPage.csv_actor')}</TableHead>
                                    <TableHead>{t('securityPage.csv_resource')}</TableHead>
                                    <TableHead className="text-right">{t('securityPage.csv_date')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {events.map((event, idx) => (
                                    <TableRow key={`${event.id}-${idx}`}>
                                        <TableCell className="font-medium">{eventTypeLabel(event.event_type)}</TableCell>
                                        <TableCell>
                                            <StatusBadge tone={SEVERITY_TONE[event.severity] ?? 'neutral'} dot={false}>
                                                {t(`securityPage.sev_${event.severity}`, { defaultValue: event.severity })}
                                            </StatusBadge>
                                        </TableCell>
                                        <TableCell>{event.actor || <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell className="break-all">{event.resource || <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell className="whitespace-nowrap text-right" title={new Date(event.created_at).toLocaleString(i18n.language)}>
                                            {timeAgo(new Date(event.created_at).getTime(), i18n.language)}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </Section>

            <OutboundPolicyCard />
        </div>
    );
};

export default SecurityPage;
