import api from './client';

/** What sort of signal a tag is; decides how it is forecast (docs/modules/FORECASTING.md). */
export type ForecastKind = 'auto' | 'process' | 'cyclic' | 'degradation' | 'counter' | 'state';

/**
 * ok: beat repeating the last value on the known history, shown.
 * unreliable: made, but did not beat it, so not drawn.
 * learning: not enough history yet. disabled: switched off by a profile.
 * error: no engine could forecast it. pending: never forecast yet.
 */
export type ForecastStatus = 'ok' | 'unreliable' | 'learning' | 'disabled' | 'error' | 'pending';

export interface ForecastPoint {
    t: string;
    q10: number | null;
    q50: number | null;
    q90: number | null;
}

/**
 * An alarm rule the forecast may trip. almost_certain: even the optimistic
 * edge of the band crosses (~90%); likely: the median does; possible: only the
 * pessimistic edge; trend: a slow drift reaches it after the horizon (the
 * remaining useful life — an extrapolation, not a forecast).
 */
export type RiskLikelihood = 'almost_certain' | 'likely' | 'possible' | 'trend';

export interface ForecastRisk {
    rule_id: number;
    type: 'high' | 'high_high' | 'low' | 'low_low' | 'bool_true' | 'bool_false';
    threshold: number;
    severity?: string;
    message?: string;
    likelihood: RiskLikelihood;
    at: string;
    extrapolated?: boolean;
}

/** The values that arrived, against the previous forecast's band. */
export interface ForecastAnomaly {
    checked: number;
    outside: number;
    at?: string;
    value?: number;
    low?: number;
    high?: number;
    expected?: number;
}

/**
 * A counter's total by the end of a period (in its unit), or a state's hours
 * on: so_far is measured, the rest is the forecast. extrapolated: the period
 * ends past the horizon, so the rest follows the forecast's rate.
 */
export interface PeriodTotal {
    period: 'shift' | 'day' | 'month';
    /** The shift's name. */
    name?: string;
    start: string;
    end: string;
    so_far: number;
    q10: number;
    q50: number;
    q90: number;
    extrapolated?: boolean;
}

export interface ForecastSettings {
    enabled: boolean;
    kind: ForecastKind;
    horizon_hours: number;
    context_days: number;
}

export interface TagForecast {
    tag_id: number;
    status: ForecastStatus;
    reason?: string;
    kind?: ForecastKind;
    engine?: string;
    model?: string;
    step_seconds?: number;
    generated_at?: string;
    /** 1 − error / error of repeating the last value, on the known history. */
    skill?: number;
    /** Share of the true values inside the band (ideal ≈ 0.8). */
    coverage?: number;
    points: ForecastPoint[];
    settings: ForecastSettings;
    risks: ForecastRisk[];
    anomaly?: ForecastAnomaly;
    periods: PeriodTotal[];
    /** Status ok because the signal has nothing more to predict than "it stays around where it is". */
    stable?: boolean;
}

export type ForecastScope = 'org' | 'site' | 'area' | 'gateway' | 'tag';

/** A level's own profile: an absent field inherits from the level above. */
export type ForecastProfileSettings = Partial<ForecastSettings>;

export interface ForecastProfile {
    scope: ForecastScope;
    scope_id: number;
    settings: ForecastProfileSettings;
    inherited: ForecastSettings;
    effective: ForecastSettings;
}

export const forecastApi = {
    getTagForecast: async (tagId: number): Promise<TagForecast> => {
        const data = (await api.get(`/tags/${tagId}/forecast`)).data as TagForecast;
        return { ...data, points: data.points ?? [], risks: data.risks ?? [], periods: data.periods ?? [] };
    },
    /** Forecast the tag now (admin) and return the result. */
    refresh: async (tagId: number): Promise<TagForecast> => {
        const data = (await api.post(`/tags/${tagId}/forecast/refresh`)).data as TagForecast;
        return { ...data, points: data.points ?? [], risks: data.risks ?? [], periods: data.periods ?? [] };
    },
    getProfile: async (scope: ForecastScope, scopeId: number): Promise<ForecastProfile> =>
        (await api.get('/forecast/profiles', { params: { scope, scope_id: scopeId } })).data,
    /** Empty settings remove the level's profile: it inherits everything again. */
    putProfile: async (scope: ForecastScope, scopeId: number, settings: ForecastProfileSettings): Promise<ForecastProfile> =>
        (await api.put('/forecast/profiles', { scope, scope_id: scopeId, settings })).data,
    /** The organization's levels that set something of their own. */
    customProfiles: async (): Promise<{ scope: ForecastScope; scope_id: number; settings: ForecastProfileSettings }[]> =>
        ((await api.get('/forecast/profiles/custom')).data?.profiles ?? []),
};

export interface ForecastOverviewTag {
    tag_id: number;
    alias: string;
    unit?: string;
    data_type: string;
    gateway_id: number;
    gateway_name: string;
    area_id: number;
    area_name: string;
    site_id: number;
    site_name: string;
    status: ForecastStatus;
    reason?: string;
    kind?: ForecastKind;
    engine?: string;
    skill?: number;
    coverage?: number;
    generated_at?: string;
    horizon_hours: number;
    /** The forecast at its last step: where the tag is expected to be. */
    end?: ForecastPoint;
    /** Alarm rules the forecast may trip, soonest first. */
    risks?: ForecastRisk[];
    anomaly?: ForecastAnomaly;
    /** Counters and states: totals by the end of the shift, the day, the month. */
    periods?: PeriodTotal[];
    /** Status ok as "it stays around where it is". */
    stable?: boolean;
}

export interface ForecastOverview {
    /** Engines the server forecasts with, statistical first. */
    engines: string[];
    summary: Partial<Record<ForecastStatus | 'total' | 'at_risk' | 'anomalous' | 'stable', number>>;
    tags: ForecastOverviewTag[];
}

export const forecastOverviewApi = {
    get: async (): Promise<ForecastOverview> => {
        const d = (await api.get('/forecast/overview')).data as ForecastOverview;
        return { engines: d.engines ?? [], summary: d.summary ?? {}, tags: d.tags ?? [] };
    },
};

export interface AssetMember {
    tag_id: number;
    alias: string;
    status: ForecastStatus;
    risks?: ForecastRisk[];
    anomaly?: ForecastAnomaly;
    unit?: string;
    data_type: string;
    gateway_name: string;
    kind?: ForecastKind;
}

export interface AssetIssue {
    tag_id: number;
    alias: string;
    kind: 'risk' | 'anomaly';
    points: number;
    risk?: ForecastRisk;
    outside?: number;
    checked?: number;
}

export type HealthLevel = 'good' | 'watch' | 'critical' | 'unknown';

export interface AssetHealth {
    /** 0–100; null when no member has a reliable forecast. */
    score: number | null;
    level: HealthLevel;
    issues: AssetIssue[];
    known: number;
    members: number;
}

export interface Asset {
    id: number;
    name: string;
    description: string;
    state_tag_id: number | null;
    state_alias?: string;
    /** Where the machine is and what it is: they place its tags in the
     *  Unified Namespace, uns/{org}/{site}/{area}/{line}/{machine}/… */
    area_id?: number | null;
    line?: string;
    equipment_type?: string;
    members: AssetMember[];
    health: AssetHealth;
    updated_at: string;
    /** The machine's own fields (docs/modules/CUSTOM_FIELDS.md). */
    custom?: Record<string, unknown>;
}

export interface AssetInput {
    name: string;
    description: string;
    state_tag_id: number | null;
    tag_ids: number[];
    /** Left out, a new machine goes to its first tag's area, and an edit
     *  keeps the area it has. */
    area_id?: number | null;
    line?: string;
    equipment_type?: string;
    custom?: Record<string, unknown>;
}

/** Machines: tags grouped per machine, with a health from their forecasts. */
export const assetsApi = {
    list: async (): Promise<Asset[]> => ((await api.get('/forecast/assets')).data?.assets ?? []) as Asset[],
    create: async (a: AssetInput): Promise<Asset> => (await api.post('/forecast/assets', a)).data,
    update: async (id: number, a: AssetInput): Promise<Asset> => (await api.put(`/forecast/assets/${id}`, a)).data,
    remove: async (id: number): Promise<void> => { await api.delete(`/forecast/assets/${id}`); },
    /** One machine per gateway that has none yet. */
    fromGateways: async (): Promise<{ created: number }> => (await api.post('/forecast/assets/from-gateways')).data,
};

export interface Band {
    q10: number;
    q50: number;
    q90: number;
}

/**
 * An OEE profile's OEE expected by the end of the shift (or the day), from
 * what the line did so far, as on the OEE page, and the forecasts of its run,
 * pieces and good-pieces tags for the rest. missing: inputs without a reliable
 * forecast; planned_time when none of the period is planned.
 */
export interface OEEForecast {
    profile_id: number;
    name: string;
    target_oee: number;
    period?: 'shift' | 'day';
    period_name?: string;
    start?: string;
    end?: string;
    oee?: Band;
    availability?: Band;
    performance?: Band;
    quality?: Band;
    produced?: Band;
    good?: Band;
    run_hours?: Band;
    /** The planned production time of the whole period. */
    planned_hours?: number;
    missing: ('run_time' | 'produced' | 'good' | 'planned_time')[];
    extrapolated?: boolean;
}

export const oeeForecastApi = {
    list: async (): Promise<OEEForecast[]> => ((await api.get('/forecast/oee')).data?.profiles ?? []) as OEEForecast[],
};
