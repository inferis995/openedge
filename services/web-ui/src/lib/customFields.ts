// Custom fields on the client: labels in the user's language, values
// formatted for reading, who may change what, the lock of a state, the
// fields grouped in their sections. The server checks every write
// (internal/customfields); these mirror its rules so a form says what is
// wrong before it is sent.
import type { CustomEntity, CustomFieldDef, CustomOption, CustomRole, CustomValues } from '@/api/customFields';
import { numberOrNull } from '@/lib/numbers';

/** The entities members write (an operator's lot, stop, sample, operation, a technician's work order). */
export const MEMBER_WRITES: CustomEntity[] = ['order_operation', 'lot', 'work_order', 'downtime_event', 'quality_sample', 'nonconformity'];

const isEn = (lang: string) => lang.startsWith('en');

export function fieldLabel(d: Pick<CustomFieldDef, 'label' | 'label_en'>, lang: string): string {
    return isEn(lang) && d.label_en ? d.label_en : d.label;
}

export function fieldHelp(d: Pick<CustomFieldDef, 'help' | 'help_en'>, lang: string): string {
    return (isEn(lang) && d.help_en ? d.help_en : d.help) ?? '';
}

export function optionLabel(o: CustomOption, lang: string): string {
    return isEn(lang) && o.label_en ? o.label_en : o.label;
}

export function sees(d: CustomFieldDef, role: CustomRole): boolean {
    return d.visible_roles.length === 0 || d.visible_roles.includes(role) || (role === 'admin' && d.visible_roles.includes('user'));
}

/** Whether a role may change a field (any state): the server's rule. */
export function canEdit(d: CustomFieldDef, role: CustomRole): boolean {
    if (!sees(d, role)) return false;
    if (role === 'admin') return true;
    if (d.editable_roles.length === 0) return MEMBER_WRITES.includes(d.entity);
    return d.editable_roles.includes(role);
}

export function lockedIn(d: CustomFieldDef, state?: string): boolean {
    return !!state && d.locked_states.includes(state);
}

export function isEmpty(v: unknown): boolean {
    return v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0);
}

/** The fields in their sections, in order: [section name ('' for none), fields]. */
export function bySection(defs: CustomFieldDef[]): [string, CustomFieldDef[]][] {
    const out: [string, CustomFieldDef[]][] = [];
    for (const d of [...defs].sort((a, b) => a.position - b.position)) {
        const s = d.section ?? '';
        const hit = out.find(([name]) => name === s);
        if (hit) hit[1].push(d);
        else out.push([s, [d]]);
    }
    // Fields without a section first, the named sections after.
    return out.sort(([a], [b]) => (a === '' ? -1 : b === '' ? 1 : 0));
}

/**
 * A number the language's way, thousands always grouped (1.234,5 in Italian,
 * 1,234.5 in English): what the server writes in CSVs and reports.
 */
function numberFormat(lang: string, decimals?: number | null) {
    return {
        format(n: number): string {
            const fixed = decimals === undefined || decimals === null ? String(Number(n.toFixed(6))) : n.toFixed(decimals);
            const [int, frac] = fixed.replace('-', '').split('.');
            const [th, dec] = isEn(lang) ? [',', '.'] : ['.', ','];
            const grouped = int.replace(/\B(?=(\d{3})+(?!\d))/g, th);
            return (n < 0 && Number(fixed) !== 0 ? '-' : '') + grouped + (frac ? dec + frac : '');
        },
    };
}

/**
 * A value as a person reads it: the option's label, the number with its
 * unit in the language's way, a date as the language writes it, a link's
 * code (links: the labels found by id).
 */
export function formatValue(d: CustomFieldDef, v: unknown, lang: string, links?: Record<number, string>): string {
    if (isEmpty(v)) return '';
    switch (d.type) {
        case 'number':
        case 'integer': {
            const n = typeof v === 'number' ? v : Number(v);
            if (Number.isNaN(n)) return String(v);
            const s = numberFormat(lang, d.type === 'integer' ? 0 : d.decimals).format(n);
            return d.unit ? `${s} ${d.unit}` : s;
        }
        case 'boolean':
            return v ? (isEn(lang) ? 'Yes' : 'Sì') : 'No';
        case 'date': {
            const [y, m, day] = String(v).split('-');
            return y && m && day ? (isEn(lang) ? `${day}/${m}/${y}` : `${day}/${m}/${y}`) : String(v);
        }
        case 'datetime': {
            const t = new Date(String(v));
            return Number.isNaN(t.getTime()) ? String(v) : t.toLocaleString(isEn(lang) ? 'en-GB' : 'it-IT', { dateStyle: 'short', timeStyle: 'short' });
        }
        case 'choice': {
            const o = d.options?.find((x) => x.value === v);
            return o ? optionLabel(o, lang) : String(v);
        }
        case 'multi_choice':
            return (Array.isArray(v) ? v : [v]).map((x) => {
                const o = d.options?.find((y) => y.value === x);
                return o ? optionLabel(o, lang) : String(x);
            }).join(', ');
        case 'link': {
            const id = Number(v);
            return links?.[id] ?? `#${id}`;
        }
    }
    return String(v);
}

/** RFC 3339 (UTC) → the value of a datetime-local input, in local time. */
export function toLocalDateTime(v: unknown): string {
    if (isEmpty(v)) return '';
    const t = new Date(String(v));
    if (Number.isNaN(t.getTime())) return '';
    const p = (n: number) => `${n}`.padStart(2, '0');
    return `${t.getFullYear()}-${p(t.getMonth() + 1)}-${p(t.getDate())}T${p(t.getHours())}:${p(t.getMinutes())}`;
}

/** A datetime-local input's value (local time) → RFC 3339. */
export function fromLocalDateTime(s: string): string | null {
    if (!s) return null;
    const t = new Date(s);
    return Number.isNaN(t.getTime()) ? null : t.toISOString();
}

/** Reads 1234.5, 1234,5 and 1.234,5: with both separators, the first one is of the thousands. */
export function parseNumber(s: string): number | null {
    const t = s.replace(/\s/g, '');
    const [dot, comma] = [t.indexOf('.'), t.indexOf(',')];
    return numberOrNull(dot < 0 || comma < 0 ? t : dot < comma ? t.replace(/\./g, '') : t.replace(/,/g, ''));
}

export type ClientError = { code: 'required' | 'type' | 'min' | 'max' | 'regex'; param?: string };

/** The check a form makes before sending (the server makes all of them again). */
export function checkValue(d: CustomFieldDef, v: unknown): ClientError | null {
    if (isEmpty(v)) return d.required ? { code: 'required' } : null;
    switch (d.type) {
        case 'number':
        case 'integer': {
            const n = typeof v === 'number' ? v : parseNumber(String(v));
            if (n === null || (d.type === 'integer' && !Number.isInteger(n))) return { code: 'type' };
            if (d.min !== undefined && d.min !== null && n < d.min) return { code: 'min', param: String(d.min) };
            if (d.max !== undefined && d.max !== null && n > d.max) return { code: 'max', param: String(d.max) };
            return null;
        }
        case 'text':
        case 'long_text': {
            const s = String(v).trim();
            const n = [...s].length;
            if (d.min !== undefined && d.min !== null && n < d.min) return { code: 'min', param: String(d.min) };
            if (d.max !== undefined && d.max !== null && n > d.max) return { code: 'max', param: String(d.max) };
            if (d.regex) {
                try {
                    if (!new RegExp(`^(?:${d.regex})$`).test(s)) return { code: 'regex' };
                } catch { /* an expression the browser reads otherwise: the server decides */ }
            }
            return null;
        }
        case 'multi_choice': {
            const n = Array.isArray(v) ? v.length : 1;
            if (d.min !== undefined && d.min !== null && n < d.min) return { code: 'min', param: String(d.min) };
            if (d.max !== undefined && d.max !== null && n > d.max) return { code: 'max', param: String(d.max) };
            return null;
        }
        case 'url':
            return /^https?:\/\/[^\s/]+/i.test(String(v)) ? null : { code: 'type' };
        case 'email':
            return /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]+$/.test(String(v)) ? null : { code: 'type' };
    }
    return null;
}

/** The values a new record starts with: each field's default. */
export function defaultsOf(defs: CustomFieldDef[]): CustomValues {
    const out: CustomValues = {};
    for (const d of defs) {
        if (d.default !== undefined && d.default !== null) out[d.key] = d.default;
    }
    return out;
}

/**
 * What a form sends: the values the user may change and changed. A field
 * the user cannot change, or left as it was, is not sent (the server keeps
 * it), so a form never fails over a value somebody else set.
 */
export function changedValues(defs: CustomFieldDef[], role: CustomRole, before: CustomValues, after: CustomValues): CustomValues {
    const out: CustomValues = {};
    for (const d of defs) {
        if (!canEdit(d, role)) continue;
        const a = after[d.key];
        const b = before[d.key];
        if (JSON.stringify(isEmpty(a) ? null : a) !== JSON.stringify(isEmpty(b) ? null : b)) {
            out[d.key] = isEmpty(a) ? null : a;
        }
    }
    return out;
}

/** The colours an option can take at a click. They are saved as they are
 * written here: names more than colours. `optionColor` says what to draw. */
export const OPTION_COLORS = ['#dc2626', '#ea580c', '#f59e0b', '#16a34a', '#0d9488', '#2563eb', '#7c3aed', '#db2777', '#64748b', '#1c1917', '#e7e5e4']; // design-ok: names saved with the data

/** The token each saved name takes its hue from; black and white stay what they are. */
const OPTION_TOKENS = ['--signal-critical', '--chart-2', '--signal-warning', '--signal-good', '--chart-3', '--chart-1', '--chart-4', '--chart-6', '--signal-neutral'];

/** What to draw for an option's saved colour: the theme's own hue, or the
 * colour itself when it was typed by hand. */
export function optionColor(saved?: string): string | undefined {
    if (!saved) return undefined;
    const token = OPTION_TOKENS[OPTION_COLORS.indexOf(saved.toLowerCase())];
    return token ? `hsl(var(${token}))` : saved;
}

/** A stored value or a key from a label: lower case, letters, digits, _ (accents dropped). */
export function slugify(s: string, max = 60): string {
    return s.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, max);
}

/** A field's key from its label: a letter first, at most 40 characters. */
export function keyFromLabel(label: string): string {
    const s = slugify(label, 40).replace(/^[^a-z]+/, '');
    return s.replace(/_+$/, '');
}
