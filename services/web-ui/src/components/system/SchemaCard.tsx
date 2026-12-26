import { useTranslation } from 'react-i18next';

import type { SchemaInfo, SchemaStatement } from '@/api/diagnostics';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { StatusBadge } from '@/components/ui/status-badge';
import { fmtTime } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';

const JOB_TONES: Record<string, StatusTone> = { waiting: 'neutral', running: 'info', done: 'good', failed: 'critical' };

const Statements = ({ title, list, tone }: { title: string; list: SchemaStatement[]; tone: 'critical' | 'warning' }) => (
    <details className="rounded-md border px-3 py-2" open={list.length <= 3}>
        <summary className="cursor-pointer text-sm font-medium">{title}</summary>
        <ul className="mt-2 divide-y">
            {list.map((s, i) => (
                <li key={i} className="space-y-0.5 py-2 text-xs">
                    <div className="break-all font-mono">{s.statement}</div>
                    <div className={tone === 'critical' ? 'text-status-critical' : 'text-status-warning'}>{s.error}</div>
                    {s.reason && <div className="text-muted-foreground">{s.reason}</div>}
                </li>
            ))}
        </ul>
    </details>
);

/** The state of the database schema: what the last upgrade did, what it could
 * not do and what it is still doing in the background. */
const SchemaCard = ({ info }: { info: SchemaInfo }) => {
    const { t } = useTranslation();
    const { schema, runs } = info;
    const ok = schema.state === 'ready' || schema.state === 'standby';
    const last = runs[0];
    const tone: StatusTone = ok ? 'good' : schema.state === 'migrating' ? 'info' : schema.state === 'unmanaged' ? 'neutral' : 'critical';
    const details = schema.failed.length > 0 || schema.warnings.length > 0 || schema.background.length > 0;
    return (
        <SettingsCard title={t('diagnosticsPage.schema.title')} description={t('diagnosticsPage.schema.desc')}>
            <div className="space-y-4">
                <div className="space-y-1.5 text-sm">
                    <StatusBadge tone={tone} pulse={schema.state === 'migrating'} className="whitespace-normal text-left">{t(`diagnosticsPage.schema.state_${schema.state}`)}</StatusBadge>
                    {schema.reason && <p>{schema.reason}</p>}
                    {schema.state === 'incomplete' && <p className="max-w-[72ch] text-muted-foreground">{t('diagnosticsPage.schema.what_to_do')}</p>}
                    {schema.next_attempt && <p className="text-muted-foreground">{t('diagnosticsPage.schema.next_attempt', { at: fmtTime(schema.next_attempt) })}</p>}
                    {last && <p className="text-xs text-muted-foreground">{t('diagnosticsPage.schema.last_run', { version: last.version, at: fmtTime(last.started_at) })}</p>}
                </div>
                {details && (
                    <div className="space-y-3">
                        {schema.failed.length > 0 && <Statements tone="critical" title={t('diagnosticsPage.schema.failed', { n: schema.failed.length })} list={schema.failed} />}
                        {schema.warnings.length > 0 && <Statements tone="warning" title={t('diagnosticsPage.schema.warnings', { n: schema.warnings.length })} list={schema.warnings} />}
                        {schema.background.length > 0 && (
                            <div className="text-sm">
                                <h3 className="font-semibold">{t('diagnosticsPage.schema.background')}</h3>
                                <ul className="divide-y">
                                    {schema.background.map((j) => (
                                        <li key={j.name} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2">
                                            <span className="min-w-0 break-words">{j.name}</span>
                                            <span className="flex items-center gap-3">
                                                {j.detail && <span className="text-xs text-muted-foreground">{j.detail}</span>}
                                                <StatusBadge tone={JOB_TONES[j.state] ?? 'neutral'}>{t(`diagnosticsPage.schema.job_${j.state}`)}</StatusBadge>
                                            </span>
                                            {j.error && <span className="w-full break-words text-xs text-status-critical">{j.error}</span>}
                                        </li>
                                    ))}
                                </ul>
                            </div>
                        )}
                    </div>
                )}
            </div>
        </SettingsCard>
    );
};

export default SchemaCard;
