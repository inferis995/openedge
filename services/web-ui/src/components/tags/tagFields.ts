// The fields of a tag: one list for the form, the bulk change, the history of
// changes and the import. Names and choices are in tags.fields and
// tags.choices; the limits are the server's (internal/models/tag.go).
import type { TFunction } from 'i18next';
import axios from 'axios';
import i18n from '@/i18n';
import { formatApiError } from '@/lib/api-error-handler';
import { storageErrors, storageOfTag } from '@/lib/storageSettings';
import { TAG_DATA_TYPES, type Tag, type TagDataType, type TagFields } from '@/types';
import { isReadOnlyAddress, takesScanRate } from './addresses';

export type FieldName = keyof TagFields;
type Kind = 'text' | 'number' | 'integer' | 'bool' | 'choice' | 'labels' | 'points';
/** unit and raw are the tag's own: what it is converted to and from. */
export type FieldUnit = 'ms' | 's' | '%' | 'unit' | 'raw';

export interface TagField {
    name: FieldName;
    kind: Kind;
    group: 'reading' | 'conversion' | 'display' | 'history' | 'writing';
    unit?: FieldUnit;
    /** What is stored for 1 of what is shown. */
    factor?: number;
    choices?: readonly string[];
    /** null is a value: what it means is tags.empty.<name>. */
    empty?: boolean;
    /** For a text, max is how long it can be. */
    min?: number;
    max?: number;
    /** Only a number, or only a BOOL, has it. */
    only?: 'number' | 'bool';
}

export const TAG_FIELDS: readonly TagField[] = [
    { name: 'data_type', kind: 'choice', group: 'reading', choices: TAG_DATA_TYPES },
    { name: 'enabled', kind: 'bool', group: 'reading' },
    { name: 'scan_rate_ms', kind: 'integer', group: 'reading', unit: 'ms', empty: true, min: 50, max: 86_400_000 },
    { name: 'stale_after_s', kind: 'integer', group: 'reading', unit: 's', empty: true, min: 1, max: 31_622_400 },
    { name: 'publish_deadband', kind: 'number', group: 'reading', unit: 'unit', min: 0, only: 'number' },
    { name: 'byte_order', kind: 'choice', group: 'reading', choices: ['', 'ABCD', 'CDAB', 'BADC', 'DCBA'] },

    { name: 'scaling_enabled', kind: 'bool', group: 'conversion', only: 'number' },
    { name: 'scaling_mode', kind: 'choice', group: 'conversion', choices: ['linear', 'sqrt', 'table'], only: 'number' },
    { name: 'scaling_raw_min', kind: 'number', group: 'conversion', unit: 'raw', only: 'number' },
    { name: 'scaling_raw_max', kind: 'number', group: 'conversion', unit: 'raw', only: 'number' },
    { name: 'scaling_eu_min', kind: 'number', group: 'conversion', unit: 'unit', only: 'number' },
    { name: 'scaling_eu_max', kind: 'number', group: 'conversion', unit: 'unit', only: 'number' },
    { name: 'scaling_table', kind: 'points', group: 'conversion', only: 'number' },
    { name: 'scaling_clamp', kind: 'bool', group: 'conversion', only: 'number' },
    { name: 'scaling_cutoff', kind: 'number', group: 'conversion', unit: '%', min: 0, max: 99.99, only: 'number' },
    { name: 'raw_fault_low', kind: 'number', group: 'conversion', unit: 'raw', empty: true, only: 'number' },
    { name: 'raw_fault_high', kind: 'number', group: 'conversion', unit: 'raw', empty: true, only: 'number' },
    { name: 'filter_s', kind: 'number', group: 'conversion', unit: 's', min: 0, max: 3600, only: 'number' },
    { name: 'invert', kind: 'bool', group: 'conversion', only: 'bool' },

    { name: 'description', kind: 'text', group: 'display', max: 500 },
    { name: 'eu_unit', kind: 'text', group: 'display', max: 32 },
    { name: 'eu_decimals', kind: 'integer', group: 'display', min: 0, max: 10, only: 'number' },
    { name: 'value_labels', kind: 'labels', group: 'display' },

    { name: 'historize', kind: 'bool', group: 'history' },
    { name: 'historize_mode', kind: 'choice', group: 'history', choices: ['change', 'all', 'interval'] },
    { name: 'historize_deadband', kind: 'number', group: 'history', unit: 'unit', min: 0, only: 'number' },
    { name: 'historize_min_interval_ms', kind: 'number', group: 'history', unit: 's', factor: 1000, min: 0, max: 86_400_000 },
    { name: 'historize_max_interval_s', kind: 'integer', group: 'history', unit: 's', empty: true, min: 0, max: 31_536_000 },
    { name: 'trend_line', kind: 'choice', group: 'history', choices: ['auto', 'linear', 'step'] },

    { name: 'write_access', kind: 'choice', group: 'writing', choices: ['none', 'operate', 'admin'] },
    { name: 'write_min', kind: 'number', group: 'writing', unit: 'unit', empty: true, only: 'number' },
    { name: 'write_max', kind: 'number', group: 'writing', unit: 'unit', empty: true, only: 'number' },
];

const BY_NAME = new Map<string, TagField>(TAG_FIELDS.map((f) => [f.name, f]));
export const tagField = (name: string) => BY_NAME.get(name);

export const isNumeric = (type: TagDataType) => type !== 'BOOL' && type !== 'STRING';
export const isInteger = (type: TagDataType) => isNumeric(type) && type !== 'REAL' && type !== 'LREAL';
export const concerns = (f: TagField, type: TagDataType) => !f.only || f.only === (type === 'BOOL' ? 'bool' : isNumeric(type) ? 'number' : null);

/** A new tag, as the server fills it in. */
export const NEW_TAG: TagFields = {
    code: '', alias: '', description: '', data_type: 'REAL', byte_order: '', json_path: null, sort_order: 0,
    enabled: true, scan_rate_ms: null, stale_after_s: null, publish_deadband: 0,
    historize: false, historize_mode: 'change', historize_deadband: 0, historize_min_interval_ms: 0, historize_max_interval_s: null, trend_line: 'auto',
    scaling_enabled: false, scaling_mode: 'linear', scaling_raw_min: 0, scaling_raw_max: 100, scaling_eu_min: 0, scaling_eu_max: 100,
    scaling_clamp: true, scaling_cutoff: 0, scaling_table: [], raw_fault_low: null, raw_fault_high: null, filter_s: 0, invert: false,
    eu_unit: '', eu_decimals: 2, value_labels: {},
    write_access: 'operate', write_min: null, write_max: null,
};

/** The fields a person gives a tag, with something in every one. */
export function fieldsOf(tag: Partial<TagFields>): TagFields {
    const out = { ...NEW_TAG } as Record<string, unknown>;
    for (const name of Object.keys(NEW_TAG)) {
        const v = tag[name as FieldName];
        if (v !== undefined) out[name] = v;
    }
    return out as unknown as TagFields;
}

/** What is different in b: the only thing a change sends. */
export function changedFields(a: TagFields, b: TagFields): Partial<TagFields> {
    const same = (x: unknown, y: unknown) => JSON.stringify(x) === JSON.stringify(y);
    return Object.fromEntries(Object.entries(b).filter(([name, v]) => !same(v, a[name as FieldName])));
}

export type Problem = { code: string; values?: Record<string, unknown> };
export type Problems = Partial<Record<FieldName, Problem>>;

const num = (v: number) => v.toLocaleString(i18n.language, { maximumFractionDigits: 10, useGrouping: false });

/** What is wrong with a conversion table. */
function tableProblem(table: readonly (readonly [number, number])[]): Problem | undefined {
    const bad = table.findIndex(([raw, eu]) => !Number.isFinite(raw) || !Number.isFinite(eu));
    const back = table.findIndex(([raw], i) => i > 0 && raw <= table[i - 1][0]);
    if (table.length < 2) return { code: 'few_points' };
    if (bad >= 0) return { code: 'point_incomplete', values: { n: bad + 1 } };
    return back >= 0 ? { code: 'points_order', values: { n: back + 1 } } : undefined;
}

/** What is wrong with the names of the values: one written twice has a space after it (LabelsEditor). */
function statesProblem(states: Record<string, string>): Problem | undefined {
    const values = Object.keys(states);
    if (values.some((v) => !v || !Number.isFinite(Number(v)))) return { code: 'bad_state' };
    const twice = values.find((v) => v !== v.trim());
    return twice === undefined ? undefined : { code: 'state_twice', values: { value: num(Number(twice)) } };
}

/** What is wrong with one value: NaN stands for a text that is not a number. */
export function valueProblem(f: TagField, v: unknown): Problem | undefined {
    if (f.kind === 'points') return tableProblem((v as TagFields['scaling_table']) ?? []);
    if (f.kind === 'labels') return statesProblem((v as TagFields['value_labels']) ?? {});
    if (f.kind !== 'number' && f.kind !== 'integer') return undefined;
    if (v === null || v === undefined) return f.empty ? undefined : { code: 'required' };
    if (typeof v !== 'number' || Number.isNaN(v)) return { code: 'bad_number' };
    if (f.kind === 'integer' && !Number.isInteger(v)) return { code: 'not_whole' };
    const { min = -Infinity, max = Infinity, factor = 1 } = f;
    if (v < min || v > max) {
        return Number.isFinite(max) ? { code: 'out_of_limits', values: { min: num(min / factor), max: num(max / factor) } } : { code: 'negative' };
    }
    return undefined;
}

/** Whether the form of a tag of this driver shows the field, as the tag is now. */
function shown(f: TagField, t: TagFields, driver: string): boolean {
    if (!concerns(f, t.data_type)) return false;
    switch (f.name) {
        case 'scan_rate_ms': return takesScanRate(driver);
        case 'scaling_raw_min': case 'scaling_raw_max': case 'scaling_eu_min': case 'scaling_eu_max': return t.scaling_enabled && t.scaling_mode !== 'table';
        case 'scaling_table': return t.scaling_enabled && t.scaling_mode === 'table';
        case 'scaling_cutoff': return t.scaling_enabled;
        case 'value_labels': return t.data_type !== 'STRING';
        case 'historize_deadband': case 'historize_max_interval_s': return t.historize && t.historize_mode === 'change';
        case 'historize_min_interval_ms': return t.historize && t.historize_mode !== 'all';
        case 'write_min': case 'write_max': return t.write_access !== 'none' && !isReadOnlyAddress(driver, t.code);
        default: return true;
    }
}

/** What is wrong with a tag, next to the field it is about. */
export function tagProblems(t: TagFields, driver = ''): Problems {
    const out: Problems = {};
    if (!t.alias.trim()) out.alias = { code: 'required' };
    if (!t.code.trim()) out.code = { code: 'required' };
    for (const f of TAG_FIELDS) {
        const p = shown(f, t, driver) ? valueProblem(f, t[f.name]) : undefined;
        if (p) out[f.name] = p;
    }
    if (t.historize) {
        const { min_interval_ms: least, max_interval_s: most } = storageErrors(storageOfTag(t));
        if (least === 'interval_missing') out.historize_min_interval_ms ??= { code: least };
        if (most === 'max_below_min' && t.historize_mode === 'change') out.historize_max_interval_s ??= { code: most };
    }
    if (!isNumeric(t.data_type)) return out;
    if (t.scaling_enabled && t.scaling_mode !== 'table') {
        if (t.scaling_raw_min === t.scaling_raw_max && !out.scaling_raw_max) out.scaling_raw_max = { code: 'empty_range' };
        if (t.scaling_eu_min === t.scaling_eu_max && !out.scaling_eu_max) out.scaling_eu_max = { code: 'empty_range' };
    }
    if (t.raw_fault_low !== null && t.raw_fault_high !== null && t.raw_fault_low >= t.raw_fault_high) out.raw_fault_high ??= { code: 'not_above' };
    if (t.write_min !== null && t.write_max !== null && t.write_min > t.write_max) out.write_max ??= { code: 'not_above' };
    return out;
}

/** The tag as it is sent. What the form no longer shows, and is wrong, goes back to its start: nobody could see it to put it right. */
export function fitted(t: TagFields, driver = ''): TagFields {
    const out = { ...t, code: t.code.trim(), alias: t.alias.trim(), json_path: t.json_path?.trim() || null };
    for (const f of TAG_FIELDS) {
        const unused = f.name === 'scaling_table' && !t.scaling_table?.length;
        if (!shown(f, t, driver) && !unused && valueProblem(f, t[f.name])) Object.assign(out, { [f.name]: NEW_TAG[f.name] });
    }
    // An interval of nothing is refused with the history off too.
    if (!t.historize && t.historize_mode === 'interval' && !out.historize_min_interval_ms) out.historize_mode = NEW_TAG.historize_mode;
    if (!isNumeric(t.data_type)) return { ...out, scaling_enabled: false, raw_fault_low: null, raw_fault_high: null, write_min: null, write_max: null };
    if (!shown(tagField('write_max')!, t, driver) && out.write_min !== null && out.write_max !== null && out.write_min > out.write_max) out.write_min = out.write_max = null;
    return out;
}

/** A setting the server refuses, in the answer to a form or in a row of a preview. */
export interface Refusal {
    code: string;
    field?: string;
    min?: number;
    max?: number;
    /** The server's own sentence. */
    value?: string;
}

/** What the server refused of a tag; null when it said no for something else. */
export function refusalOf(err: unknown): Refusal | null {
    const { message, code } = formatApiError(err);
    const { field, min, max } = (axios.isAxiosError<Partial<Refusal>>(err) && err.response?.data) || {};
    return code && (field || code === 'invalid') ? { code, field, min, max, value: message } : null;
}

const SAID_BY_THE_CODE = ['required', 'negative', 'bad_choice', 'control_character', 'taken', 'not_above', 'empty_range'];

/** What is wrong with a refused setting: in the words of the form, or else in the server's. */
export function refusalProblem({ code, field = '', min, max, value }: Refusal): Problem {
    const factor = tagField(field)?.factor ?? 1;
    if (SAID_BY_THE_CODE.includes(code)) return { code };
    if (code === 'too_long' && max !== undefined) return { code, values: { max: num(max) } };
    if (code === 'out_of_range' && min !== undefined && max !== undefined) return { code: 'out_of_limits', values: { min: num(min / factor), max: num(max / factor) } };
    return { code: 'refused', values: { message: (value || code).replace(/^address: /, '') } };
}

/** A refusal in a line of its own: what it is about, then why. */
export function refusalText(t: TFunction, r: Refusal, about = r.field && fieldName(t, r.field)): string {
    const why = (problemText(t, refusalProblem(r)) ?? '').replace(/\.$/, '');
    return about ? `${about}: ${why.charAt(0).toLowerCase()}${why.slice(1)}` : why;
}

/** What is wrong, in words. */
export const problemText = (t: TFunction, p: Problem | undefined): string | undefined => p && t(`tags.problem.${p.code}`, p.values ?? {});

export const fieldName = (t: TFunction, name: string): string => t(`tags.fields.${name}`, { defaultValue: name });

const unitText = (u: FieldUnit | undefined, tagUnit?: string) => (u === 'unit' ? tagUnit ?? '' : !u || u === 'raw' ? '' : u);

/** The value of a field in words, as the form would show it. */
export function fieldText(t: TFunction, name: string, value: unknown, tagUnit?: string): string {
    const f = tagField(name);
    if (value === null || value === undefined || value === '') {
        return f?.empty || f?.name === 'byte_order' ? t(`tags.empty.${name}`) : '–';
    }
    if (typeof value === 'boolean') return t(value ? 'common.yes' : 'common.no');
    if (typeof value === 'number') return [num(value / (f?.factor ?? 1)), unitText(f?.unit, tagUnit)].filter(Boolean).join(' ');
    if (Array.isArray(value)) return value.length ? value.map((p: [number, number]) => `${num(p[0])} = ${num(p[1])}`).join('; ') : '–';
    if (typeof value === 'object') return Object.entries(value).map(([k, v]) => `${k} = ${String(v)}`).join('; ') || '–';
    if (f?.kind === 'choice' && name !== 'data_type') return t(`tags.choices.${name}.${String(value)}`, { defaultValue: String(value) });
    if (name.endsWith('_until') || name.endsWith('_at')) return new Date(String(value)).toLocaleString(i18n.language, { dateStyle: 'short', timeStyle: 'short' });
    return String(value);
}

/** The value a tag is held at by hand now, or null: one whose time is over counts no more. */
export function forcedNow(tag: Pick<Tag, 'forced_value' | 'forced_until'>, now = Date.now()): string | null {
    return tag.forced_value !== null && tag.forced_value !== undefined && (!tag.forced_until || Date.parse(tag.forced_until) > now) ? tag.forced_value : null;
}
