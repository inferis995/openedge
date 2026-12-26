import type { TFunction } from 'i18next';
import type { TagUse } from '@/api/tags';
import { auditName } from '@/components/compliance/auditRecord';
import i18n from '@/i18n';
import { ALARM_TYPE_LABELS } from '@/lib/alarmTypes';

const KINDS = ['synoptic', 'trend_view', 'calculated_tag', 'rule', 'schedule', 'scene', 'interlock', 'sequence', 'recipe', 'kpi', 'alarm', 'machine',
    'report', 'diagnosis', 'space', 'batch_unit', 'batch_recipe', 'signature', 'legal_hold', 'retention'];

/** Where a use is opened: itself where it has a page, otherwise the page it is in. */
const ITS_OWN: Record<string, string> = { synoptic: '/synoptics', batch_recipe: '/batch-recipes', schedule: '/automation/schedules' };
const PAGES: Record<string, string> = {
    calculated_tag: '/calculated-tags', rule: '/rules', trend_view: '/trend', recipe: '/recipes', kpi: '/kpis', sequence: '/sequences', interlock: '/interlocks', scene: '/automation/scenes',
    report: '/reports', diagnosis: '/fdd/equipment', space: '/occupancy', batch_unit: '/batch-equipment',
    signature: '/compliance/signatures', legal_hold: '/settings/modules/retention', retention: '/settings/modules/retention',
};
export const linkOf = (u: TagUse) => (ITS_OWN[u.kind] && u.id ? `${ITS_OWN[u.kind]}/${u.id}` : PAGES[u.kind]);

export function nameOf(u: TagUse): string {
    // A kind the page does not know says its own name, or nobody could tell what it is.
    if (!KINDS.includes(u.kind)) return u.name ? `${u.kind} (${u.name})` : u.kind;
    // Named by the action to be signed.
    if (u.kind === 'signature') return auditName(u.name ?? '', i18n.t);
    return (u.kind === 'alarm' ? ALARM_TYPE_LABELS[u.name ?? '']?.label : undefined) ?? (u.name || (u.id ? `#${u.id}` : u.kind));
}

/** The uses by what they are; the kinds with no name of their own stand together. */
export function usesByKind(uses: TagUse[]): [kind: string, uses: TagUse[]][] {
    const groups = new Map<string, TagUse[]>();
    for (const u of uses) {
        const kind = KINDS.includes(u.kind) ? u.kind : 'other';
        groups.set(kind, [...(groups.get(kind) ?? []), u]);
    }
    return [...KINDS, 'other'].flatMap((k) => (groups.has(k) ? [[k, groups.get(k)!] as [string, TagUse[]]] : []));
}

const NAMED = 3;

/** The first few of them, and how many more there are. */
export const namesText = (t: TFunction, names: string[]) =>
    names.slice(0, NAMED).join(', ') + (names.length > NAMED ? ` ${t('tagUse.more', { count: names.length - NAMED })}` : '');

/** In one line: "Synoptics: Boiler room, Line 1; Alarms: High". */
export function usesText(t: TFunction, uses: TagUse[]): string {
    return usesByKind(uses).map(([kind, list]) => `${t(`tagUse.kind.${kind}`)}: ${namesText(t, list.map(nameOf))}`).join('; ');
}
