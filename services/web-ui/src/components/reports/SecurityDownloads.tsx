import { useTranslation } from 'react-i18next';
import { infrastructureApi } from '@/api/infrastructure';
import { securityApi } from '@/api/security';
import { listText } from '@/lib/historyCsv';
import { formatInstant, isoDay } from '@/lib/historyFormat';
import { DownloadCard, type MadeFile } from './DownloadCard';

const DISCLAIMER = 'Autovalutazione automatica dei controlli di sicurezza della piattaforma. '
    + 'NON costituisce una certificazione né una dichiarazione di conformità '
    + 'normativa: i controlli con stato "not_assessed" riguardano misure '
    + 'organizzative che il software non può accertare e restano in capo al '
    + 'titolare dell\'impianto.';

/** What an auditor asks for: made here, out of what the security pages show. */
export function SecurityDownloads({ tz }: { tz: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const json = (name: string, value: unknown): MadeFile =>
        ({ blob: new Blob([JSON.stringify(value, null, 2)], { type: 'application/json' }), name: `${name}-${isoDay(Date.now(), tz)}.json` });
    const csv = (name: string, rows: unknown[][]): MadeFile =>
        ({ blob: new Blob([listText(rows, lang)], { type: 'text/csv;charset=utf-8' }), name: `${name}-${isoDay(Date.now(), tz)}.csv` });
    const yes = (v: boolean) => t(v ? 'reportsPage.csv_yes' : 'reportsPage.csv_no');

    const posture = async () => {
        const [overview, compliance] = await Promise.all([securityApi.overview(), securityApi.compliance()]);
        return json('security-posture', {
            type: 'SECURITY_POSTURE_SELF_ASSESSMENT',
            disclaimer: DISCLAIMER,
            generated_at: new Date().toISOString(),
            security_score: overview.score,
            checks_passed: overview.checks_passed,
            checks_evaluated: overview.checks_evaluated,
            checks_not_assessed: overview.checks_not_assessed,
            checks: overview.checks,
            failed_logins_24h: overview.failed_logins_24h,
            locked_accounts: overview.locked_accounts,
            controlli: compliance.map((c) => ({ id: c.id, name: c.name, state: c.state, detail: c.detail })),
        });
    };
    const events = async () => csv('security-events', [
        ['id', 'type', 'severity', 'actor', 'resource'].map((c) => t(`reportsPage.csv_${c}`)).concat(`${t('reportsPage.csv_date')} (${tz})`),
        ...(await securityApi.events(50)).map((e) => [e.id, e.event_type, e.severity, e.actor, e.resource, formatInstant(Date.parse(e.created_at), tz, lang, 'second')]),
    ]);
    const inventory = async () => csv('gateway-inventory', [
        [...['id', 'name', 'org', 'driver', 'host', 'port', 'online'].map((c) => t(`reportsPage.csv_${c}`)), 'TLS', ...['auth', 'version', 'tags'].map((c) => t(`reportsPage.csv_${c}`))],
        ...(await infrastructureApi.list()).gateways.map((g) =>
            [g.id, g.name, g.org_name, g.driver_type, g.host, g.port, yes(g.online), yes(g.tls_enabled), yes(g.mqtt_auth), g.agent_version, g.tag_count]),
    ]);
    const score = async () => json('security-score', await securityApi.overview());

    const files = [['posture', posture, 'json'], ['sec_events', events, 'csv'], ['inventory', inventory, 'csv'], ['score', score, 'json']] as const;
    return (
        <div className="grid gap-4 md:grid-cols-2 2xl:grid-cols-4">
            {files.map(([key, file, kind]) => (
                <DownloadCard key={key} title={t(`reportsPage.${key}_title`)} description={t(`reportsPage.${key}_desc`)} button={t(`reportsPage.download_${kind}`)} file={file} />
            ))}
        </div>
    );
}
