// What an audit record says to who reads it: which thing was touched, its
// value before and after, the reason. Each part of the server writes its own
// details, so the usual names are looked for and the rest stays in the
// record's own page, untouched.
import type { TFunction } from 'i18next';
import type { AuditEntry } from '@/api/compliance';

type Entry = Pick<AuditEntry, 'action' | 'details'>;

const plain = (v: unknown): string => {
    if (typeof v === 'string') return v.trim();
    if (typeof v === 'number' || typeof v === 'boolean') return String(v);
    return v && typeof v === 'object' ? JSON.stringify(v) : '';
};
const first = (d: Record<string, unknown>, keys: string[]): string => {
    for (const k of keys) {
        const s = plain(d[k]);
        if (s) return s;
    }
    return '';
};

const NAMES = ['number', 'code', 'order', 'name', 'title', 'filename', 'username', 'mqtt_username', 'course', 'recipe', 'duty', 'cve'];
/** Ids that say who else is concerned, not what was touched. */
const OTHER_IDS = new Set(['org_id', 'signature_id', 'command_tag_id', 'energy_tag_id']);

export interface Subject {
    /** Its name or number, when the details carry one. */
    name?: string;
    /** Else its id, with what the id is of ("tag_id" gives "tag"). */
    id?: string;
    kind?: string;
}

/** What the action was about. */
export function auditSubject({ action, details: d = {} }: Entry): Subject {
    if (action === 'esign.sign') return { kind: plain(d.record_type), id: plain(d.record_id) };
    const name = first(d, NAMES);
    if (name) return { name };
    const params = d.params && typeof d.params === 'object' ? (d.params as Record<string, unknown>) : null;
    if (params) return { id: first(params, ['id', ...Object.keys(params)]) };
    // With more than one id, the one the action names ("cmms.work_order.part": work_order_id).
    const ids = Object.keys(d).filter((k) => k.endsWith('_id') && !OTHER_IDS.has(k) && plain(d[k]) !== '');
    const stem = (k: string) => k.slice(0, -3);
    ids.sort((a, b) => Number(action.includes(stem(b))) - Number(action.includes(stem(a))) || stem(b).length - stem(a).length);
    return ids.length ? { id: plain(d[ids[0]]), kind: stem(ids[0]) } : {};
}

const DATE = /^\d{4}-\d{2}-\d{2}/;

/** The value before and after, as the server wrote them; empty when it wrote none. */
export function auditChange({ details: d = {} }: Entry): { before: string; after: string } {
    // from and to are also the ends of a period.
    const period = DATE.test(plain(d.from)) && DATE.test(plain(d.to));
    const word = (v: unknown) => (typeof v === 'string' ? v.trim() : '');
    return {
        before: first(d, [...(period ? [] : ['from']), 'previous', 'old', 'old_value']),
        // A status is a new value only as a word: a number there is the HTTP answer.
        after: first(d, [...(period ? [] : ['to']), 'new_value', 'value']) || word(d.status) || word(d.state),
    };
}

/** Why: the reason given, the comment, else what made the action fail. */
export const auditReason = ({ details: d = {} }: Entry): string => first(d, ['reason', 'comment', 'note', 'error']);

/** The names of the states, where the page of that thing keeps them. */
const STATES: [prefix: string, keys: string][] = [
    ['batch.phase', 'batch.phase_state'], ['batch.recipe', 'batch.version_status'], ['batch.order', 'mes.status'], ['batch.', 'batch.state'],
    ['cmms.work_order', 'bld.cmms.status'], ['mes.order', 'mes.status'], ['quality.', 'qnc.status'], ['machine.', 'uns.state'],
];

/** A value as people read it: "running" of a batch is "In esecuzione". What has no name stays as written. */
export function auditValue(action: string, value: string, t: TFunction): string {
    const hit = /^[a-z_]+$/.test(value) && STATES.find(([p]) => action.startsWith(p));
    return hit ? t(`${hit[1]}.${value}`, { defaultValue: value }) : value;
}

const RECORDS = new Set(['recipe', 'report', 'production_order', 'access_review', 'haccp_log', 'haccp_deviation', 'validation_pack', 'alarm', 'tag_write',
    'cmms_work_order', 'batch', 'batch_phase', 'batch_recipe_version', 'nonconformity', 'capa', 'ot_risk', 'nis2_document', 'assessment']);

/** The name of a kind of record that is signed; an unknown one keeps its code. */
export const recordName = (type: string, t: TFunction): string => (RECORDS.has(type) ? t(`compliance.record_type.${type}`) : type);
