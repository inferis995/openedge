import api from './client';

/**
 * Predictions weeks ahead (docs/modules/FORECASTING.md): when a value is
 * reached, how much a period totals, and everything that is coming.
 *
 * expected: more likely than not. unlikely: possible (1 to 5 times in 10).
 * not_expected: `reason` says why. recurrent: it gets there regularly, no date
 * to give. reached: already there. estimated: a total with no limit to compare
 * with. learning: not enough history yet.
 */
export type OutlookState = 'expected' | 'unlikely' | 'not_expected' | 'recurrent' | 'reached' | 'estimated' | 'learning';
export type OutlookReason = 'short_history' | 'no_data' | 'stale' | 'stable' | 'away' | 'beyond' | 'paused' | 'changed';
export type OutlookTrust = 'high' | 'medium' | 'low';

export interface OutlookPoint {
    t: string;
    v?: number;
    q10?: number;
    q50?: number;
    q90?: number;
}

export interface Outlook {
    state: OutlookState;
    reason?: OutlookReason;
    current?: number;
    at?: string;
    target?: number;
    direction?: 'up' | 'down';
    probability?: number;
    look_ahead_days?: number;
    /** When: the likely date (p50), between p10 and p90 8 times in 10. */
    p10?: string;
    p50?: string;
    p90?: string;
    period_start?: string;
    period_end?: string;
    /** How much by the end of the period. */
    q10?: number;
    q50?: number;
    q90?: number;
    previous?: number;
    partial?: boolean;
    trust?: OutlookTrust;
    /** Average error on the past (0.12 = 12%), over `tests` known outcomes. */
    typical_error?: number;
    tests?: number;
    history_days: number;
    needed_days?: number;
    per_day?: number;
    skipped?: number;
    last_skipped?: string;
    times?: number;
    every_days?: number;
    low?: number;
    high?: number;
    past?: OutlookPoint[];
    ahead?: OutlookPoint[];
}

export type AskKind = 'reach' | 'total';
export type AskPeriod = 'week' | 'month' | 'quarter' | 'year' | 'custom';
export type AskMetric = 'quantity' | 'cost';

/** What is sent to ask or save a question. */
export interface QuestionInput {
    name?: string;
    kind: AskKind;
    tag_id?: number;
    meter_id?: number;
    metric?: AskMetric;
    target?: number;
    direction?: 'up' | 'down';
    /** Count the sudden moves away from the target (refills) as usual changes. */
    keep_jumps?: boolean;
    period?: AskPeriod;
    from?: string;
    to?: string;
    notify?: boolean;
    notify_days?: number;
}

export interface Question extends QuestionInput {
    id: number;
    name: string;
    notify: boolean;
    notify_days: number;
    created_by?: number;
    author?: string;
    updated_at: string;
    subject: string;
    unit: string;
    place?: string;
    answer?: Outlook;
    answered_at?: string;
}

export interface Suggestion {
    why: 'alarm' | 'empty' | 'full' | 'week' | 'month' | 'cost';
    kind: AskKind;
    target?: number;
    direction?: 'up' | 'down';
    period?: AskPeriod;
    metric?: AskMetric;
    message?: string;
    severity?: string;
}

/** What can be asked of a tag or a meter. */
export interface AskAbout {
    subject: string;
    place?: string;
    unit: string;
    total_unit?: string;
    current?: number;
    low?: number;
    high?: number;
    history_days: number;
    recorded: boolean;
    can_reach: boolean;
    can_total: boolean;
    suggestions: Suggestion[];
}

export type ComingSource = 'question' | 'alarm' | 'maintenance' | 'part' | 'order' | 'energy';

export interface Coming {
    source: ComingSource;
    ref_id: number;
    tag_id?: number;
    meter_id?: number;
    title: string;
    subject?: string;
    place?: string;
    unit?: string;
    kind: AskKind;
    due?: string;
    earliest?: string;
    latest?: string;
    state: OutlookState;
    trust?: OutlookTrust;
    /** Worth acting on, not just knowing. */
    attention?: boolean;
    facts?: Record<string, unknown>;
    answer?: Outlook;
}

export const outlookApi = {
    upcoming: async (): Promise<Coming[]> => (await api.get('/forecast/upcoming')).data?.items ?? [],
    questions: async (): Promise<Question[]> => (await api.get('/forecast/questions')).data ?? [],
    suggestions: async (about: { tag_id?: number; meter_id?: number }): Promise<AskAbout> =>
        (await api.get('/forecast/questions/suggestions', { params: about })).data,
    /** The answer, without saving the question. */
    preview: async (q: QuestionInput, signal?: AbortSignal): Promise<Question> =>
        (await api.get('/forecast/questions/preview', { params: q, signal })).data,
    create: async (q: QuestionInput): Promise<Question> => (await api.post('/forecast/questions', q)).data,
    update: async (id: number, q: QuestionInput): Promise<Question> => (await api.put(`/forecast/questions/${id}`, q)).data,
    remove: async (id: number): Promise<void> => { await api.delete(`/forecast/questions/${id}`); },
};
