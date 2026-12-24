import { useQuery } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle, CircleHelp, XCircle } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import { diagnosticsApi, SelfCheckLevel, SelfCheckStatus } from '@/api/diagnostics';

const REFRESH_INTERVAL = 30_000;

const LevelIcon = ({ level }: { level: SelfCheckLevel }) => {
    if (level === 'ok') return <CheckCircle size={14} className="shrink-0 text-status-good" />;
    if (level === 'warning') return <AlertTriangle size={14} className="shrink-0 text-status-warning" />;
    if (level === 'critical') return <XCircle size={14} className="shrink-0 text-status-critical" />;
    return <CircleHelp size={14} className="shrink-0 text-muted-foreground" />;
};

/**
 * What the server found wrong with itself (internal/selfcheck): the same
 * problems the operators are notified of. Global administrators only.
 */
export const SelfCheckSection = () => {
    const { t, i18n } = useTranslation();
    const { data } = useQuery({
        queryKey: ['system-problems'],
        queryFn: diagnosticsApi.problems,
        refetchInterval: REFRESH_INTERVAL,
    });
    if (!data || data.checks.length === 0) return null;

    const when = (iso: string) => new Date(iso).toLocaleString(i18n.language);
    // "disk:/backups" is the disk of /backups.
    const name = (key: string) => {
        const [kind, ...rest] = key.split(':');
        return [t(`diagnosticsPage.selfcheck.${kind}`, { defaultValue: kind }), rest.join(':')].filter(Boolean).join(' ');
    };
    const bad = (c: SelfCheckStatus) => c.level === 'warning' || c.level === 'critical';

    return (
        <div className="space-y-2">
            <h3 className="text-sm font-semibold text-muted-foreground">{t('diagnosticsPage.selfcheck.title')}</h3>
            <div className="rounded-md border bg-card p-4 space-y-3 text-sm">
                <p className="text-xs text-muted-foreground">{t('diagnosticsPage.selfcheck.subtitle')}</p>
                <ul className="grid gap-x-8 gap-y-2 md:grid-cols-2">
                    {data.checks.map((c) => (
                        <li key={c.key} className="flex items-center gap-2">
                            <LevelIcon level={c.level} />
                            <span className={bad(c) ? 'font-medium' : undefined}>{name(c.key)}</span>
                            <span className="ml-auto text-right text-xs text-muted-foreground">
                                {[
                                    c.level === 'unknown' ? t('diagnosticsPage.selfcheck.unknown') : c.value,
                                    c.since && t('diagnosticsPage.selfcheck.since', { when: when(c.since) }),
                                ].filter(Boolean).join(' — ')}
                            </span>
                        </li>
                    ))}
                </ul>
                {data.recent.length > 0 && (
                    <div className="border-t pt-3 space-y-1">
                        <p className="text-xs font-medium text-muted-foreground">{t('diagnosticsPage.selfcheck.recent')}</p>
                        {data.recent.map((p) => (
                            <div key={p.key + p.started_at} className="flex justify-between gap-4 text-xs">
                                <span>{name(p.key)}{p.value && ` (${p.value})`}</span>
                                <span className="text-right text-muted-foreground">
                                    {when(p.started_at)} – {p.resolved_at && when(p.resolved_at)}
                                </span>
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </div>
    );
};
