import api from './client';

export interface HostInfo {
    hostname: string;
    os: string;
    kernel?: string;
    arch: string;
    uptime_sec?: number;
    api_uptime_sec: number;
    load_average?: number[];
    now_utc: string;
}

export interface CPUInfo {
    cores: number;
    model_name?: string;
    usage_pct?: number;
}

export interface MemoryInfo {
    total_bytes: number;
    available_bytes: number;
    used_pct: number;
}

export interface DiskInfo {
    path: string;
    filesystem?: string;
    total_bytes: number;
    used_bytes: number;
    used_pct: number;
}

export interface NetworkIfInfo {
    name: string;
    link_up: boolean;
    rx_bytes: number;
    tx_bytes: number;
    rx_errors: number;
    tx_errors: number;
}

export interface ServiceHealth {
    ok: boolean;
    message?: string;
    latency_ms?: number;
}

export interface Diagnostics {
    generated_at: string;
    host: HostInfo;
    cpu?: CPUInfo;
    memory?: MemoryInfo;
    disk?: DiskInfo[];
    network?: NetworkIfInfo[];
    services: Record<string, ServiceHealth>;
}

export type SelfCheckLevel = 'ok' | 'warning' | 'critical' | 'unknown';

/** One thing the server checks about itself; `key` is "disk:/backups", "broker"… */
export interface SelfCheckStatus {
    key: string;
    level: SelfCheckLevel;
    value: string;
    since?: string;
}

export interface SystemProblem {
    key: string;
    severity: string;
    value: string;
    message: string;
    started_at: string;
    resolved_at?: string;
}

export interface SystemProblems {
    checks: SelfCheckStatus[];
    recent: SystemProblem[];
}

export interface SchemaStatement {
    statement: string;
    error: string;
    reason?: string;
}

export interface SchemaInfo {
    schema: {
        state: 'unmanaged' | 'migrating' | 'ready' | 'incomplete' | 'standby' | 'newer';
        reason?: string;
        version: string;
        next_attempt?: string;
        failed: SchemaStatement[];
        warnings: SchemaStatement[];
        background: { name: string; state: 'waiting' | 'running' | 'done' | 'failed'; detail?: string; error?: string }[];
    };
    runs: { app: string; version: string; host: string; started_at: string; finished_at?: string; result: string; executed: number; failed: SchemaStatement[] }[];
}

export const diagnosticsApi = {
    problems: async (): Promise<SystemProblems> => {
        const r = await api.get('/system/problems');
        return r.data;
    },
    /** Platform administrator only. */
    schema: async (): Promise<SchemaInfo> => (await api.get('/system/schema')).data,
    get: async (): Promise<Diagnostics> => {
        const r = await api.get('/system/diagnostics');
        return r.data;
    },
};
