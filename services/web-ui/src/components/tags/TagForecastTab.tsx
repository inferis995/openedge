import { Link } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { RefreshCw } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import { forecastApi, type ForecastStatus, type TagForecast } from '@/api/forecast';
import { ForecastProfileForm } from '@/components/forecast/ForecastProfileForm';
import { ForecastAnomalyNote, ForecastRiskList } from '@/components/forecast/ForecastRisks';
import { PeriodTotalsList } from '@/components/forecast/PeriodTotals';
import { forecastProfileKey, shownStatus, tagForecastKey, type ShownStatus } from '@/lib/forecastUi';
import type { StatusTone } from '@/lib/status';
import { timeAgo } from '@/lib/relativeTime';
import { showApiError } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';

const STATUS_TONE: Record<ShownStatus, StatusTone> = {
    ok: 'good', stable: 'good', unreliable: 'neutral', learning: 'neutral', pending: 'info', disabled: 'neutral', error: 'critical',
};

/**
 * The tag's forecast: what it is now (kind found, engine, how it did on the
 * known history) and the tag's own settings, each of which can be left to
 * inherit from the gateway, area, site or organization.
 */
export function TagForecastTab({ tagId, unit, sticky = true }: { tagId: number; unit?: string; sticky?: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data: forecast } = useQuery({
        queryKey: tagForecastKey(tagId),
        queryFn: () => forecastApi.getTagForecast(tagId),
        refetchInterval: 60_000,
    });
    const { data: profile } = useQuery({
        queryKey: forecastProfileKey('tag', tagId),
        queryFn: () => forecastApi.getProfile('tag', tagId),
    });

    const refresh = async (quiet = false) => {
        const fc = await forecastApi.refresh(tagId);
        qc.setQueryData(tagForecastKey(tagId), fc);
        await qc.invalidateQueries({ queryKey: ['trend-forecasts'] });
        await qc.invalidateQueries({ queryKey: ['forecast-overview'] });
        if (!quiet) toast.success(t('forecast.refreshed'));
    };

    return (
        <div className="space-y-5">
            <ForecastStatusCard forecast={forecast} unit={unit} />
            <section className="flex flex-col gap-3 border-t pt-4 sm:flex-row sm:items-center sm:justify-between">
                <div className="space-y-1">
                    <h3 className="text-sm font-semibold">{t('outlook.tag_title')}</h3>
                    <p className="text-xs text-muted-foreground">{t('outlook.tag_hint')}</p>
                </div>
                <Button variant="outline" size="sm" className="shrink-0 self-start sm:self-auto" asChild>
                    <Link to={`/forecasts?ask=1&tag=${tagId}`}>{t('outlook.ask')}</Link>
                </Button>
            </section>
            <section className={sticky ? 'contents' : 'space-y-4 border-t pt-4'}>
                <div className={sticky ? 'space-y-1 border-t pt-4' : 'space-y-1'}>
                    <h3 className="text-sm font-semibold">{t('forecast.settings_title')}</h3>
                    <p className="text-xs text-muted-foreground">{t('forecast.inherit_hint')}</p>
                </div>
                {profile ? (
                    <ForecastProfileForm key={JSON.stringify(profile.settings)} scope="tag" scopeId={tagId}
                        profile={profile} canEdit={isAdmin()} sticky={sticky}
                        // Show the result of the new settings straight away.
                        onSaved={() => refresh(true).catch(() => undefined)}
                        extraActions={(busy, setBusy) => (
                            <Button variant="outline" disabled={busy} onClick={async () => {
                                setBusy(true);
                                try { await refresh(); } catch (e) { showApiError(e, t('forecast.failed')); } finally { setBusy(false); }
                            }}>
                                <RefreshCw size={16} aria-hidden className={busy ? 'animate-spin' : undefined} /> {t('forecast.refresh')}
                            </Button>
                        )} />
                ) : <Skeleton className="h-16 w-full" />}
            </section>
        </div>
    );
}

const pct = (x: number | undefined) => (x === undefined ? undefined : `${Math.round(x * 100)}%`);

/** Where the tag's forecast stands, and how it did on the known history. */
export function ForecastStatusCard({ forecast, unit }: { forecast?: TagForecast; unit?: string }) {
    const { t, i18n } = useTranslation();
    const status: ForecastStatus = forecast?.status ?? 'pending';
    const shown = shownStatus(status, forecast?.stable);
    const engine = forecast?.engine ? t(`forecast.engine_${forecast.engine}`, { defaultValue: forecast.engine }) : undefined;
    return (
        <section className="space-y-3">
            <div className="flex flex-wrap items-center gap-3">
                <h3 className="text-sm font-semibold">{t('forecast.status_title')}</h3>
                <StatusBadge tone={STATUS_TONE[shown]}>{t(`forecast.status_${shown}`)}</StatusBadge>
            </div>
            <p className="max-w-prose text-sm text-muted-foreground">{t(`forecast.desc_${shown}`)}</p>
            {forecast && (status === 'ok' || status === 'unreliable') && (
                <DetailList columns={2}>
                    <DetailItem label={t('forecast.kind_detected')}>{forecast.kind && t(`forecast.kind_${forecast.kind}`)}</DetailItem>
                    <DetailItem label={t('forecast.engine')}>{engine && <span className="first-letter:uppercase inline-block">{engine}{forecast.model ? ` (${forecast.model})` : ''}</span>}</DetailItem>
                    <DetailItem label={t('forecast.skill')}>{pct(forecast.skill)}</DetailItem>
                    <DetailItem label={t('forecast.coverage')}>{pct(forecast.coverage)}</DetailItem>
                    <DetailItem label={t('forecast.generated')}>{forecast.generated_at && timeAgo(Date.parse(forecast.generated_at), i18n.language)}</DetailItem>
                </DetailList>
            )}
            {status === 'ok' && forecast && (
                <div className="space-y-2 pt-2">
                    <h4 className="text-sm font-semibold">{t('forecast.risks_title')}</h4>
                    {forecast.risks.length > 0
                        ? <ForecastRiskList risks={forecast.risks} unit={unit} />
                        : <p className="text-sm text-muted-foreground">{t('forecast.risks_none')}</p>}
                    <ForecastAnomalyNote anomaly={forecast.anomaly} unit={unit} />
                </div>
            )}
            {status === 'ok' && forecast && forecast.periods.length > 0 && (
                <div className="space-y-2 pt-2">
                    <h4 className="text-sm font-semibold">
                        {t(forecast.kind === 'state' ? 'forecast.periods_title_state' : 'forecast.periods_title')}
                    </h4>
                    <PeriodTotalsList periods={forecast.periods} kind={forecast.kind} unit={unit} />
                </div>
            )}
        </section>
    );
}
