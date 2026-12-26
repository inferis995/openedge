import { isValidTimeZone } from '@/components/settings/timezones';
import { driverFields, type Connection, type DriverType, type FieldSpec, type Get } from './gatewayFields';

// A gateway's connection_config between the form and the API: what a new one
// starts with, what is saved, and what is wrong with it before it is sent.

const isEmpty = (v: unknown) => v === undefined || v === null || v === '';
const isObject = (v: unknown): v is Connection => typeof v === 'object' && v !== null && !Array.isArray(v);

/** Reads a setting, or what the driver takes in its place. */
export function reader(driver: string, c: Connection): Get {
    const fields = driverFields(driver);
    const get: Get = (key) => {
        const f = fields.find((x) => x.key === key);
        if (!isEmpty(c[key]) || (f?.emptyCounts && c[key] === '')) return c[key];
        return typeof f?.default === 'function' ? f.default(get) : f?.default;
    };
    return get;
}

/** Whether a field counts as the others are now: if not it is neither shown nor saved. */
const counts = (f: FieldSpec, get: Get) => !f.when || f.when(get);
const shown = (f: FieldSpec, get: Get) => counts(f, get) && (!f.under || get(f.under) === true);

export const fieldsInUse = (driver: string, c: Connection): FieldSpec[] => {
    const get = reader(driver, c);
    return driverFields(driver).filter((f) => shown(f, get));
};

/** The settings the second device of a pair may have of its own. */
export const pairFields = (driver: string, c: Connection): FieldSpec[] =>
    fieldsInUse(driver, { ...c, ...(isObject(c.backup) ? c.backup : {}) }).filter((f) => f.pair);

/** Where a field stands: with the connection, or in a part of its own. */
export const placeOf = (f: FieldSpec, get: Get) => (typeof f.place === 'function' ? f.place(get) : f.place);

/** Whether a setting differs from what a new gateway starts with. */
export const isSet = (f: FieldSpec, c: Connection) => (f.emptyCounts || !isEmpty(c[f.key])) && c[f.key] !== (f.start ?? f.default);

/** A new gateway's connection: the driver's defaults in sight where they can be corrected. */
export function newConnection(driver: DriverType): Connection {
    const c: Connection = {};
    for (const f of driverFields(driver)) {
        if (f.start !== undefined) c[f.key] = f.start;
        else if (!f.place && f.kind !== 'flag' && !isEmpty(f.default) && typeof f.default !== 'function') c[f.key] = f.default;
    }
    return { ...c, ...connectionForForm(driver, c) };
}

/** The settings as the form writes them, where the driver also takes them written another way. */
function spelled(driver: string, saved: Connection | undefined): Connection {
    const c: Connection = { ...saved };
    // Another way to say the path of a controller in a rack.
    if (driver === 'ETHERNET_IP' && !isEmpty(c.slot)) {
        c.path = `1,${String(c.slot)}`;
        delete c.slot;
    }
    for (const f of driverFields(driver)) {
        // A choice: "RTU" for rtu, 3 or "v3" for SNMP's "3". A switch: "true".
        const written = String(c[f.key]).trim().toLowerCase().replace(/^v(?=\d)/, '');
        const same = (f.kind === 'flag' ? [true, false] : f.options)?.find((o) => String(o).toLowerCase() === written);
        if (same !== undefined) c[f.key] = same;
    }
    return c;
}

/** A saved connection as the form edits it. What is not set stays so, and keeps the driver's default. */
export function connectionForForm(driver: string, saved: Connection | undefined): Connection {
    const c = spelled(driver, saved);
    if (isObject(c.backup)) c.backup = spelled(driver, c.backup);
    for (const f of driverFields(driver)) {
        const v = c[f.key];
        if (f.emptyCounts && (v === undefined || v === null)) c[f.key] = f.default;
        if (f.kind === 'list' && isObject(v)) c[f.key] = Object.entries(v).map(([k, a]) => `${k}=${String(a)}`).join('\n');
        else if (f.kind === 'list' && Array.isArray(v)) c[f.key] = v.join('\n');
    }
    return c;
}

function tidy(f: FieldSpec | undefined, v: unknown): unknown {
    if (typeof v !== 'string') return v ?? undefined;
    if (f?.kind === 'list') {
        const items = v.split(/[\n,;]/).map((s) => s.trim()).filter(Boolean);
        return items.length ? items : undefined;
    }
    if (f?.kind === 'secret') return v || undefined; // a space can be part of it
    const s = v.trim();
    if (s === '') return f?.emptyCounts ? '' : undefined;
    return f?.kind === 'number' ? Number(s) : s;
}

function clean(fields: FieldSpec[], own: Connection, get: Get): Connection {
    const out: Connection = {};
    for (const [key, v] of Object.entries(own)) {
        const f = fields.find((x) => x.key === key);
        if (key === 'backup' || (f && !counts(f, get))) continue;
        // Under a switch that is off it is kept, unless the server would refuse what no field shows.
        if (f && !shown(f, get) && problemOf(f, v, get)) continue;
        const value = tidy(f, v);
        if (value !== undefined) out[key] = value;
    }
    return out;
}

/** The connection as the API takes it: without what is empty, or does not count with the other choices. */
export function cleanConnection(driver: string, form: Connection): Connection {
    const fields = driverFields(driver);
    const out = clean(fields, form, reader(driver, form));
    if (isObject(form.backup)) {
        const backup = clean(fields, form.backup, reader(driver, { ...form, ...form.backup }));
        if (Object.keys(backup).length > 0) out.backup = backup;
    }
    return out;
}

const differ = (a: unknown, b: unknown) => JSON.stringify(a) !== JSON.stringify(b);

/** The settings of a saved gateway that a copy on the same machine cannot share with it. */
export const ownFields = (driver: string, saved: Connection): FieldSpec[] => {
    const get = reader(driver, connectionForForm(driver, saved));
    return driverFields(driver).filter((f) => f.own?.(get));
};

/** Whether the copy would use another value than the original in one of these settings: a default written out is the same one. */
export function changed(fields: FieldSpec[], driver: string, saved: Connection, form: Connection): boolean {
    const [old, now] = [connectionForForm(driver, saved), form].map((c) => reader(driver, cleanConnection(driver, c)));
    return fields.some((f) => differ(old(f.key), now(f.key)));
}

/**
 * What to change in a gateway's connection for its copy: null if nothing. The
 * spare device is the original's, and does not go with a copy that reads
 * another one.
 */
export function copyConnection(driver: string, saved: Connection, form: Connection): Connection | null {
    const another = changed(pairFields(driver, form), driver, saved, form);
    if (!another && !changed(ownFields(driver, saved), driver, saved, form)) return null;
    const next = cleanConnection(driver, another ? { ...form, backup: undefined, backup_host: undefined, backup_port: undefined } : form);
    const changes: Connection = {};
    for (const key of new Set([...Object.keys(saved), ...Object.keys(next)])) {
        if (differ(saved[key], next[key])) changes[key] = next[key] ?? null;
    }
    return changes;
}

/** Whether there is a second device to read when the first does not answer. */
export const hasSpare = (c: Connection) => isObject(c.backup) || !isEmpty(c.backup_host);

/** What is wrong with a field: it must be filled in, it takes a number between two, it holds more than an address, it is no time zone. */
export type Problem = 'required' | 'address' | 'zone' | [min: number, max: number];

function problemOf(f: FieldSpec, v: unknown, get: Get): Problem | null {
    if (isEmpty(v)) return null;
    if (f.kind === 'number' && f.range) {
        const [min, max] = typeof f.range === 'function' ? f.range(get) : f.range;
        const n = Number(v);
        return Number.isInteger(n) && n >= min && n <= max ? null : [min, max];
    }
    if (f.address && (/[\s/]/.test(String(v).trim()) || String(v).split(':').length === 2)) return 'address';
    return f.kind === 'zone' && !isValidTimeZone(String(v)) ? 'zone' : null;
}

/** What is wrong with the connection, by key; the second device's settings are backup.<key>. */
export function connectionProblems(driver: string, c: Connection): Record<string, Problem> {
    const out: Record<string, Problem> = {};
    const get = reader(driver, c);
    for (const f of fieldsInUse(driver, c)) {
        if (get('simulation') === true && f.key !== 'stale_after_s') continue; // nothing is reached
        const required = typeof f.required === 'function' ? f.required(get) : f.required;
        const p = isEmpty(c[f.key]) && required ? 'required' : problemOf(f, c[f.key], get);
        if (p) out[f.key] = p;
    }
    if (isObject(c.backup) && get('simulation') !== true) {
        const own = c.backup;
        const both = reader(driver, { ...c, ...own });
        const pair = pairFields(driver, c);
        for (const f of pair) {
            const p = problemOf(f, own[f.key], both);
            if (p) out[`backup.${f.key}`] = p;
        }
        if (pair.length > 0 && Object.values(own).every(isEmpty)) out[`backup.${pair[0].key}`] = 'required';
    }
    return out;
}

/** The field the server's answer is about, or null: it names the setting it refuses, in brackets when it is not its first word. */
export function fieldNamed(driver: string, c: Connection, message: string): string | null {
    // About a tag, or about a setting the driver does not have: that answer lists the ones it has.
    if (message.startsWith('tag ') || message.includes(' has no setting ')) return null;
    const backup = message.startsWith('backup: ');
    const shown = new Set((backup ? pairFields(driver, c) : fieldsInUse(driver, c)).map((f) => f.key));
    // It may leave out the unit: t2 for t2_s.
    const named = [...message.matchAll(/\((\w+)\)/g), ...message.matchAll(/\b([a-z]\w*)\b/g)]
        .flatMap((m) => [m[1], `${m[1]}_s`]).find((k) => shown.has(k));
    if (!named) return null;
    return backup ? `backup.${named}` : named;
}
