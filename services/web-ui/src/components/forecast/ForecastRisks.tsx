import { useTranslation } from 'react-i18next';
import { AlertTriangle } from '@/components/icons';
import { StatusBadge } from '@/components/ui/status-badge';
import type { ForecastAnomaly, ForecastRisk } from '@/api/forecast';
import { RISK_TONE } from '@/lib/forecastUi';
import { formatLiveValue } from '@/lib/format';

function when(at: string, lang: string) {
    const d = new Date(at);
    return Number.isNaN(d.getTime()) ? '—' : d.toLocaleString(lang, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
}

/** One line per alarm rule the forecast may trip: which limit, how likely, when. */
export function ForecastRiskList({ risks, unit, compact = false }: { risks: ForecastRisk[]; unit?: string; compact?: boolean }) {
    const { t, i18n } = useTranslation();
    if (risks.length === 0) return null;
    return (
        <ul className="space-y-2">
            {risks.map(r => (
                <li key={r.rule_id} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-sm">
                    <StatusBadge tone={RISK_TONE[r.likelihood]}>{t(`forecast.risk_${r.likelihood}`)}</StatusBadge>
                    <span className="min-w-0">
                        {t(`forecast.limit_${r.type}`)}
                        {r.type.startsWith('bool') ? '' : ` ${formatLiveValue(r.threshold, undefined, i18n.language)}${unit ? ` ${unit}` : ''}`}
                    </span>
                    <span className="text-muted-foreground">
                        {t(r.extrapolated ? 'forecast.risk_at_trend' : 'forecast.risk_at', { when: when(r.at, i18n.language) })}
                    </span>
                    {!compact && r.message && <span className="w-full text-xs text-muted-foreground">{r.message}</span>}
                </li>
            ))}
        </ul>
    );
}

/** Whether the values that arrived stayed inside what was forecast. */
export function ForecastAnomalyNote({ anomaly, unit }: { anomaly?: ForecastAnomaly; unit?: string }) {
    const { t, i18n } = useTranslation();
    if (!anomaly) return null;
    const fmt = (v?: number) => (v === undefined ? '—' : formatLiveValue(v, undefined, i18n.language));
    if (anomaly.outside === 0) return <p className="text-sm text-muted-foreground">{t('forecast.anomaly_none', { count: anomaly.checked })}</p>;
    return (
        <p className="flex items-start gap-2 text-sm">
            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden />
            <span>
                {t('forecast.anomaly_found', { outside: anomaly.outside, checked: anomaly.checked })}{' '}
                {anomaly.at && t('forecast.anomaly_last', {
                    when: when(anomaly.at, i18n.language),
                    value: `${fmt(anomaly.value)}${unit ? ` ${unit}` : ''}`,
                    low: fmt(anomaly.low), high: fmt(anomaly.high),
                })}
            </span>
        </p>
    );
}
