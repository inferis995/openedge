// Pure helpers of the building automation pages (docs/modules/AUTOMATION.md):
// the week's grid, values shown by their type, the checks the editor makes
// before the server does.
import type { Program, ProgramEvent, ProgramValue, Run, ValueType } from '@/api/automation';
import type { StatusTone } from '@/lib/status';

export const WEEKDAYS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'] as const;

const TIME_RE = /^([01]\d|2[0-3]):[0-5]\d(:[0-5]\d)?$/;

/** Minutes after midnight of HH:MM[:SS] (null when it is not a time). */
export function clockMinutes(s: string): number | null {
    if (!TIME_RE.test(s)) return null;
    const [h, m, sec] = s.split(':').map(Number);
    return h * 60 + m + (sec || 0) / 60;
}

/** Events sorted by time. */
export function sortEvents(events: ProgramEvent[]): ProgramEvent[] {
    return [...events].sort((a, b) => (clockMinutes(a.time) ?? 0) - (clockMinutes(b.time) ?? 0));
}

/** What is wrong with a day's events, or null. */
export function dayProblem(events: ProgramEvent[], type: ValueType): string | null {
    const seen = new Set<string>();
    for (const e of events) {
        if (clockMinutes(e.time) === null) return `bad_time:${e.time}`;
        if (seen.has(e.time)) return `duplicate:${e.time}`;
        seen.add(e.time);
        if (!valueFits(e.value, type)) return `bad_value:${e.time}`;
    }
    return null;
}

/** Whether a value is of the program's type. */
export function valueFits(v: ProgramValue | null | undefined, type: ValueType): boolean {
    switch (type) {
        case 'bool': return typeof v === 'boolean';
        case 'number':
        case 'enum': return typeof v === 'number' && Number.isFinite(v);
        case 'text': return typeof v === 'string';
    }
    return false;
}

/** A value for a type, from what an input holds. */
export function valueFromInput(raw: string, type: ValueType): ProgramValue {
    switch (type) {
        case 'bool': return raw === 'true' || raw === '1' || raw === 'on';
        case 'number':
        case 'enum': return raw.trim() === '' ? NaN : Number(raw);
        default: return raw;
    }
}

/** A value as people read it: on/off, an enum's label, a number, a text. */
export function formatValue(v: ProgramValue | null | undefined, p: Pick<Program, 'value_type' | 'options'>, on = 'ON', off = 'OFF'): string {
    if (v === null || v === undefined) return '—';
    if (p.value_type === 'bool' || typeof v === 'boolean') return v === true || v === 1 ? on : off;
    if (p.value_type === 'enum') {
        const o = (p.options ?? []).find((x) => x.value === v);
        if (o) return o.label;
    }
    return String(v);
}

export interface Block { from: number; to: number; value: ProgramValue | null }

/**
 * The blocks of a day on a 0–1440 minute axis: the value carried in from
 * before (or the default) until the first event, then each event's value
 * until the next.
 */
export function dayBlocks(events: ProgramEvent[], carried: ProgramValue | null): Block[] {
    const list = sortEvents(events).filter((e) => clockMinutes(e.time) !== null);
    const out: Block[] = [];
    let start = 0;
    let value = carried;
    for (const e of list) {
        const m = clockMinutes(e.time) ?? 0;
        if (m > start) out.push({ from: start, to: m, value });
        start = m;
        value = e.value;
    }
    out.push({ from: start, to: 1440, value });
    return out.filter((b) => b.to > b.from);
}

/**
 * The week's blocks, each day starting from the default when there is one,
 * otherwise from the last value of the day before (Sunday's for Monday).
 */
export function weekBlocks(p: Pick<Program, 'weekly' | 'default_value'>): Block[][] {
    const hasDefault = p.default_value !== undefined && p.default_value !== null;
    let carried: ProgramValue | null = null;
    if (!hasDefault) {
        for (let d = 6; d >= 0 && carried === null; d--) {
            const evs = sortEvents(p.weekly[d] ?? []);
            if (evs.length) carried = evs[evs.length - 1].value;
        }
    }
    return p.weekly.map((day) => {
        const start = hasDefault ? (p.default_value as ProgramValue) : carried;
        const blocks = dayBlocks(day ?? [], start);
        const evs = sortEvents(day ?? []);
        if (!hasDefault && evs.length) carried = evs[evs.length - 1].value;
        return blocks;
    });
}

/** The week with one day's events copied onto other days. */
export function copyDay(weekly: ProgramEvent[][], from: number, to: number[]): ProgramEvent[][] {
    return weekly.map((evs, d) => (to.includes(d) && d !== from ? weekly[from].map((e) => ({ ...e })) : evs));
}

const PALETTE = ['bg-sky-500/70', 'bg-amber-500/70', 'bg-emerald-500/70', 'bg-violet-500/70', 'bg-rose-500/70', 'bg-teal-500/70', 'bg-orange-500/70'];

/** A stable colour class for a value of the program. */
export function valueClass(v: ProgramValue | null, p: Pick<Program, 'value_type' | 'options'>): string {
    if (v === null || v === undefined) return 'bg-muted';
    if (typeof v === 'boolean') return v ? 'bg-emerald-500/70' : 'bg-slate-400/50';
    if (p.value_type === 'enum') {
        const i = (p.options ?? []).findIndex((o) => o.value === v);
        return PALETTE[(i < 0 ? 0 : i) % PALETTE.length];
    }
    const s = String(v);
    let h = 0;
    for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
    return PALETTE[h % PALETTE.length];
}

/** An empty program of a type. */
export function emptyProgram(type: ValueType = 'number'): Program {
    return { value_type: type, weekly: [[], [], [], [], [], [], []], exceptions: [], options: type === 'enum' ? [{ value: 0, label: 'Off' }, { value: 1, label: 'Comfort' }] : undefined };
}

/** The tone of a log entry's status. */
export const RUN_TONE: Record<Run['status'], StatusTone> = {
    ok: 'good', partial: 'warning', failed: 'critical', skipped: 'neutral', missed: 'warning', running: 'info',
};
