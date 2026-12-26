import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { diagnosticsApi, type SelfCheckLevel, type SelfCheckStatus } from '@/api/diagnostics';
import { ErrorState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Section } from '@/components/verticals/kit';
import i18n from '@/i18n';
import { when } from '@/lib/backup';
import type { StatusTone } from '@/lib/status';

const REFRESH_INTERVAL = 30_000;

const TONES: Record<SelfCheckLevel, StatusTone> = { ok: 'good', warning: 'warning', critical: 'critical', unknown: 'neutral' };
const WORST_FIRST: SelfCheckLevel[] = ['critical', 'warning', 'unknown', 'ok'];

const bad = (c: SelfCheckStatus) => c.level === 'warning' || c.level === 'critical';
/** What the server measured, in the reader's own time and decimals; "-" is its way to say nothing. */
const local = (value: string) => {
    if (value === '-') return '';
    // "2026-01-31 03:00 UTC": the time of the last backup.
    const at = /^(\d{4}-\d\d-\d\d) (\d\d:\d\d) UTC$/.exec(value);
    if (at) return when(`${at[1]}T${at[2]}:00Z`);
    return value.replace(/\d+\.\d+(?= GB)/, (n) => Number(n).toLocaleString(i18n.language, { minimumFractionDigits: 1 }));
};

/**
 * What the server found wrong with itself (internal/selfcheck): the same
 * problems the operators are notified of. Global administrators only.
 */
export const SelfCheckSection = () => {
    const { t } = useTranslation();
    const { data, isError, error, refetch } = useQuery({
        queryKey: ['system-problems'],
        queryFn: diagnosticsApi.problems,
        refetchInterval: REFRESH_INTERVAL,
    });
    if (!data) {
        return isError ? <ErrorState title={t('diagnosticsPage.selfcheck.load_failed')} error={error} onRetry={() => void refetch()} /> : null;
    }
    if (data.checks.length === 0) return null;

    const kindOf = (key: string) => key.split(':')[0];
    // "disk:/backups" is the disk of /backups.
    const name = (key: string) => {
        const [kind, ...rest] = key.split(':');
        return [t(`diagnosticsPage.selfcheck.${kind}`, { defaultValue: kind }), rest.join(':')].filter(Boolean).join(' ');
    };
    const checks = [...data.checks].sort((a, b) => WORST_FIRST.indexOf(a.level) - WORST_FIRST.indexOf(b.level));
    const problems = checks.filter(bad).length;

    return (
        <Section title={t('diagnosticsPage.selfcheck.title')} description={t('diagnosticsPage.selfcheck.subtitle')}
            actions={
                <StatusBadge tone={checks.some((c) => c.level === 'critical') ? 'critical' : problems > 0 ? 'warning' : 'good'}>
                    {problems > 0 ? t('diagnosticsPage.selfcheck.problems', { count: problems }) : t('diagnosticsPage.selfcheck.all_ok')}
                </StatusBadge>
            }>
            <div className="rounded-lg border bg-card text-sm">
                <ul className="divide-y">
                    {checks.map((c) => (
                        <li key={c.key} className="flex items-start justify-between gap-4 px-4 py-2.5">
                            <div className="min-w-0">
                                <div className={bad(c) ? 'font-semibold' : undefined}>{name(c.key)}</div>
                                {bad(c) && (
                                    <div className="text-xs text-muted-foreground">
                                        {t(`diagnosticsPage.selfcheck.effect_${kindOf(c.key)}`, { defaultValue: '' })}
                                    </div>
                                )}
                            </div>
                            <div className="flex shrink-0 flex-col items-end gap-0.5 text-right sm:flex-row-reverse sm:items-center sm:gap-4">
                                <StatusBadge tone={TONES[c.level]} className="sm:min-w-28 sm:justify-start">
                                    {t(c.level === 'unknown' ? 'diagnosticsPage.selfcheck.unknown' : `diagnosticsPage.selfcheck.level_${c.level}`)}
                                </StatusBadge>
                                <span className="text-xs text-muted-foreground">
                                    {[
                                        c.level === 'unknown' ? '' : local(c.value),
                                        c.since && t('diagnosticsPage.selfcheck.since', { when: when(c.since) }),
                                    ].filter(Boolean).join(', ')}
                                </span>
                            </div>
                        </li>
                    ))}
                </ul>
                {data.recent.length > 0 && (
                    <div className="border-t bg-muted/30 px-4 py-3">
                        <h3 className="text-sm font-semibold">{t('diagnosticsPage.selfcheck.recent')}</h3>
                        <ul className="mt-1 space-y-1">
                            {data.recent.map((p) => (
                                <li key={p.key + p.started_at} className="flex flex-wrap justify-between gap-x-4 text-xs">
                                    <span>{name(p.key)}{local(p.value) && ` (${local(p.value)})`}</span>
                                    <span className="text-muted-foreground">
                                        {p.resolved_at
                                            ? t('diagnosticsPage.selfcheck.from_to', { from: when(p.started_at), to: when(p.resolved_at) })
                                            : when(p.started_at)}
                                    </span>
                                </li>
                            ))}
                        </ul>
                    </div>
                )}
            </div>
        </Section>
    );
};
