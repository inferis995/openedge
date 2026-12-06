import apiClient from './client';

/** The Unified Namespace: uns/{org}/{site}/{area}/{line}/{machine}/{measure}. */
export type UNSKind = 'site' | 'area' | 'line' | 'machine' | 'measure';

export interface UNSNode {
    /** The topic level. */
    name: string;
    /** What people call it (a machine's name, a tag's alias). */
    label: string;
    /** The path under uns/{org}/. */
    path: string;
    topic: string;
    kind: UNSKind;
    /** Measures below this node. */
    count: number;
    type?: string;
    asset_id?: number;
    tag_id?: number;
    unit?: string;
    data_type?: string;
    value?: unknown;
    quality?: number;
    ts?: number;
}

export interface UNSTree {
    org_id: number;
    root: string;
    path: string;
    q?: string;
    children: UNSNode[];
    truncated?: boolean;
}

export interface UNSLimit {
    type: string;
    threshold?: number;
    severity?: string;
}

export interface UNSMeasureMeta {
    tag_id: number;
    name: string;
    description?: string;
    unit?: string;
    data_type: string;
    decimals?: number;
    min?: number;
    max?: number;
    limits?: UNSLimit[];
    protocol: string;
    address: string;
    historized: boolean;
    machine: string;
    topic: string;
}

export interface UNSMachineMeta {
    name: string;
    description?: string;
    type: string;
    asset_id?: number;
    gateway_id?: number;
    protocol?: string;
    points: { measure: string; tag_id: number; name: string; unit?: string; data_type: string }[];
}

export interface UNSShift {
    id: number;
    name: string;
    start: number;
    end: number;
}

export interface UNSMachineState {
    asset_id: number;
    machine?: string;
    state: string;
    since?: number;
    source: string;
    tag_id?: number;
    value?: unknown;
    reason?: string;
    by?: string;
    shift?: UNSShift;
    ts?: number;
}

export interface UNSAlarm {
    id: number;
    tag_id: number;
    measure: string;
    status: string;
    alarm_type: string;
    severity: string;
    message?: string;
    value?: number;
    triggered_at: string;
    cleared_at?: string;
    ack_by?: string;
}

export interface UNSDetails {
    kind: 'machine' | 'measure';
    path: string;
    topic: string;
    meta?: UNSMeasureMeta;
    value?: UNSNode;
    machine?: UNSMachineMeta;
    state?: UNSMachineState;
    topics: Record<string, string>;
    alarms: UNSAlarm[];
}

export const unsApi = {
    /** The children of a node ('' is the organization's root). */
    tree: async (path: string): Promise<UNSTree> =>
        (await apiClient.get<UNSTree>('/uns/tree', { params: { path } })).data,
    /** The measures whose path, name or machine matches q. */
    search: async (q: string): Promise<UNSTree> =>
        (await apiClient.get<UNSTree>('/uns/tree', { params: { q } })).data,
    /** A machine's or a measure's details. */
    node: async (path: string): Promise<UNSDetails> =>
        (await apiClient.get<UNSDetails>('/uns/node', { params: { path } })).data,
    setMachineState: async (assetId: number, state: string, reason: string): Promise<UNSMachineState> =>
        (await apiClient.put<UNSMachineState>(`/uns/machines/${assetId}/state`, { state, reason })).data,
};
