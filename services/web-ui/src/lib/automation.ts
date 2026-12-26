// Pure helpers of the building automation pages (docs/modules/AUTOMATION.md):
// the week's grid, values shown by their type, the checks the editor makes
// before the server does.
import type { Preview, Program, ProgramEvent, ProgramValue, Run, ValueType } from '@/api/automation';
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
    if (v === null || v === undefined) return '–';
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

/** Every value a program can write, lowest first: off before on, an enum by its number, texts as they appear. */
export function programValues(p: Pick<Program, 'weekly' | 'exceptions' | 'default_value' | 'options' | 'value_type'>): ProgramValue[] {
    const all: ProgramValue[] = p.value_type === 'enum' ? (p.options ?? []).map((o) => o.value) : [];
    for (const e of [...p.weekly.flat(), ...p.exceptions.flatMap((x) => x.events)]) all.push(e.value);
    if (p.default_value !== undefined && p.default_value !== null) all.push(p.default_value);
    const seen = [...new Set(all)].filter((v) => !(typeof v === 'number' && Number.isNaN(v)));
    return p.value_type === 'text' ? seen : seen.sort((a, b) => Number(a) - Number(b));
}

/** One hue, stronger as the value goes up. */
const LEVELS = ['bg-chart-1/15 text-foreground', 'bg-chart-1/30 text-foreground', 'bg-chart-1/50 text-foreground', 'bg-chart-1 text-card'];

/** The fill of a value in the week's plan, by its place among the program's values. */
export function valueClass(v: ProgramValue | null | undefined, values: ProgramValue[]): string {
    if (v === null || v === undefined) return 'bg-transparent text-muted-foreground';
    if (v === false) return 'bg-muted text-muted-foreground';
    if (v === true) return LEVELS[3];
    const i = values.indexOf(v);
    if (values.length < 2 || i < 0) return LEVELS[1];
    return LEVELS[Math.round((i * (LEVELS.length - 1)) / (values.length - 1))];
}

/** Days of the week with the same events, in one group: Monday to Friday is read once. */
export function sameDays(weekly: ProgramEvent[][]): { days: number[]; events: ProgramEvent[] }[] {
    const groups = new Map<string, { days: number[]; events: ProgramEvent[] }>();
    weekly.forEach((day, d) => {
        const events = sortEvents(day ?? []);
        const key = JSON.stringify(events.map((e) => [e.time, e.value]));
        const g = groups.get(key);
        if (g) g.days.push(d); else groups.set(key, { days: [d], events });
    });
    return [...groups.values()];
}

/** The weekday (Monday 0) and the minute of the day it is now in a time zone. */
export function zonedNow(zone: string | undefined, now = new Date()): { day: number; minutes: number } {
    const read = (timeZone?: string) => {
        const parts = new Intl.DateTimeFormat('en-GB', { timeZone, weekday: 'short', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).formatToParts(now);
        const of = (type: string) => parts.find((x) => x.type === type)?.value ?? '';
        return { day: WEEKDAYS.indexOf(of('weekday').toLowerCase() as typeof WEEKDAYS[number]), minutes: Number(of('hour')) * 60 + Number(of('minute')) };
    };
    try { return read(zone || undefined); } catch { return read(); }
}

const pad = (n: number) => String(n).padStart(2, '0');

/** YYYY-MM-DD of the day on this device's calendar, not UTC's. */
export const localDay = (d = new Date()) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;

/** HH:MM of a minute of the day. */
export const clock = (minutes: number) => `${pad(Math.floor(minutes / 60))}:${pad(Math.floor(minutes % 60))}`;

export interface PreviewDay { date: string; blocks: Block[]; exception?: string }

/**
 * The next days as the server worked them out, on their dates. The times are
 * read as written: the server sends them in the program's own zone.
 */
export function previewDays(p: Preview, count = 7): PreviewDay[] {
    let value = p.start.in_force ? p.start.value : null;
    const [y, m, d] = p.from.slice(0, 10).split('-').map(Number);
    return Array.from({ length: count }, (_, i) => {
        const date = new Date(Date.UTC(y, m - 1, d + i)).toISOString().slice(0, 10);
        const list = p.transitions.filter((tr) => tr.at.slice(0, 10) === date);
        const start = i === 0 ? clockMinutes(p.from.slice(11, 16)) ?? 0 : 0;
        const blocks = dayBlocks(list.map((tr) => ({ time: tr.at.slice(11, 16), value: tr.value })), value)
            .filter((b) => b.to > start).map((b) => ({ ...b, from: Math.max(b.from, start) }));
        if (list.length) value = list[list.length - 1].value;
        const ex = p.transitions.find((tr) => tr.day === date && tr.source.startsWith('exception:'));
        return { date, blocks, exception: ex && ex.source.slice('exception:'.length) };
    });
}

/** Consecutive days with the same name as one run: a fortnight's closure is one line. */
export function dayRuns(days: { date: string; name?: string }[]): { from: string; to: string; name?: string }[] {
    const out: { from: string; to: string; name?: string }[] = [];
    for (const d of days) {
        const last = out[out.length - 1];
        const next = last && new Date(Date.parse(`${last.to}T00:00:00Z`) + 86_400_000).toISOString().slice(0, 10);
        if (last && next === d.date && (last.name ?? '') === (d.name ?? '')) last.to = d.date;
        else out.push({ from: d.date, to: d.date, name: d.name });
    }
    return out;
}

/** The engine's own notes, which it writes in English: what they say, to be put in the reader's words. */
const DETAILS: [RegExp, string, string[]][] = [
    [/^forced until (\S+?)(?:: (.*))?$/, 'detail_forced', ['until', 'reason']],
    [/^held back by the override of (.*) until (\S+)$/, 'detail_held', ['by', 'until']],
    [/^(\d+) event\(s\) not written in time/, 'detail_missed', ['n']],
    [/^written late: (\d+) event/, 'detail_late', ['n']],
    [/^exception:(.*)$/, 'source_exception', ['name']],
    [/^timeout: driver did not respond$/, 'error_timeout', []],
    // Refused on saving: the reason after it is one of those below.
    [/^(?:step \d+: )?tag (.+?) cannot be written: (.+)$/, 'error_tag', ['tag', 'why']],
    [/^this gateway's driver does not write values \((\w+)\)$/, 'error_driver_read', ['driver']],
    [/^this gateway's driver does not write values \((\w+)\): .* off for this gateway \(writes_enabled\)$/, 'error_writes_off', ['driver']],
    [/^this gateway's driver does not write values \((\w+)\): a calculated tag is computed/, 'error_calculated', ['driver']],
    [/^this gateway's driver does not write values \((\w+)\): meters are read/, 'error_meter', ['driver']],
    [/^this gateway's driver does not write values \((\w+)\): send a downlink/, 'error_downlink', ['driver']],
    [/^this gateway's driver does not write values \((\w+)\): (?:only a present value is commanded|.* points are not commanded)/, 'error_point_read', ['driver']],
];
/** Notes that repeat what the trigger already says. */
const PLAIN = /^(weekly|default|the value in force\b.*|the override ended\b.*|override cancelled\b.*)$/;

/** A note of the log as a text's key with its parameters; the note itself when it is not one of the known ones; null when it adds nothing. */
export function runNote(detail: string | undefined): { key: string; params: Record<string, string> } | string | null {
    if (!detail || PLAIN.test(detail)) return null;
    for (const [re, key, names] of DETAILS) {
        const m = re.exec(detail);
        if (m) return { key, params: Object.fromEntries(names.map((n, i) => [n, m[i + 1] ?? ''])) };
    }
    return detail;
}

/** An empty program of a type. */
export function emptyProgram(type: ValueType = 'number'): Program {
    return { value_type: type, weekly: [[], [], [], [], [], [], []], exceptions: [], options: type === 'enum' ? [{ value: 0, label: 'Off' }, { value: 1, label: 'Comfort' }] : undefined };
}

/** The tone of a log entry's status. */
export const RUN_TONE: Record<Run['status'], StatusTone> = {
    ok: 'good', partial: 'warning', failed: 'critical', skipped: 'neutral', missed: 'warning', running: 'info',
};
