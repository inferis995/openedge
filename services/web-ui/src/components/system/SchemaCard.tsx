import { CheckCircle, Database, Loader2, XCircle } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import type { SchemaInfo, SchemaStatement } from '@/api/diagnostics';
import { fmtTime } from '@/lib/mesFormat';

const Statements = ({ title, list }: { title: string; list: SchemaStatement[] }) => (
    <details className="rounded border p-2" open={list.length <= 3}>
        <summary className="cursor-pointer text-sm font-medium">{title}</summary>
        <ul className="mt-2 space-y-2">
            {list.map((s, i) => (
                <li key={i} className="space-y-0.5 text-xs">
                    <div className="break-all font-mono text-muted-foreground">{s.statement}</div>
                    <div className="text-status-critical">{s.error}</div>
                    {s.reason && <div>{s.reason}</div>}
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
    return (
        <div className={`rounded-md border bg-card p-4 space-y-3 ${ok ? '' : 'border-status-critical'}`}>
            <div className="flex items-center gap-2 text-sm font-semibold text-muted-foreground">
                <Database size={16} /> <span>{t('diagnosticsPage.schema.title')}</span>
            </div>
            <div className="flex items-start gap-2 text-sm">
                {ok ? <CheckCircle size={16} className="mt-0.5 shrink-0 text-status-good" />
                    : schema.state === 'migrating' ? <Loader2 size={16} className="mt-0.5 shrink-0 animate-spin" />
                        : <XCircle size={16} className="mt-0.5 shrink-0 text-status-critical" />}
                <div className="space-y-1">
                    <div className="font-medium">{t(`diagnosticsPage.schema.state_${schema.state}`)}</div>
                    {schema.reason && <div className="text-muted-foreground">{schema.reason}</div>}
                    {schema.state === 'incomplete' && <div>{t('diagnosticsPage.schema.what_to_do')}</div>}
                    {schema.next_attempt && <div className="text-xs text-muted-foreground">{t('diagnosticsPage.schema.next_attempt', { at: fmtTime(schema.next_attempt) })}</div>}
                    {last && <div className="text-xs text-muted-foreground">{t('diagnosticsPage.schema.last_run', { version: last.version, at: fmtTime(last.started_at) })}</div>}
                </div>
            </div>
            {schema.failed.length > 0 && <Statements title={t('diagnosticsPage.schema.failed', { n: schema.failed.length })} list={schema.failed} />}
            {schema.warnings.length > 0 && <Statements title={t('diagnosticsPage.schema.warnings', { n: schema.warnings.length })} list={schema.warnings} />}
            {schema.background.length > 0 && (
                <div className="space-y-1 text-sm">
                    <div className="font-medium">{t('diagnosticsPage.schema.background')}</div>
                    {schema.background.map((j) => (
                        <div key={j.name} className="flex flex-wrap justify-between gap-x-4 text-xs">
                            <span>{j.name}</span>
                            <span className={j.state === 'failed' ? 'text-status-critical' : 'text-muted-foreground'}>
                                {t(`diagnosticsPage.schema.job_${j.state}`)}{j.detail ? ` — ${j.detail}` : ''}{j.error ? ` — ${j.error}` : ''}
                            </span>
                        </div>
                    ))}
                </div>
            )}
        </div>
    );
};

export default SchemaCard;
