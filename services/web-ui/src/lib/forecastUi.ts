import i18n from '@/i18n';
import type { ForecastKind, ForecastRisk, ForecastScope, ForecastStatus, HealthLevel, RiskLikelihood } from '@/api/forecast';
import type { StatusTone } from '@/lib/status';

/** Shared by the forecast page, the tag's Forecast tab and the settings form. */
export const FORECAST_KINDS: ForecastKind[] = ['auto', 'process', 'cyclic', 'degradation', 'counter', 'state'];
export const MAX_HORIZON_HOURS = 24 * 30;

/**
 * The status as shown: a reliable forecast of a signal with nothing more to
 * predict than "it stays where it is" is shown as stable.
 */
export type ShownStatus = ForecastStatus | 'stable';
export const shownStatus = (status: ForecastStatus, stable?: boolean): ShownStatus =>
    (status === 'ok' && stable ? 'stable' : status);

export const forecastProfileKey = (scope: ForecastScope, id: number) => ['forecast-profile', scope, id];
export const tagForecastKey = (tagId: number) => ['tag-forecast', tagId];

/** Only a limit that is about to be crossed takes a colour. */
export const RISK_TONE: Record<RiskLikelihood, StatusTone> = {
    almost_certain: 'critical', likely: 'warning', possible: 'neutral', trend: 'neutral',
};

/** A rule likely or almost certain to trip within the horizon. */
export const isSerious = (r: ForecastRisk) => r.likelihood === 'likely' || r.likelihood === 'almost_certain';

export const HEALTH_TONE: Record<HealthLevel, StatusTone> = {
    good: 'neutral', watch: 'warning', critical: 'critical', unknown: 'neutral',
};

/** The gateway that holds the calculated tags has a technical name: people read its own. */
export const gatewayText = (name: string) => (name === 'calculated' ? i18n.t('gatewaysPage.calculated_name') : name);

/** "h" for a state's hours on, the tag's unit for a counter. */
export const totalUnit = (kind: ForecastKind | undefined, unit?: string) => (kind === 'state' ? 'h' : (unit ?? ''));
