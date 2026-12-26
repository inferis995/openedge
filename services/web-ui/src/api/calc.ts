import api from './client';

// Calculated tags and rules (docs/modules/CALCULATED_TAGS.md): tags computed from an
// expression over the organization's other tags, and rules that act when a
// condition holds.

export interface CalcInput {
    id: number;
    alias: string;
    calculated: boolean;
}

export interface CalcStatus {
    last_value: number | null;
    last_quality: number | null;
    last_eval_at: string | null;
    last_error: string;
    evaluations: number;
}

export type CalcTrigger = 'on_change' | 'periodic';

export interface CalculatedTag {
    tag_id: number;
    alias: string;
    unit: string;
    decimals: number;
    historize: boolean;
    deadband: number;
    gateway_id: number;
    area_id: number;
    area_name: string;
    site_name: string;
    asset_id: number | null;
    expression: string;
    inputs: CalcInput[];
    trigger: CalcTrigger;
    period_ms: number;
    enabled: boolean;
    description: string;
    updated_at: string;
    status: CalcStatus;
}

export interface CalcRequest {
    alias?: string;
    area_id?: number;
    asset_id?: number | null;
    unit?: string;
    decimals?: number;
    historize?: boolean;
    deadband?: number;
    expression?: string;
    trigger?: CalcTrigger;
    period_ms?: number;
    enabled?: boolean;
    description?: string;
}

export interface TestInput {
    id: number;
    alias: string;
    value: number | null;
    quality: number | null;
    ts?: number;
}

export interface TestResult {
    value: number | null;
    is_bool: boolean;
    quality: number;
    error?: string;
    at: number;
    inputs: TestInput[];
    windows?: Record<string, string>;
}

export interface DependencyGraph {
    nodes: { id: string; kind: 'tag' | 'calculated' | 'rule'; ref_id: number; name: string; error?: string }[];
    edges: { from: string; to: string }[];
    order: number[];
}

export type ActionType = 'write' | 'alarm' | 'notify' | 'webhook' | 'scene';
export type ActionWhen = 'active' | 'cleared' | 'both';

export interface RuleAction {
    type: ActionType;
    when?: ActionWhen;
    tag_id?: number;
    value?: number | boolean;
    severity?: string;
    message?: string;
    channels?: string[];
    webhook_id?: number;
    /** scene: the scene to activate (value false deactivates it). */
    scene_id?: number;
}

export type RuleStateName = 'inactive' | 'pending' | 'active' | 'cleared';

export interface Rule {
    id: number;
    name: string;
    description: string;
    condition: string;
    clear_condition: string;
    for_ms: number;
    clear_for_ms: number;
    throttle_ms: number;
    severity: string;
    actions: RuleAction[];
    enabled: boolean;
    template: string;
    inputs: CalcInput[];
    updated_at: string;
    state: {
        state: RuleStateName;
        since: string | null;
        last_value: number | null;
        last_eval_at: string | null;
        last_error: string;
        last_fired_at: string | null;
        alarm_event_id: number | null;
    };
}

export interface RuleRequest {
    name: string;
    /** The template the rule came from: sent back when saving, or the server forgets it. */
    template?: string;
    description?: string;
    condition: string;
    clear_condition?: string;
    for_ms?: number;
    clear_for_ms?: number;
    throttle_ms?: number;
    severity?: string;
    actions: RuleAction[];
    enabled?: boolean;
}

export interface RuleEventRow {
    id: number;
    from: RuleStateName;
    to: RuleStateName;
    fired: boolean;
    value: number | null;
    at: string;
    handled_at: string | null;
    outcome: { type: string; ok: boolean; detail?: string }[] | null;
}

export const calcApi = {
    list: async (): Promise<CalculatedTag[]> => (await api.get('/calculated-tags')).data ?? [],
    create: async (body: CalcRequest): Promise<CalculatedTag> => (await api.post('/calculated-tags', body)).data,
    update: async (id: number, body: CalcRequest): Promise<CalculatedTag> =>
        (await api.put(`/calculated-tags/${id}`, body)).data,
    remove: async (id: number): Promise<void> => {
        await api.delete(`/calculated-tags/${id}`);
    },
    test: async (expression: string, tagId?: number): Promise<TestResult> =>
        (await api.post('/calculated-tags/test', { expression, tag_id: tagId })).data,
    dependencies: async (tagId?: number): Promise<DependencyGraph> =>
        (await api.get('/calculated-tags/dependencies', { params: tagId ? { tag_id: tagId } : {} })).data,
};

export const rulesApi = {
    list: async (): Promise<Rule[]> => (await api.get('/rules')).data ?? [],
    create: async (body: RuleRequest): Promise<Rule> => (await api.post('/rules', body)).data,
    update: async (id: number, body: RuleRequest): Promise<Rule> => (await api.put(`/rules/${id}`, body)).data,
    remove: async (id: number): Promise<void> => {
        await api.delete(`/rules/${id}`);
    },
    test: async (condition: string, clear_condition?: string): Promise<{ condition: TestResult; clear_condition?: TestResult }> =>
        (await api.post('/rules/test', { condition, clear_condition })).data,
    events: async (id: number): Promise<RuleEventRow[]> => (await api.get(`/rules/${id}/events`)).data ?? [],
};

/** A duration in ms as the shortest readable text: 90000 → "1m 30s". */
export function formatMs(ms: number): string {
    if (!ms) return '0';
    const parts: string[] = [];
    let s = Math.round(ms / 1000);
    for (const [unit, size] of [['d', 86400], ['h', 3600], ['m', 60], ['s', 1]] as const) {
        if (s >= size) {
            parts.push(`${Math.floor(s / size)}${unit}`);
            s %= size;
        }
    }
    return parts.join(' ') || `${ms}ms`;
}

/** Reads "90s", "5m", "1h 30m", "2d" into ms; null when unreadable. */
export function parseDuration(text: string): number | null {
    const t = text.trim();
    if (t === '' || t === '0') return 0;
    const re = /(\d+(?:\.\d+)?)\s*(ms|s|m|h|d)/g;
    let total = 0;
    let consumed = '';
    let m: RegExpExecArray | null;
    while ((m = re.exec(t)) !== null) {
        const n = parseFloat(m[1]);
        const mult = { ms: 1, s: 1000, m: 60_000, h: 3_600_000, d: 86_400_000 }[m[2] as 'ms' | 's' | 'm' | 'h' | 'd'];
        total += n * mult;
        consumed += m[0];
    }
    if (consumed.replace(/\s/g, '') !== t.replace(/\s/g, '')) return null;
    return Math.round(total);
}

/**
 * The name to use for a tag in an expression: its alias when that is an
 * identifier, else tag("…"); t<id> when another tag has the same alias.
 */
export function tagReference(alias: string, id: number, unique = true): string {
    if (!alias || !unique) return `t${id}`;
    if (/^[A-Za-z][A-Za-z0-9_]*$/.test(alias) && !/^t\d+$/i.test(alias)) return alias;
    return `tag(${JSON.stringify(alias)})`;
}
