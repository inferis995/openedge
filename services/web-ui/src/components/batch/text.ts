// What the batch pages say in words: limits, conditions, how a phase ends,
// the events of the record, whether it exists. Pure functions, no component here.
import { upperFirst } from '@/lib/text';
import { isAxiosError } from 'axios';
import type { TFunction } from 'i18next';
import type { Batch, BatchEvent, Condition, Phase, PhaseRun, Procedure, RecordField, Write } from '@/api/batch';
import { formatDuration } from '@/lib/mes';
import { fmtNum } from '@/lib/mesFormat';
import { readNumber } from '@/lib/numbers';

export const isMissing = (e: unknown) => isAxiosError(e) && e.response?.status === 404;
/** The usual three tries, but none for what does not exist: it can be said at once. */
export const retryUnlessMissing = (failures: number, e: Error) => failures < 3 && !isMissing(e);

/** What typed gives for a figure that can be read as two: it never goes to the server. */
export const UNREADABLE = 'NaN';

/**
 * A value as the server reads it, from what is typed: "4,2" with the dot, a
 * text as it is. A figure with the thousands separated is none of the two: the
 * server would read 1.500 as one and a half.
 */
export function typed(s: string): string {
    const n = readNumber(s);
    if (n === null) return '';
    const dotted = s.trim().replace(',', '.');
    if (!Number.isNaN(n)) return dotted;
    return dotted === UNREADABLE || !Number.isNaN(Number(dotted)) ? UNREADABLE : s;
}

/** Whether something typed in there is not the number it should be: nothing of it is sent then. */
export const unreadable = (x: unknown): boolean =>
    typeof x === 'object' && x !== null ? Object.values(x).some(unreadable) : x === UNREADABLE || Number.isNaN(x);

/** A value kept as text ("1.5"), written as the language does; anything else as it is. */
export function shown(v: string): string {
    return /^-?\d+\.\d+$/.test(v) ? fmtNum(Number(v), 6) : v;
}

/** "15 min", not "15 min 00 s". */
export const lasting = (seconds: number) => formatDuration(seconds).replace(/ 00 (s|min)$/, '');

const has = (n?: number | null): n is number => n !== undefined && n !== null;

/** Whether a figure is outside its limits (a text is not a figure). */
export function outOf(v: string, min?: number | null, max?: number | null): boolean {
    const n = Number(v);
    return v.trim() !== '' && !Number.isNaN(n) && ((has(min) && n < min) || (has(max) && n > max));
}

/** "Da 6 a 8 °C", "Almeno 6", "Al massimo 8", or nothing. */
export function rangeText(t: TFunction, min?: number | null, max?: number | null, unit?: string): string {
    const u = unit ? ` ${unit}` : '';
    if (has(min) && has(max)) return t('batch.range.both', { min: fmtNum(min, 6), max: fmtNum(max, 6) }) + u;
    if (has(min)) return t('batch.range.min', { min: fmtNum(min, 6) }) + u;
    if (has(max)) return t('batch.range.max', { max: fmtNum(max, 6) }) + u;
    return '';
}

/** The formula by key: with its value in a batch, by name in a recipe. */
export type Formula = Record<string, { name: string; unit?: string; value?: string }>;

export const batchFormula = (b: Batch): Formula => Object.fromEntries((b.parameters ?? []).map((p) => [p.key, p]));
export const recipeFormula = (p: Procedure): Formula => Object.fromEntries(p.formula.map((f) => [f.key, { name: f.name || f.key, unit: f.unit }]));

/** A value of the procedure: written, or taken from the formula ("=temp"). */
export function valueText(v: string, formula: Formula): string {
    if (!v.startsWith('=')) return shown(v);
    const f = formula[v.slice(1)];
    if (!f) return v.slice(1);
    return f.value === undefined ? f.name : [shown(f.value), f.unit].filter(Boolean).join(' ');
}

const OP: Record<Condition['op'], string> = { '==': '=', '!=': '≠', '>': '>', '>=': '≥', '<': '<', '<=': '≤' };

export const conditionText = (c: Condition, formula: Formula) => `${c.tag ?? c.tag_id ?? '?'} ${OP[c.op]} ${valueText(c.value, formula)}`;
export const writeText = (w: Write, formula: Formula) => `${w.tag ?? w.tag_id ?? '?'} = ${valueText(w.value, formula)}`;

/** How a phase ends. */
export function endText(t: TFunction, ph: Phase, formula: Formula): string {
    const c = ph.complete;
    if (c.mode === 'tag' && c.condition) return t('batch.how.tag', { condition: conditionText(c.condition, formula) });
    if (c.mode === 'timer') {
        const v = c.seconds_param ? formula[c.seconds_param]?.value : String(c.seconds ?? 0);
        const time = v !== undefined && !Number.isNaN(Number(v)) ? lasting(Number(v)) : formula[c.seconds_param ?? '']?.name ?? c.seconds_param;
        return t('batch.how.timer', { time });
    }
    return t(`batch.mode.${c.mode}`);
}

/** How a phase ends, in the recipe's sheet: after the word "Ends". */
export function sheetEnd(t: TFunction, ph: Phase, formula: Formula): string {
    const c = ph.complete;
    if (c.mode === 'tag') return t('batch.sheet.end_tag', { condition: c.condition ? conditionText(c.condition, formula) : '?' });
    if (c.mode === 'timer') return c.seconds_param ? t('batch.sheet.end_param', { name: formula[c.seconds_param]?.name ?? c.seconds_param }) : t('batch.sheet.end_timer', { time: lasting(c.seconds ?? 0) });
    if (c.mode === 'confirm') return c.prompt ? t('batch.sheet.end_prompt', { prompt: c.prompt }) : t('batch.sheet.end_confirm');
    return t('batch.sheet.end_download');
}

export const lowerFirst = (s: string) => s.charAt(0).toLocaleLowerCase() + s.slice(1);

/** The value a phase recorded, with its unit, and whether it is out of its limits. */
export function recordOf(p: PhaseRun, key: string): { name: string; text: string; field?: RecordField; out: boolean } {
    const field = p.definition.record?.find((r) => r.key === key);
    const v = p.records[key];
    return { name: field?.name || key, text: [shown(v), field?.unit].filter(Boolean).join(' '), field, out: outOf(v, field?.min, field?.max) };
}

/** The few sentences the server writes by itself, in the reader's language;
 * anything else, and what a person wrote, as it is. */
export function serverText(t: TFunction, s: string): string {
    const nums = (x: string) => x.trim().replace(/-?\d+\.\d+/g, (n) => shown(n));
    if (s === 'a phase failed') return t('batch.said.phase_failed');
    if (s === 'download failed') return t('batch.said.download_failed');
    let m = /^from version (\d+)$/.exec(s);
    if (m) return t('batch.said.from_version', { v: m[1] });
    m = /^(.+) outside (?:(≥|≤) (-?[\d.]+)|(-?[\d.]+)–(-?[\d.]+))$/.exec(s);
    if (m) {
        const [min, max] = m[2] === '≥' ? [Number(m[3]), null] : m[2] === '≤' ? [null, Number(m[3])] : [Number(m[4]), Number(m[5])];
        return t('batch.said.outside', { what: nums(m[1]), limits: lowerFirst(rangeText(t, min, max)) });
    }
    m = /^(.+): ([\d.]+ .*) recorded, planned ([\d.]+ .*) ±([\d.]+)%$/.exec(s);
    if (m) return t('batch.said.material', { name: m[1], done: nums(m[2]), planned: nums(m[3]), pct: nums(m[4]) });
    m = /^phase (.+) has run more than its ([\d.]+) s$/.exec(s);
    if (m) return t('batch.said.timeout', { name: m[1], time: lasting(Number(m[2])) });
    m = /^(?:phase (.+)|\w+): parameters not taken by the unit: (.+)$/.exec(s) ?? /^(\w+) values not taken by the unit: (.+)$/.exec(s);
    if (m) return t('batch.said.not_taken', { what: m[2] });
    return s;
}

const PLACE: Record<string, string> = { 'unit procedure': 'unit', 'formula parameter': 'formula', value: 'record' };
const PROBLEMS: [RegExp, string][] = [
    [/^an equipment class is required$/, 'class'],
    [/^at least one operation$/, 'operations'],
    [/^at least one phase$/, 'phases'],
    [/^a name of 1 to \d+ characters$/, 'name'],
    [/^key "(.*)" is lowercase/, 'key'],
    [/^key "(.*)" is used twice$/, 'key_twice'],
    [/^min above max$/, 'min_max'],
    [/^completion on a tag needs its condition$/, 'condition'],
    [/^a tag of the unit \(tag\) or a tag/, 'tag'],
    [/^the equipment class has no tag "(.*)"$/, 'no_tag'],
    [/^a value$/, 'value'],
    [/^"(.*)" is not a number$/, 'not_number'],
    [/^(?:the timer's parameter )?"(.*)" is not a (?:parameter|number) of the formula$/, 'not_formula'],
    [/^a timer of more than 0/, 'timer'],
    [/^values to record need completion/, 'record_confirm'],
    [/^an article code/, 'article'],
    [/^a quantity of zero/, 'quantity'],
    [/^a tolerance of 0/, 'tolerance'],
    [/^phase "(.*)" is not in the procedure$/, 'no_phase'],
];

/** What a recipe still needs (internal/batch/model.go), in the reader's language;
 * a sentence not known here stays as the server wrote it. */
export function problemText(t: TFunction, s: string): string {
    if (s === 'the procedure needs at least one unit procedure') return upperFirst(t('batch.problem.empty'));
    const at = s.indexOf(': ');
    if (at < 0) return s;
    const where = s.slice(0, at).replace(/ \([^)]*\)$/, '').split(', ').map((x) => {
        const m = /^(unit procedure|formula parameter|value|operation|phase|material|parameters|on_hold|on_restart|on_stop|on_abort) (\d+)$/.exec(x);
        if (m) return t(`batch.problem.at.${PLACE[m[1]] ?? m[1]}`, { n: m[2] });
        return x === 'condition' || x === 'completion' ? t(`batch.problem.at.${x}`) : null;
    });
    const what = PROBLEMS.map(([re, key]) => [re.exec(s.slice(at + 2)), key] as const).find(([m]) => m);
    if (!what || where.includes(null)) return s;
    return `${upperFirst(where.join(', '))}: ${t(`batch.problem.${what[1]}`, { key: what[0]?.[1] })}`;
}

/** What an event of the record says, in a line: nothing of its data is left out that a reviewer looks for. */
export function eventText(t: TFunction, e: BatchEvent, b: Batch): string {
    const d = e.data;
    const s = (k: string) => (d[k] === undefined || d[k] === null || d[k] === '' ? '' : String(d[k]));
    const lower = (x: string) => x.toLocaleLowerCase();
    const move = (label: (x: string) => string) => (s('to') ? s('from') ? t('batch.was', { to: label(s('to')), from: lower(label(s('from'))) }) : label(s('to')) : '');
    const state = (x: string) => t(`batch.state.${x}`, x);
    const signed = s('signature_id') && t('batch.signed');
    const parts: (string | false)[] = [];
    switch (e.kind) {
        case 'created':
            parts.push(s('recipe') && `${s('recipe')} ${t('batch.version', { v: s('version') })}`, s('size') && `${fmtNum(Number(s('size')), 3)} ${s('uom')}`.trim());
            break;
        case 'command':
            parts.push(t(`batch.command.${s('command')}`, s('command')), move(state), serverText(t, s('reason')));
            break;
        case 'state':
        case 'phase':
            parts.push(move(e.kind === 'phase' ? (x) => t(`batch.phase_state.${x}`, x) : state), s('seconds') && formatDuration(Number(s('seconds'))), serverText(t, s('reason')));
            break;
        case 'order':
            parts.push(s('order'), move((x) => t(`mes.status.${x}`, x)), s('error'));
            break;
        case 'deviation':
            parts.push(s('severity') && t(`batch.severity.${s('severity')}`, s('severity')), s('kind') && lower(t(`batch.deviation_kind.${s('kind')}`, s('kind'))),
                s('kind') === 'manual' ? s('description') : serverText(t, s('description')));
            break;
        case 'parameter':
            parts.push(`${s('name') || s('key')}: ${t('batch.was', { to: [shown(s('to')), s('unit')].filter(Boolean).join(' '), from: shown(s('from')) })}`, s('reason'));
            break;
        case 'material':
            parts.push(s('name'), `${fmtNum(Number(s('quantity')), 3)} ${s('uom')}`.trim(), s('lot') && `${lowerFirst(t('batch.lot'))} ${s('lot')}`);
            break;
        default:
            parts.push(s('resolution'), s('text'), s('comment'), s('reason'));
    }
    if (Array.isArray(d.values)) {
        for (const v of d.values as { alias?: string; tag_id: number; value: string; ok: boolean }[]) {
            parts.push(`${v.alias ?? v.tag_id} = ${shown(String(v.value))}${v.ok ? '' : ` (${t('batch.not_taken')})`}`);
        }
    } else if (d.values && typeof d.values === 'object') {
        const p = b.phases?.find((x) => x.key === e.phase_key);
        for (const [k, v] of Object.entries(d.values as Record<string, string>)) {
            const f = p?.definition.record?.find((r) => r.key === k);
            parts.push(`${f?.name ?? k} ${[shown(String(v)), f?.unit].filter(Boolean).join(' ')}`);
        }
    }
    parts.push(signed);
    return parts.filter(Boolean).join(', ');
}
