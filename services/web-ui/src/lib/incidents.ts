// The NIS2 incident pages' logic, kept apart from React so it is tested on
// its own (src/lib/incidents.test.ts): the countdown of a deadline, its
// tone, the stage to prepare now, the significance helper's reading.
import type { Answer, Criterion, Deadline, Incident, Stage, Suggestion } from '@/api/incidents';
import type { StatusTone } from '@/lib/status';

/** Seconds left to a deadline at `now` (negative once passed). */
export function remainingSeconds(dueAt: string | undefined, now: number): number | null {
    if (!dueAt) return null;
    return Math.round((Date.parse(dueAt) - now) / 1000);
}

/**
 * A countdown in words: "23 h 14 min", "2 g 5 h", "45 min"; with a minus
 * sign once the deadline passed. Units in the language's short form.
 */
export function formatCountdown(seconds: number, lang: string): string {
    const neg = seconds < 0;
    let s = Math.abs(seconds);
    const d = Math.floor(s / 86400);
    s -= d * 86400;
    const h = Math.floor(s / 3600);
    s -= h * 3600;
    const m = Math.floor(s / 60);
    const day = lang.startsWith('it') ? 'g' : 'd';
    let out: string;
    if (d > 0) out = `${d} ${day} ${h} h`;
    else if (h > 0) out = `${h} h ${String(m).padStart(2, '0')} min`;
    else out = `${m} min`;
    return neg ? `−${out}` : out;
}

/**
 * The tone of a deadline: overdue critical, within `warnHours` warning,
 * pending info, met good, late warning, the rest neutral.
 */
export function deadlineTone(d: Pick<Deadline, 'state' | 'due_at'>, now: number, warnHours = 6): StatusTone {
    switch (d.state) {
        case 'overdue':
            return 'critical';
        case 'met':
            return 'good';
        case 'late':
            return 'warning';
        case 'pending': {
            const r = remainingSeconds(d.due_at, now);
            if (r !== null && r <= 0) return 'critical';
            if (r !== null && r <= warnHours * 3600) return 'warning';
            return 'info';
        }
        default:
            return 'neutral';
    }
}

/** The live state of a pending deadline: it may have passed since it was fetched. */
export function liveState(d: Deadline, now: number): Deadline['state'] {
    if (d.state === 'pending') {
        const r = remainingSeconds(d.due_at, now);
        if (r !== null && r < 0) return 'overdue';
    }
    return d.state;
}

/**
 * The stage to prepare now: the overdue or pending deadline due first; when
 * none, the next one not sent yet that will be required (the final report
 * of a recovered incident), else null.
 */
export function stageNow(x: Pick<Incident, 'deadlines' | 'status' | 'significant'>): Stage | null {
    if (x.status === 'dismissed' || x.significant === false) return null;
    const open = x.deadlines.filter((d) => (d.state === 'pending' || d.state === 'overdue') && d.due_at);
    open.sort((a, b) => Date.parse(a.due_at as string) - Date.parse(b.due_at as string));
    if (open.length > 0) return open[0].stage;
    const waiting = x.deadlines.find((d) => d.state === 'waiting' && d.required && !d.submitted_at);
    return waiting ? waiting.stage : null;
}

/**
 * The significance helper's reading of answers, as the server computes it
 * (internal/nis2/significance.go): a yes to a binding criterion suggests
 * significant; unknown binding criteria, or a yes to guidance alone, ask to
 * keep assessing.
 */
export function suggest(criteria: Criterion[], answers: Record<string, Answer | undefined>, essential: boolean): Suggestion {
    const reasons: string[] = [];
    const unknown: string[] = [];
    let binding = false;
    let guidance = false;
    for (const c of criteria) {
        if (c.essential_only && !essential) continue;
        const v = answers[c.key];
        if (v === 'yes') {
            reasons.push(c.key);
            if (c.binding) binding = true;
            else guidance = true;
        } else if (v !== 'no' && c.binding) {
            unknown.push(c.key);
        }
    }
    const verdict = binding ? 'significant' : unknown.length > 0 || guidance ? 'to_assess' : 'not_significant';
    return { verdict, reasons, unknown };
}

/** A datetime-local value (the browser's zone) from an ISO time. */
export function toLocalInput(iso: string | undefined): string {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    const pad = (n: number) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** An ISO time from a datetime-local value (the browser's zone). */
export function fromLocalInput(v: string): string | undefined {
    if (!v) return undefined;
    const d = new Date(v);
    return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}

/** The draft as plain text, to paste into the authority's form. */
export function draftText(d: { stage_name: string; number: string; reference: string; entity: { label: string; value: string }[];
    fields: { label: string; value: string }[] }): string {
    const lines = [`${d.stage_name} — ${d.number}`, d.reference, ''];
    for (const f of [...d.entity, ...d.fields]) lines.push(`${f.label}: ${f.value || '—'}`);
    return lines.join('\n');
}
