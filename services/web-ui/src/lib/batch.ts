// The logic of the batch pages that needs no server: state colours, the
// procedure as a tree of stages, the commands an operator is offered, the
// editing of a procedure, the reading of a change.
import type { BatchCommand, BatchState, Change, Operation, Phase, PhaseRun, Procedure, UnitProcedure } from '@/api/batch';
import type { StatusTone } from '@/lib/status';

export const STATE_TONE: Record<BatchState, StatusTone> = {
    idle: 'neutral',
    running: 'good',
    held: 'warning',
    paused: 'info',
    stopping: 'warning',
    aborting: 'critical',
    complete: 'info',
    stopped: 'neutral',
    aborted: 'critical',
};

/** The colour of a phase card's border, by state (Tailwind classes). */
export const STATE_CARD: Record<BatchState, string> = {
    idle: 'border-border bg-card',
    running: 'border-status-good/70 bg-status-good/5',
    held: 'border-status-warning/80 bg-status-warning/5',
    paused: 'border-status-info/60 bg-status-info/5',
    stopping: 'border-status-warning/80 bg-status-warning/5',
    aborting: 'border-status-critical/80 bg-status-critical/5',
    complete: 'border-status-info/40 bg-muted/40',
    stopped: 'border-border bg-muted/40',
    aborted: 'border-status-critical/60 bg-status-critical/5',
};

export const ACTIVE: BatchState[] = ['running', 'held', 'paused', 'stopping', 'aborting'];
export const FINAL: BatchState[] = ['complete', 'stopped', 'aborted'];

/** How a command is offered: its weight on screen and whether it asks first. */
export const COMMAND_STYLE: Record<BatchCommand, { variant: 'default' | 'outline' | 'destructive'; confirm: boolean; reason: boolean }> = {
    start: { variant: 'default', confirm: true, reason: false },
    restart: { variant: 'default', confirm: true, reason: true },
    resume: { variant: 'default', confirm: false, reason: false },
    hold: { variant: 'outline', confirm: true, reason: true },
    pause: { variant: 'outline', confirm: false, reason: false },
    stop: { variant: 'outline', confirm: true, reason: true },
    abort: { variant: 'destructive', confirm: true, reason: true },
};

/** The commands in the order they are shown, the main one first. */
export function orderedCommands(allowed: BatchCommand[]): BatchCommand[] {
    const order: BatchCommand[] = ['start', 'restart', 'resume', 'hold', 'pause', 'stop', 'abort'];
    return order.filter((c) => allowed.includes(c));
}

export interface OpGroup {
    key: string;
    name: string;
    phases: PhaseRun[];
}

export interface UPGroup {
    key: string;
    name: string;
    unit?: string;
    ops: OpGroup[];
}

/** The phases of a batch as unit procedures and operations, in order. */
export function groupPhases(phases: PhaseRun[]): UPGroup[] {
    const ups: UPGroup[] = [];
    for (const p of [...phases].sort((a, b) => a.seq - b.seq)) {
        let up = ups.find((u) => u.key === p.up_key);
        if (!up) {
            up = { key: p.up_key, name: p.up_name, unit: p.asset_name, ops: [] };
            ups.push(up);
        }
        let op = up.ops.find((o) => o.key === p.op_key);
        if (!op) {
            op = { key: p.op_key, name: p.op_name, phases: [] };
            up.ops.push(op);
        }
        op.phases.push(p);
    }
    return ups;
}

/** Stages of a list: an element marked parallel joins the one before. */
export function stagesOf<T extends { parallel?: boolean }>(list: T[]): T[][] {
    const out: T[][] = [];
    list.forEach((x, i) => {
        if (i === 0 || !x.parallel) out.push([x]);
        else out[out.length - 1].push(x);
    });
    return out;
}

/** How far a running phase is, for a timer (0–100), or null. */
export function timerProgress(p: PhaseRun, params: Record<string, string> = {}): number | null {
    const c = p.definition.complete;
    if (c.mode !== 'timer' || p.state === 'idle') return null;
    const secs = c.seconds_param ? Number(params[c.seconds_param]) : c.seconds ?? 0;
    if (!secs) return null;
    if (p.state === 'complete') return 100;
    return Math.max(0, Math.min(100, (100 * (p.elapsed ?? p.run_seconds)) / secs));
}

/** A key from a name: lowercase, digits and _, starting with a letter. */
export function keyOf(name: string, taken: string[] = []): string {
    let base = name
        .normalize('NFD').replace(/[̀-ͯ]/g, '')
        .toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '');
    if (!/^[a-z]/.test(base)) base = 'x' + (base ? '_' + base : '');
    base = base.slice(0, 36);
    let k = base;
    for (let i = 2; taken.includes(k); i++) k = `${base}_${i}`;
    return k;
}

export function allPhaseKeys(p: Procedure): string[] {
    return p.unit_procedures.flatMap((u) => u.operations.flatMap((o) => o.phases.map((ph) => ph.key)));
}

export function newPhase(p: Procedure, name: string): Phase {
    return { key: keyOf(name, allPhaseKeys(p)), name, complete: { mode: 'confirm', prompt: '' }, parameters: [] };
}

export function newOperation(up: UnitProcedure, name: string, p: Procedure): Operation {
    return { key: keyOf(name, up.operations.map((o) => o.key)), name, phases: [newPhase(p, name)] };
}

export function newUnitProcedure(p: Procedure, name: string, classId: number): UnitProcedure {
    const up: UnitProcedure = { key: keyOf(name, p.unit_procedures.map((u) => u.key)), name, equipment_class_id: classId, operations: [] };
    up.operations.push(newOperation(up, name, p));
    return up;
}

/** Moves an element of a list one place up (-1) or down (+1). */
export function move<T>(list: T[], i: number, dir: -1 | 1): T[] {
    const j = i + dir;
    if (j < 0 || j >= list.length) return list;
    const out = [...list];
    [out[i], out[j]] = [out[j], out[i]];
    return out;
}

export function emptyProcedure(): Procedure {
    return { formula: [], materials: [], unit_procedures: [] };
}

/** A value of a change, readable in a line. */
export function changeValue(v: unknown): string {
    if (v === undefined || v === null) return '—';
    if (typeof v === 'object') {
        const s = JSON.stringify(v);
        return s.length > 80 ? s.slice(0, 77) + '…' : s;
    }
    return String(v);
}

/** The changes grouped by the first part of their path: formula, materials, procedure. */
export function groupChanges(changes: Change[]): Record<string, Change[]> {
    const out: Record<string, Change[]> = {};
    for (const c of changes) {
        const parts = c.path.split('.');
        const g = parts[0] === 'procedure' && parts.length > 1 ? parts[1] : parts[0];
        (out[g] ??= []).push(c);
    }
    return out;
}

export function fmtSeconds(s: number): string {
    if (!s || s < 0) return '0 s';
    if (s < 60) return `${Math.round(s * 10) / 10} s`;
    const m = Math.floor(s / 60);
    if (m < 60) return `${m} min ${Math.round(s % 60)} s`;
    return `${Math.floor(m / 60)} h ${m % 60} min`;
}
