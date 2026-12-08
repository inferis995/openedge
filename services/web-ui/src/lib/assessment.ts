// The interview of an assessment as pure functions: which questions apply
// (per zone up to its target level for IEC 62443), in which order, how far
// the interview is, what a key does, how answers waiting to be sent are
// merged. The page holds the state; these hold the rules, and the tests
// check them without a browser.
import type { Answer, AnswerInput, AnswerValue, Framework, Question, Text, Zone } from '@/api/assessment';

/** A question as the interview walks it: in a zone for IEC 62443. */
export interface Item {
    key: string;
    framework: Framework;
    question: Question;
    zone: Zone | null;
    domain: string;
}

export const answerKey = (framework: string, questionId: string, zoneId: number) => `${framework}|${questionId}|${zoneId}`;

/** The text in the interface language: Italian for "it…", English otherwise. */
export function tx(t: Text | undefined, lang: string | undefined): string {
    if (!t) return '';
    return (lang ?? '').toLowerCase().startsWith('it') ? t.it || t.en : t.en || t.it;
}

/**
 * Every question that applies, in the order of the interview: framework by
 * framework; a zone-scoped framework zone by zone, each zone up to its
 * target security level, domain by domain.
 */
export function buildItems(frameworks: Framework[], zones: Zone[]): Item[] {
    const out: Item[] = [];
    for (const f of frameworks) {
        const order = new Map(f.domains.map((d, i) => [d.key, i]));
        const qs = [...f.questions].sort((a, b) => (order.get(a.domain) ?? 99) - (order.get(b.domain) ?? 99));
        if (f.zone_scoped) {
            for (const z of zones) {
                for (const q of qs) {
                    if ((q.sl ?? 0) <= z.sl_target) out.push({ key: answerKey(f.key, q.id, z.id), framework: f, question: q, zone: z, domain: q.domain });
                }
            }
        } else {
            for (const q of qs) out.push({ key: answerKey(f.key, q.id, 0), framework: f, question: q, zone: null, domain: q.domain });
        }
    }
    return out;
}

/** An answer counts as given: a value (or n/a), or a maturity for a maturity question. */
export function isAnswered(q: Question, a: Partial<Answer> | undefined): boolean {
    if (!a || a.skipped) return false;
    if (a.value === 'na') return true;
    if (q.answer === 'maturity') return a.maturity != null;
    return !!a.value;
}

export interface Progress { done: number; total: number; flagged: number; skipped: number; pct: number }

export function progress(items: Item[], answers: Record<string, Partial<Answer>>): Progress {
    let done = 0;
    let flagged = 0;
    let skipped = 0;
    for (const it of items) {
        const a = answers[it.key];
        if (isAnswered(it.question, a)) done++;
        if (a?.flagged) flagged++;
        if (a?.skipped) skipped++;
    }
    return { done, total: items.length, flagged, skipped, pct: items.length ? Math.round((100 * done) / items.length) : 0 };
}

/** The next question not answered after index (wrapping), or -1. */
export function nextUnanswered(items: Item[], answers: Record<string, Partial<Answer>>, from: number): number {
    for (let i = 1; i <= items.length; i++) {
        const j = (from + i) % items.length;
        if (!isAnswered(items[j].question, answers[items[j].key]) && !answers[items[j].key]?.skipped) return j;
    }
    return -1;
}

/** What a key does in the interview. */
export type KeyAction =
    | { kind: 'value'; value: AnswerValue }
    | { kind: 'maturity'; level: number }
    | { kind: 'next' }
    | { kind: 'prev' }
    | { kind: 'next_unanswered' }
    | { kind: 'flag' }
    | { kind: 'skip' }
    | { kind: 'notes' }
    | { kind: 'help' };

/**
 * The keyboard: y or s ("sì") yes, p partial, n no, x or a not
 * applicable; 0–5 a maturity level; → / j / Enter next, ← / k previous,
 * u the next question to answer, f flag, - skip, e notes, ? help. Keys
 * typed in a field are the field's.
 */
export function keyAction(key: string, inField: boolean, q: Question | undefined): KeyAction | null {
    if (inField) return null;
    const k = key.length === 1 ? key.toLowerCase() : key;
    switch (k) {
        case 'y':
        case 's':
            return q?.answer === 'maturity' ? null : { kind: 'value', value: 'yes' };
        case 'p':
            return q?.answer === 'maturity' ? null : { kind: 'value', value: 'partial' };
        case 'n':
            return q?.answer === 'maturity' ? null : { kind: 'value', value: 'no' };
        case 'x':
        case 'a':
            return { kind: 'value', value: 'na' };
        case 'ArrowRight':
        case 'j':
        case 'Enter':
            return { kind: 'next' };
        case 'ArrowLeft':
        case 'k':
            return { kind: 'prev' };
        case 'u':
            return { kind: 'next_unanswered' };
        case 'f':
            return { kind: 'flag' };
        case '-':
            return { kind: 'skip' };
        case 'e':
            return { kind: 'notes' };
        case '?':
            return { kind: 'help' };
    }
    if (/^[0-5]$/.test(k)) return { kind: 'maturity', level: Number(k) };
    return null;
}

/**
 * Patches waiting to be sent, merged per answer: the later patch's fields
 * win, the latest time is kept. Sending the merge is the same as sending
 * them in order.
 */
export function mergePatches(queue: AnswerInput[]): AnswerInput[] {
    const by = new Map<string, AnswerInput>();
    for (const p of queue) {
        const k = answerKey(p.framework, p.question_id, p.zone_id);
        const prev = by.get(k);
        if (!prev) {
            by.set(k, { ...p });
            continue;
        }
        const merged: AnswerInput = { ...prev };
        for (const [f, v] of Object.entries(p) as [keyof AnswerInput, unknown][]) {
            if (v !== undefined) (merged as unknown as Record<string, unknown>)[f] = v;
        }
        if (prev.client_at && p.client_at && prev.client_at > p.client_at) merged.client_at = prev.client_at;
        by.delete(k);
        by.set(k, merged);
    }
    return [...by.values()];
}

/** Applies a patch to an answer (what the screen shows before the server answers). */
export function applyPatch(q: Question, a: Partial<Answer> | undefined, p: AnswerInput): Partial<Answer> {
    const out: Partial<Answer> = { ...(a ?? {}), framework: p.framework, question_id: p.question_id, zone_id: p.zone_id };
    let answered = false;
    if (p.value !== undefined) {
        out.value = p.value;
        answered = true;
    }
    if (p.maturity !== undefined) {
        out.maturity = p.maturity < 0 ? null : p.maturity;
        answered = true;
    }
    if (q.answer === 'maturity' && out.value !== 'na') {
        const m = out.maturity;
        out.value = m == null ? '' : m >= 4 ? 'yes' : m >= 1 ? 'partial' : 'no';
    }
    if (p.notes !== undefined) out.notes = p.notes;
    if (p.flagged !== undefined) out.flagged = p.flagged;
    if (p.skipped !== undefined) out.skipped = p.skipped;
    if (answered && out.value) {
        out.skipped = false;
        out.carried = false;
    }
    return out;
}

/** Backoff for a failed send: 1 s, 2 s, 4 s… at most a minute. */
export function retryDelay(attempt: number): number {
    return Math.min(60_000, 1000 * 2 ** Math.max(0, attempt));
}

/** A colour tone for a compliance %. */
export function complianceTone(v: number | null | undefined): 'good' | 'warning' | 'critical' | undefined {
    if (v == null) return undefined;
    if (v >= 75) return 'good';
    if (v >= 50) return 'warning';
    return 'critical';
}

export function fmtPct(v: number | null | undefined, lang: string): string {
    if (v == null) return '—';
    return new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(v);
}

/** A file name for a download. */
export function fileName(number: string, suffix: string): string {
    return `${number.toLowerCase()}-${suffix}`;
}
