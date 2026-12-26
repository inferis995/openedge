import api from './client';

// Tenant energy billing (module tenant_billing, docs/modules/TENANT_BILLING.md):
// tenants, units, the Energia meters' billing options and readings, rules,
// tariffs and statements. A statement is an allocation, not an e-invoice.

export type Utility = 'electricity' | 'thermal' | 'cooling' | 'water' | 'gas';
export type Method = 'shares' | 'area' | 'consumption';
export type Cycle = 'monthly' | 'bimonthly' | 'quarterly' | 'custom';

export interface UtilityInfo { key: Utility; it: string; en: string; unit: string }

export interface Tenant {
    id?: number;
    site_id: number;
    name: string;
    vat_number: string;
    fiscal_code: string;
    contact_name: string;
    email: string;
    phone: string;
    address: string;
    contract_from: string;
    contract_to: string;
    billing_cycle: Cycle;
    notes: string;
    active: boolean;
    area_m2?: number;
}

export interface Unit { id?: number; site_id: number; tenant_id: number | null; name: string; floor: string; area_m2: number; notes: string }

export interface BillingMeter {
    meter_id: number;
    site_id: number;
    name: string;
    code: string;
    carrier: string;
    kind: string;
    mode: string;
    tag_id: number | null;
    multiplier: number;
    enabled: boolean;
    utility: Utility | '';
    rollover_at: number | null;
    configured: boolean;
}

export interface ManualReading { id?: number; meter_id: number; at: string; value: number; kind: 'reading' | 'replace_old' | 'replace_new'; note: string; by?: string }

export interface Share { tenant_id: number; pct: number }

export interface Rule {
    id?: number;
    site_id: number;
    name: string;
    utility: Utility;
    plus: number[];
    minus: number[];
    method: Method;
    shares: Share[];
    tenant_ids: number[];
    include_vacant: boolean;
    enabled: boolean;
    notes: string;
}

export interface Tariff {
    id?: number;
    site_id: number | null;
    name: string;
    utility: Utility;
    calendar: string;
    holiday_calendar_id: number | null;
    prices: Record<string, number>;
    fixed_monthly: number;
    vat_pct: number;
    valid_from: string;
    valid_to: string;
    currency: string;
}

export interface Reading { at: string; value: number; source: 'manual' | 'history' }

export interface MeterResult {
    meter_id: number;
    name: string;
    utility: Utility;
    unit: string;
    multiplier: number;
    start?: Reading;
    end?: Reading;
    replacements?: { at: string; old_final: number; new_initial: number }[];
    rollovers?: number;
    resets?: number;
    /** The part of the period, 0 to 1, in which the history knows the consumption. */
    coverage?: number;
    quantity: number;
    method: 'readings' | 'integral' | 'estimate' | 'missing';
    estimated: boolean;
    note?: string;
    by_band?: Record<string, number>;
    band_source?: 'interval' | 'hours' | 'none';
}

export interface Line {
    kind: 'energy' | 'fixed' | 'adjustment';
    utility: Utility;
    rule_id?: number;
    rule?: string;
    method?: Method;
    band?: string;
    quantity: number;
    unit?: string;
    share_pct?: number;
    price: number;
    amount: number;
    vat_pct: number;
    estimated?: boolean;
    text?: string;
}

export interface Totals { net: number; vat: number; total: number; by_vat: { pct: number; net: number; vat: number }[] }

export interface Statement {
    id: number;
    site_id: number;
    tenant_id: number;
    tenant_name: string;
    kind: 'statement' | 'credit_note' | 'debit_note';
    ref_id: number | null;
    number: string;
    status: 'draft' | 'issued';
    period_from: string;
    period_to: string;
    currency: string;
    tenant: Tenant;
    lines: Line[];
    meters: MeterResult[];
    totals: Totals;
    estimated: boolean;
    warnings: string[];
    notes: string;
    created_by: string;
    created_at: string;
    issued_by?: string;
    issued_at?: string;
}

export interface PeriodRequest { site_id: number; from: string; to: string; tenant_ids?: number[]; lang?: string }

const save = async <T extends { id?: number }>(path: string, body: T): Promise<T> =>
    (body.id ? await api.put(`${path}/${body.id}`, body) : await api.post(path, body)).data;

export const tenantBillingApi = {
    meta: async (): Promise<{ utilities: UtilityInfo[]; calendars: Record<string, { name: string }> }> => (await api.get('/tenant-billing/meta')).data,
    tenants: async (siteId?: number): Promise<Tenant[]> => (await api.get('/tenant-billing/tenants', { params: { site_id: siteId } })).data ?? [],
    saveTenant: (t: Tenant) => save('/tenant-billing/tenants', t),
    deleteTenant: async (id: number) => api.delete(`/tenant-billing/tenants/${id}`),
    units: async (siteId?: number): Promise<Unit[]> => (await api.get('/tenant-billing/units', { params: { site_id: siteId } })).data ?? [],
    saveUnit: (u: Unit) => save('/tenant-billing/units', u),
    deleteUnit: async (id: number) => api.delete(`/tenant-billing/units/${id}`),
    meters: async (siteId?: number): Promise<BillingMeter[]> => (await api.get('/tenant-billing/meters', { params: { site_id: siteId } })).data ?? [],
    saveMeter: async (id: number, o: { utility: Utility; rollover_at: number | null }) => (await api.put(`/tenant-billing/meters/${id}`, o)).data,
    readings: async (meterId: number): Promise<ManualReading[]> => (await api.get('/tenant-billing/readings', { params: { meter_id: meterId } })).data ?? [],
    addReading: async (r: ManualReading): Promise<ManualReading> => (await api.post('/tenant-billing/readings', r)).data,
    deleteReading: async (id: number) => api.delete(`/tenant-billing/readings/${id}`),
    rules: async (siteId?: number): Promise<Rule[]> => (await api.get('/tenant-billing/rules', { params: { site_id: siteId } })).data ?? [],
    saveRule: (r: Rule) => save('/tenant-billing/rules', r),
    deleteRule: async (id: number) => api.delete(`/tenant-billing/rules/${id}`),
    tariffs: async (): Promise<Tariff[]> => (await api.get('/tenant-billing/tariffs')).data ?? [],
    saveTariff: (t: Tariff) => save('/tenant-billing/tariffs', t),
    deleteTariff: async (id: number) => api.delete(`/tenant-billing/tariffs/${id}`),
    preview: async (p: PeriodRequest): Promise<Statement[]> => (await api.post('/tenant-billing/preview', p)).data ?? [],
    generate: async (p: PeriodRequest): Promise<{ statements: Statement[]; skipped_issued: string[] }> =>
        (await api.post('/tenant-billing/statements/generate', p)).data,
    statements: async (q: { site_id?: number; tenant_id?: number; status?: string; from?: string; to?: string } = {}): Promise<Statement[]> =>
        (await api.get('/tenant-billing/statements', { params: q })).data ?? [],
    statement: async (id: number): Promise<{ statement: Statement; notes: Statement[] }> => (await api.get(`/tenant-billing/statements/${id}`)).data,
    recompute: async (id: number): Promise<Statement> => (await api.post(`/tenant-billing/statements/${id}/recompute`)).data,
    issue: async (id: number): Promise<Statement> => (await api.post(`/tenant-billing/statements/${id}/issue`)).data,
    correct: async (id: number, body: { adjustments?: Partial<Line>[]; no_recompute?: boolean; notes?: string }): Promise<Statement> =>
        (await api.post(`/tenant-billing/statements/${id}/correct`, body)).data,
    deleteStatement: async (id: number) => api.delete(`/tenant-billing/statements/${id}`),
    pdf: async (id: number, lang: string): Promise<Blob> =>
        (await api.get(`/tenant-billing/statements/${id}/pdf`, { params: { lang }, responseType: 'blob' })).data,
    csv: async (q: { site_id?: number; from?: string; to?: string }): Promise<Blob> =>
        (await api.get('/tenant-billing/statements/export.csv', { params: q, responseType: 'blob' })).data,
};
