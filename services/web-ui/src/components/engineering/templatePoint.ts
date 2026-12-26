import type { Template, TemplatePoint } from '@/api/engineering';
import { changedFields, fieldsOf, fitted, tagProblems, valueProblem, type FieldName, type Problem, type Problems, type TagField } from '@/components/tags/tagFields';
import type { TagFields } from '@/types';

// A point of a template is a tag to be: the form of the tags edits it. These
// say where the point keeps each field; what has no place of its own is in its
// properties (internal/engineering/template.go).

const PLACE: Partial<Record<FieldName, keyof TemplatePoint>> = {
    alias: 'name', code: 'address', json_path: 'json_path', data_type: 'data_type', eu_unit: 'unit', eu_decimals: 'decimals',
    historize: 'historize', historize_deadband: 'deadband', historize_mode: 'historize_mode', trend_line: 'trend_line',
    historize_min_interval_ms: 'historize_min_interval_ms', historize_max_interval_s: 'historize_max_interval_s', value_labels: 'states',
};
const SCALE: Partial<Record<FieldName, keyof NonNullable<TemplatePoint['scaling']>>> = {
    scaling_raw_min: 'raw_min', scaling_raw_max: 'raw_max', scaling_eu_min: 'eu_min', scaling_eu_max: 'eu_max', scaling_clamp: 'clamp',
};
const WHOLE = { raw_min: 0, raw_max: 100, eu_min: 0, eu_max: 100, clamp: true };

/** The tag a point makes, with the patterns as they are. */
export function pointTag(p: TemplatePoint): TagFields {
    const own: Record<string, unknown> = { historize: true, scaling_enabled: !!p.scaling, write_access: p.writable ? 'operate' : 'none' };
    for (const [field, place] of Object.entries(PLACE)) if (p[place] !== undefined) own[field] = p[place];
    for (const [field, place] of Object.entries(SCALE)) if (p.scaling?.[place] !== undefined) own[field] = p.scaling[place];
    return fieldsOf({ ...own, ...p.properties });
}

/** The point once these fields of its tag are changed. */
export function withTag(p: TemplatePoint, patch: Partial<TagFields>): TemplatePoint {
    const next: Record<string, unknown> = { ...p };
    const properties: Record<string, unknown> = { ...p.properties };
    for (const [name, v] of Object.entries(patch)) {
        const field = name as FieldName;
        const place = PLACE[field];
        const scale = SCALE[field];
        delete properties[field];
        if (field === 'scaling_enabled') {
            next.scaling = v ? next.scaling ?? WHOLE : undefined;
        } else if (field === 'write_access') {
            next.writable = v !== 'none';
            if (v === 'admin') properties.write_access = v;
        } else if (scale) {
            if (patch.scaling_enabled !== false) next.scaling = { ...WHOLE, ...(next.scaling as object | undefined), [scale]: v };
        } else if (place && v !== null) {
            next[place] = v;
        } else {
            // "Never" and "as the gateway" are null, which only a property can say.
            if (place) delete next[place];
            if (field !== 'json_path') properties[field] = v;
        }
    }
    next.properties = Object.keys(properties).length ? properties : undefined;
    return next as unknown as TemplatePoint;
}

/** delays has a place for each alarm. */
export type PointProblems = { tag: Problems; role?: string; delays: (Problem | undefined)[] };

const ROLE = /^[a-z0-9][a-z0-9_]{0,63}$/;
const DELAY: TagField = { name: 'filter_s', group: 'reading', kind: 'integer', min: 0 };

/** What is wrong with a point, before the server is asked. */
export function pointProblems(p: TemplatePoint, all: TemplatePoint[], protocol?: string): PointProblems | null {
    const tag = tagProblems(fitted(pointTag(p), protocol), protocol);
    const role = !ROLE.test(p.role) ? 'bad_role' : all.some((o) => o !== p && o.role === p.role) ? 'duplicate_role' : undefined;
    const delays = (p.alarms ?? []).map((a) => valueProblem(DELAY, a.delay_s ?? 0));
    return role || Object.keys(tag).length || delays.some(Boolean) ? { tag, role, delays } : null;
}

/** The template as it is saved: a type may leave nothing to convert or to limit. */
export const saved = (tp: Template): Template => ({
    ...tp,
    points: tp.points.map((p) => {
        const tag = pointTag(p);
        return withTag(p, changedFields(tag, fitted(tag, tp.protocol)));
    }),
});

/** A template out of a text, or null when it is not one. What the form edits as text is text, also where it is written as a number. */
export function parseTemplate(text: string): Template | null {
    const said = (v: unknown, missing = '') => String(v ?? missing);
    const markers = (o: { haystack?: unknown }) => o.haystack != null && { haystack: said(o.haystack).split(/[\s,]+/).filter(Boolean) };
    try {
        const v = JSON.parse(text) as Template;
        const points = v.points.map((p) => ({
            ...p, role: said(p.role), name: said(p.name), address: said(p.address), data_type: said(p.data_type, 'REAL'),
            ...(p.json_path != null && { json_path: said(p.json_path) }), ...markers(p),
            ...(p.states != null && { states: Object.fromEntries(Object.entries(p.states).map(([value, name]) => [value, said(name)])) }),
        }));
        // What cannot be checked cannot be shown either.
        points.forEach((p) => pointProblems(p, points));
        return { ...v, key: said(v.key), name: said(v.name), equipment: said(v.equipment), ...markers(v), points };
    } catch {
        return null;
    }
}
