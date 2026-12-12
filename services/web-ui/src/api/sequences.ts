import api from './client';

// Supervisory interlocks and start/stop sequences (module sequences,
// docs/modules/SEQUENCES.md). Not a safety system: safety functions stay in
// the PLC or the safety PLC.

export type InterlockStatus = 'healthy' | 'tripped';
export type CondKind = 'permissive' | 'trip';

export interface Condition {
    name: string;
    expression: string;
    delay_ms?: number;
}

export interface CondState {
    kind: CondKind;
    name: string;
    /** null: cannot be told (bad quality, no value, an error). */
    value: boolean | null;
    error?: string;
    since?: number;
}

export interface InterlockState {
    status: InterlockStatus;
    tripped_at: string | null;
    tripped_by: string;
    latched: boolean;
    safe_written: boolean;
    last_write_error: string;
    bypass_until: string | null;
    bypass_reason: string;
    bypass_by: number | null;
    conditions: CondState[];
    evaluated_at: string | null;
}

export interface Interlock {
    id: number;
    name: string;
    description: string;
    target_tag_id: number;
    safe_value: number;
    permissives: Condition[];
    trips: Condition[];
    latching: boolean;
    trip_on_bad_quality: boolean;
    severity: string;
    max_bypass_ms: number;
    enabled: boolean;
    updated_at?: string;
}

export interface InterlockView extends Interlock {
    state: InterlockState;
    /** Each condition evaluated now (GET /interlocks/:id). */
    live?: CondState[];
}

export type InterlockRequest = Omit<Interlock, 'id' | 'updated_at'>;

export interface InterlockEvent {
    id: number;
    kind: string;
    detail: Record<string, unknown>;
    user_id: number | null;
    source: string;
    at: string;
}

export type OnTimeout = 'hold' | 'abort' | 'continue';
export type OnRestart = 'hold' | 'resume' | 'abort';

export interface StepWrite {
    tag_id: number;
    value: number;
}

export interface Step {
    name: string;
    writes: StepWrite[];
    delay_ms?: number;
    wait_until?: string;
    timeout_ms?: number;
    on_timeout?: OnTimeout;
    confirm?: boolean;
    confirm_message?: string;
}

export interface Sequence {
    id: number;
    name: string;
    description: string;
    steps: Step[];
    abort_writes: StepWrite[];
    allow_concurrent: boolean;
    on_restart: OnRestart;
    severity: string;
    alarm_tag_id: number | null;
    enabled: boolean;
    updated_at?: string;
}

export type SequenceRequest = Omit<Sequence, 'id' | 'updated_at'>;

export type RunStatus = 'running' | 'held' | 'completed' | 'aborted' | 'failed';
export type RunPhase = 'confirm' | 'write' | 'writing' | 'delay' | 'wait' | '';
export type StepStatus = 'pending' | 'running' | 'done' | 'timeout' | 'failed' | 'aborted';

export interface RunSummary {
    id: number;
    sequence_id: number;
    sequence: string;
    status: RunStatus;
    step: number;
    step_name: string;
    steps: number;
    phase: RunPhase;
    held_reason?: string;
    end_reason?: string;
    source: string;
    started_at: string;
    ended_at: string | null;
}

export interface SequenceView extends Sequence {
    active_runs: RunSummary[];
    last_run: RunSummary | null;
}

export interface WriteResult {
    tag_id: number;
    value: number;
    ok: boolean;
    error?: string;
}

export interface StepRun {
    name: string;
    status: StepStatus;
    started_at: string | null;
    ended_at: string | null;
    writes: WriteResult[];
    detail?: string;
}

export interface RunLogEntry {
    id: number;
    kind: string;
    step: number;
    detail: string;
    user_id: number | null;
    at: string;
}

export interface Run {
    id: number;
    sequence_id: number;
    status: RunStatus;
    step: number;
    phase: RunPhase;
    phase_since: string;
    held_reason?: string;
    end_reason?: string;
    steps: StepRun[];
    definition: Sequence;
    source: string;
    started_at: string;
    ended_at: string | null;
    log?: RunLogEntry[];
}

export type RunCommand = 'hold' | 'resume' | 'abort' | 'confirm';

export const interlocksApi = {
    list: async (): Promise<InterlockView[]> => (await api.get('/interlocks')).data,
    get: async (id: number): Promise<InterlockView> => (await api.get(`/interlocks/${id}`)).data,
    events: async (id: number): Promise<InterlockEvent[]> => (await api.get(`/interlocks/${id}/events`)).data,
    create: async (body: InterlockRequest): Promise<InterlockView> => (await api.post('/interlocks', body)).data,
    update: async (id: number, body: InterlockRequest): Promise<InterlockView> => (await api.put(`/interlocks/${id}`, body)).data,
    remove: async (id: number): Promise<void> => { await api.delete(`/interlocks/${id}`); },
    reset: async (id: number): Promise<InterlockView> => (await api.post(`/interlocks/${id}/reset`, {})).data,
    bypass: async (id: number, minutes: number, reason: string): Promise<InterlockView> =>
        (await api.post(`/interlocks/${id}/bypass`, { minutes, reason })).data,
    endBypass: async (id: number): Promise<InterlockView> => (await api.delete(`/interlocks/${id}/bypass`)).data,
};

export const sequencesApi = {
    list: async (): Promise<SequenceView[]> => (await api.get('/sequences')).data,
    get: async (id: number): Promise<Sequence> => (await api.get(`/sequences/${id}`)).data,
    create: async (body: SequenceRequest): Promise<Sequence> => (await api.post('/sequences', body)).data,
    update: async (id: number, body: SequenceRequest): Promise<Sequence> => (await api.put(`/sequences/${id}`, body)).data,
    remove: async (id: number): Promise<void> => { await api.delete(`/sequences/${id}`); },
    start: async (id: number): Promise<Run> => (await api.post(`/sequences/${id}/start`, {})).data,
    abort: async (id: number): Promise<{ aborted: number }> => (await api.post(`/sequences/${id}/abort`, {})).data,
    runs: async (sequenceId?: number): Promise<RunSummary[]> =>
        (await api.get('/sequence-runs', { params: sequenceId ? { sequence_id: sequenceId } : {} })).data,
    run: async (id: number): Promise<Run> => (await api.get(`/sequence-runs/${id}`)).data,
    command: async (id: number, command: RunCommand): Promise<Run> => (await api.post(`/sequence-runs/${id}/commands`, { command })).data,
};

/** Milliseconds as text: 90000 → "1m30s". */
export function formatDuration(ms: number | undefined): string {
    if (!ms) return '0s';
    const s = Math.round(ms / 1000);
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    const r = s % 60;
    return `${h ? `${h}h` : ''}${m ? `${m}m` : ''}${r || (!h && !m) ? `${r}s` : ''}`;
}

/** "1m30s", "90s", "2h", "45" (seconds) → milliseconds; null when unreadable. */
export function parseDuration(text: string): number | null {
    const s = text.trim().toLowerCase();
    if (s === '') return 0;
    if (/^\d+(\.\d+)?$/.test(s)) return Math.round(Number(s) * 1000);
    const re = /(\d+(?:\.\d+)?)(ms|h|m|s)/g;
    let total = 0;
    let consumed = '';
    let m: RegExpExecArray | null;
    while ((m = re.exec(s)) !== null) {
        const n = Number(m[1]);
        total += m[2] === 'h' ? n * 3_600_000 : m[2] === 'm' ? n * 60_000 : m[2] === 's' ? n * 1000 : n;
        consumed += m[0];
    }
    return consumed === s ? Math.round(total) : null;
}
