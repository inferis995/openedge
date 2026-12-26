import api from './client';

// The Energia pack (internal/energy, docs/modules/ENERGY.md): meter tree and
// balance, carriers and factors, tariffs, EnPIs and baselines (ISO 50006),
// CO₂, the quarter-hour peak forecast. Every route answers 403
// module_disabled for an organization without the module.

export type CarrierKey = 'electricity' | 'natural_gas' | 'water' | 'heat' | 'compressed_air' | 'steam';
export type MeterKind = 'general' | 'sub' | 'virtual';
export type MeterMode = 'counter' | 'power';

export interface Carrier {
    key: CarrierKey;
    it: string;
    en: string;
    unit: string;
}

export interface Meter {
    id: number;
    org_id?: number;
    site_id: number;
    area_id: number | null;
    parent_id: number | null;
    name: string;
    code: string;
    kind: MeterKind;
    carrier: CarrierKey;
    tag_id: number | null;
    mode: MeterMode;
    multiplier: number;
    power_tag_id: number | null;
    cost_center: string;
    contracted_kw: number | null;
    peak_threshold_kw: number | null;
    enabled: boolean;
    notes: string;
}

export interface Conversion {
    quantity: number;
    kwh: number;
    primary_kwh: number;
    tep: number;
    co2_location: number;
    co2_market: number;
}

/** For how much of the time gone by a figure is known, 0 to 1; null when there was nothing to measure. */
export interface Coverage {
    known_hours: number;
    period_hours: number;
    coverage: number | null;
}

export interface Amount extends Conversion, Coverage {
    cost: number;
    by_band?: Record<string, number>;
    cost_by_band?: Record<string, number>;
    days: number;
}

export interface BalanceNode {
    meter: Meter;
    amount: Amount;
    children?: BalanceNode[];
    unmetered?: Amount;
    unmetered_pct?: number | null;
}

export interface Balance {
    period: { from: string; to: string };
    site_id?: number;
    roots: BalanceNode[];
    by_carrier: Record<string, Amount>;
    cost_centers: Record<string, Record<string, Amount>>;
    bands: string[] | null;
    totals: Amount;
}

export interface DayCarrier extends Coverage {
    day: string;
    carrier: CarrierKey;
    quantity: number;
    kwh: number;
    cost: number;
    co2_location_kg: number;
}

export interface Dashboard {
    balance: Balance;
    days: DayCarrier[];
}

export interface Factor {
    id?: number;
    org_id: number | null;
    carrier: CarrierKey;
    year: number;
    kwh_per_unit: number;
    primary_factor: number;
    tep_per_unit: number;
    co2_location_kg: number;
    co2_market_kg?: number | null;
    scope: number;
    source: string;
}

export interface Tariff {
    id?: number;
    site_id: number | null;
    name: string;
    carrier: CarrierKey;
    calendar: string;
    valid_from: string;
    valid_to: string;
    prices: Record<string, number>;
    fixed_per_unit: number;
    currency: string;
}

export type VariableSource = 'manual' | 'tag' | 'hdd' | 'cdd';

export interface Variable {
    id?: number;
    name: string;
    unit: string;
    source: VariableSource;
    tag_id: number | null;
    aggregate: string;
    base_temp: number | null;
}

export interface EnPI {
    id?: number;
    name: string;
    description: string;
    meter_ids: number[];
    variable_id: number | null;
    unit: string;
    baseline_id: number | null;
}

export interface Model {
    intercept: number;
    coef: number[];
    r2: number;
    adj_r2: number;
    rmse: number;
    cv_rmse: number;
    n: number;
    mean_y: number;
}

export interface Baseline {
    id?: number;
    name: string;
    meter_ids: number[];
    variable_ids: number[];
    train_from: string;
    train_to: string;
    report_from: string;
    model?: Model | null;
    accepted?: boolean;
    reason?: string;
}

export interface CusumPoint {
    day: string;
    actual: number;
    expected: number;
    deviation: number;
    deviation_pct: number | null;
    cusum: number;
}

export interface CusumReport {
    baseline: Baseline;
    unit: string;
    points: CusumPoint[];
    actual: number;
    expected: number;
    savings: number;
    savings_pct: number | null;
    /** Days left out: their energy, or a variable, is not known. */
    skipped_days: number;
}

export interface EnPIPoint extends Coverage {
    day: string;
    energy: number;
    variable?: number;
    value: number | null;
    expected?: number;
}

export interface EnPIReport extends Coverage {
    enpi: EnPI;
    energy_unit: string;
    points: EnPIPoint[];
    energy: number;
    value: number | null;
    baseline_value?: number;
    improvement_pct?: number;
}

export interface QuarterForecast {
    start: string;
    end: string;
    elapsed_s: number;
    energy_kwh: number;
    average_kw: number;
    current_kw: number;
    forecast_kw: number;
    has_data: boolean;
}

export interface PeakForecast {
    meter_id: number;
    meter: string;
    site_id: number;
    threshold_kw: number;
    contracted_kw: number | null;
    forecast: QuarterForecast;
    over_threshold: boolean;
    alarm_event_id?: number | null;
}

export interface Peak {
    meter_id: number;
    meter: string;
    quarter_start: string;
    average_kw: number;
    max_forecast_kw: number;
    threshold_kw: number | null;
    exceeded: boolean;
}

export interface CO2Row extends Coverage {
    site_id: number;
    site: string;
    carrier: CarrierKey;
    unit: string;
    scope: number;
    quantity: number;
    kwh: number;
    primary_kwh: number;
    tep: number;
    co2_location_kg: number;
    co2_market_kg: number;
    source: string;
}

export interface CO2Inventory extends Coverage {
    rows: CO2Row[];
    scope1_t: number;
    scope2_location_t: number;
    scope2_market_t: number;
    kwh: number;
    primary_kwh: number;
    tep: number;
}

export interface EnergySettings {
    calendar: string;
    hdd_base: number;
    cdd_base: number;
    r2_min: number;
    cv_rmse_max: number;
    peak_enabled: boolean;
    peak_min_elapsed_s: number;
}

export interface EnergyMeta {
    carriers: Carrier[];
    preset_calendars: Record<string, { name: string; calendar: { bands: { key: string }[] } }>;
}

export interface ProfilePoint {
    start: string;
    quantity: number | null;
    average_kw: number | null;
    known_s: number;
}

export interface Period {
    from: string;
    to: string;
}

const q = (p?: Partial<Period> & { site_id?: number }) => {
    const params: Record<string, string | number> = {};
    if (p?.from) params.from = p.from;
    if (p?.to) params.to = p.to;
    if (p?.site_id) params.site_id = p.site_id;
    return params;
};

export const energyApi = {
    meta: async (): Promise<EnergyMeta> => (await api.get('/energy/meta')).data,
    settings: async (): Promise<EnergySettings> => (await api.get('/energy/settings')).data,
    saveSettings: async (s: EnergySettings): Promise<EnergySettings> => (await api.put('/energy/settings', s)).data,

    meters: async (): Promise<Meter[]> => (await api.get('/energy/meters')).data ?? [],
    saveMeter: async (m: Partial<Meter>): Promise<Meter> =>
        m.id ? (await api.put(`/energy/meters/${m.id}`, m)).data : (await api.post('/energy/meters', m)).data,
    deleteMeter: async (id: number): Promise<void> => { await api.delete(`/energy/meters/${id}`); },
    /** Without a day: today, where the meter is. */
    profile: async (id: number, day?: string): Promise<{ day: string; points: ProfilePoint[]; timezone: string }> =>
        (await api.get(`/energy/meters/${id}/profile`, { params: { day } })).data,

    balance: async (p: Period & { site_id?: number }): Promise<Balance> => (await api.get('/energy/balance', { params: q(p) })).data,
    dashboard: async (p: Period & { site_id?: number }): Promise<Dashboard> =>
        (await api.get('/energy/dashboard', { params: q(p) })).data,
    co2: async (p: Period): Promise<CO2Inventory> => (await api.get('/energy/co2', { params: q(p) })).data,
    co2Export: async (p: Period, format: 'csv' | 'xlsx'): Promise<Blob> =>
        (await api.get('/energy/co2/export', { params: { ...q(p), format }, responseType: 'blob' })).data,

    factors: async (): Promise<Factor[]> => (await api.get('/energy/factors')).data ?? [],
    saveFactor: async (f: Factor): Promise<Factor> => (await api.put('/energy/factors', f)).data,
    deleteFactor: async (id: number): Promise<void> => { await api.delete(`/energy/factors/${id}`); },

    tariffs: async (): Promise<Tariff[]> => (await api.get('/energy/tariffs')).data ?? [],
    saveTariff: async (t: Tariff): Promise<Tariff> =>
        t.id ? (await api.put(`/energy/tariffs/${t.id}`, t)).data : (await api.post('/energy/tariffs', t)).data,
    deleteTariff: async (id: number): Promise<void> => { await api.delete(`/energy/tariffs/${id}`); },

    variables: async (): Promise<Variable[]> => (await api.get('/energy/variables')).data ?? [],
    saveVariable: async (v: Variable): Promise<Variable> =>
        v.id ? (await api.put(`/energy/variables/${v.id}`, v)).data : (await api.post('/energy/variables', v)).data,
    deleteVariable: async (id: number): Promise<void> => { await api.delete(`/energy/variables/${id}`); },
    putValues: async (id: number, values: { day: string; value: number }[]): Promise<void> => {
        await api.put(`/energy/variables/${id}/values`, values);
    },

    enpis: async (): Promise<EnPI[]> => (await api.get('/energy/enpis')).data ?? [],
    saveEnPI: async (e: EnPI): Promise<EnPI> =>
        e.id ? (await api.put(`/energy/enpis/${e.id}`, e)).data : (await api.post('/energy/enpis', e)).data,
    deleteEnPI: async (id: number): Promise<void> => { await api.delete(`/energy/enpis/${id}`); },
    enpiSeries: async (id: number, p: Period): Promise<EnPIReport> =>
        (await api.get(`/energy/enpis/${id}/series`, { params: q(p) })).data,

    baselines: async (): Promise<Baseline[]> => (await api.get('/energy/baselines')).data ?? [],
    saveBaseline: async (b: Baseline): Promise<Baseline> =>
        b.id ? (await api.put(`/energy/baselines/${b.id}`, b)).data : (await api.post('/energy/baselines', b)).data,
    deleteBaseline: async (id: number): Promise<void> => { await api.delete(`/energy/baselines/${id}`); },
    cusum: async (id: number, p?: Partial<Period>): Promise<CusumReport> =>
        (await api.get(`/energy/baselines/${id}/cusum`, { params: q(p) })).data,

    forecast: async (): Promise<PeakForecast[]> => (await api.get('/energy/peaks/forecast')).data ?? [],
    peaks: async (p: Period, limit = 20): Promise<Peak[]> => (await api.get('/energy/peaks', { params: { ...q(p), limit } })).data ?? [],

    backfill: async (from: string, to: string): Promise<{ days: number; rows: number; meters: number; seconds: number }> =>
        (await api.post('/energy/backfill', { from, to }, { timeout: 300000 })).data,
};

// ---- pure helpers (tested) -------------------------------------------------

/** The first day of the month holding d, and of the next one: a period. */
export function monthPeriod(d: Date, offset = 0): Period {
    const from = new Date(Date.UTC(d.getFullYear(), d.getMonth() + offset, 1));
    const to = new Date(Date.UTC(d.getFullYear(), d.getMonth() + offset + 1, 1));
    return { from: from.toISOString().slice(0, 10), to: to.toISOString().slice(0, 10) };
}

/** A node and its children, flattened with their depth (the tree editor). */
export function flattenTree<T extends { id: number; parent_id: number | null; name: string }>(items: T[]): { item: T; depth: number }[] {
    const byParent = new Map<number | null, T[]>();
    const ids = new Set(items.map((i) => i.id));
    for (const it of items) {
        const p = it.parent_id !== null && ids.has(it.parent_id) ? it.parent_id : null;
        byParent.set(p, [...(byParent.get(p) ?? []), it]);
    }
    const out: { item: T; depth: number }[] = [];
    const seen = new Set<number>();
    const walk = (p: number | null, depth: number) => {
        const kids = [...(byParent.get(p) ?? [])].sort((a, b) => a.name.localeCompare(b.name));
        for (const k of kids) {
            if (seen.has(k.id)) continue;
            seen.add(k.id);
            out.push({ item: k, depth });
            walk(k.id, depth + 1);
        }
    };
    walk(null, 0);
    return out;
}

/** Sankey links of the balance: parent → child, parent → "non misurato". */
export function sankeyOf(roots: BalanceNode[], unmeteredLabel: string): { nodes: { name: string }[]; links: { source: string; target: string; value: number }[] } {
    const nodes = new Map<string, { name: string }>();
    const links: { source: string; target: string; value: number }[] = [];
    const name = (n: BalanceNode) => n.meter.name;
    const walk = (n: BalanceNode) => {
        nodes.set(name(n), { name: name(n) });
        for (const c of n.children ?? []) {
            nodes.set(name(c), { name: name(c) });
            if (c.amount.kwh > 0) links.push({ source: name(n), target: name(c), value: c.amount.kwh });
            walk(c);
        }
        if (n.unmetered && n.unmetered.kwh > 0) {
            const u = `${unmeteredLabel} (${name(n)})`;
            nodes.set(u, { name: u });
            links.push({ source: name(n), target: u, value: n.unmetered.kwh });
        }
    };
    roots.forEach(walk);
    return { nodes: [...nodes.values()], links };
}

/** Sums each band over the roots of one carrier. */
export function bandTotals(roots: BalanceNode[], carrier: CarrierKey): Record<string, number> {
    const out: Record<string, number> = {};
    for (const r of roots) {
        if (r.meter.carrier !== carrier) continue;
        for (const [k, v] of Object.entries(r.amount.by_band ?? {})) out[k] = (out[k] ?? 0) + v;
    }
    return out;
}

/** What the sub-meters do not account for, in % of their general meters, and for how much of the time all of them are known. */
export function unmeteredShare(roots: BalanceNode[]): { pct: number | null; coverage: number | null } {
    let total = 0;
    let rest = 0;
    let known = 0;
    let hours = 0;
    for (const r of roots) {
        if (!r.unmetered) continue;
        total += r.amount.kwh;
        rest += r.unmetered.kwh;
        known += r.unmetered.known_hours;
        hours += r.unmetered.period_hours;
    }
    return { pct: total > 0 ? (rest / total) * 100 : null, coverage: hours > 0 ? known / hours : null };
}

/** Downloads a blob under a file name. */
export function saveBlob(blob: Blob, name: string) {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    a.click();
    URL.revokeObjectURL(url);
}
