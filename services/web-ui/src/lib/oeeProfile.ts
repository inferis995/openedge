import type { OEEProfile, OEEProfileRequest, OEETagWarning } from '@/api/dashboard';
import { numberText, typedNumber } from '@/lib/typedNumber';

/** What the form of an OEE line knows: its fields as they are typed, its tags as they were chosen. */

export type TagRole = 'running' | 'counter';

export interface ProfileForm {
    name: string;
    description: string;
    area_id: number | null;
    run_time_tag_id: number | null;
    produced_tag_id: number | null;
    good_tag_id: number | null;
    /** The values that mean the line runs, as typed; empty: no limit on that side. */
    run_from: string;
    run_to: string;
    pieces_per_hour: string;
    window_minutes: number;
    target_oee: string;
    enabled: boolean;
    respect_shifts: boolean;
    respect_maintenance: boolean;
    availability_mode: string;
}

export const newProfile: ProfileForm = {
    name: '', description: '', area_id: null, run_time_tag_id: null, produced_tag_id: null, good_tag_id: null,
    run_from: '', run_to: '', pieces_per_hour: '', window_minutes: 480, target_oee: '85',
    enabled: true, respect_shifts: true, respect_maintenance: true, availability_mode: 'values',
};

export const profileForm = (p: OEEProfile, lang: string): ProfileForm => ({
    name: p.name, description: p.description ?? '', area_id: p.area_id ?? null,
    run_time_tag_id: p.run_time_tag_id ?? null, produced_tag_id: p.produced_tag_id ?? null, good_tag_id: p.good_tag_id ?? null,
    run_from: numberText(p.run_from, lang), run_to: numberText(p.run_to, lang),
    pieces_per_hour: p.target_pieces_per_hour > 0 ? numberText(p.target_pieces_per_hour, lang) : '',
    window_minutes: p.window_minutes, target_oee: numberText(p.target_oee, lang),
    enabled: p.enabled, respect_shifts: p.respect_shifts, respect_maintenance: p.respect_maintenance, availability_mode: p.availability_mode,
});

export type ProfileProblem = 'name_required' | 'target_invalid' | 'rate_invalid' | 'run_invalid' | 'run_order';

/** What keeps a form from being saved, by the field it is about. */
export function profileProblems(f: ProfileForm, lang: string): Partial<Record<'name' | 'target_oee' | 'pieces_per_hour' | 'run', ProfileProblem>> {
    const target = typedNumber(f.target_oee, lang), rate = typedNumber(f.pieces_per_hour, lang);
    const from = typedNumber(f.run_from, lang), to = typedNumber(f.run_to, lang);
    const run = from === undefined || to === undefined ? 'run_invalid' : from !== null && to !== null && from > to ? 'run_order' : undefined;
    return {
        ...(f.name.trim() === '' && { name: 'name_required' as const }),
        ...((target === undefined || target === null || target <= 0 || target > 100) && { target_oee: 'target_invalid' as const }),
        ...((rate === undefined || (rate ?? 0) < 0) && { pieces_per_hour: 'rate_invalid' as const }),
        ...(run && { run }),
    };
}

/** What is sent for a form without problems. What the form does not show stays as the line had it. */
export function profileRequest(f: ProfileForm, was: OEEProfile | null, lang: string): OEEProfileRequest {
    // Without its tag the values that mean "runs" mean nothing.
    const run = f.run_time_tag_id !== null;
    return {
        name: f.name.trim(), description: f.description.trim() || undefined,
        area_id: f.area_id, gateway_id: was?.gateway_id ?? null,
        run_time_tag_id: f.run_time_tag_id, produced_tag_id: f.produced_tag_id, good_tag_id: f.good_tag_id,
        run_from: run ? typedNumber(f.run_from, lang) ?? null : null, run_to: run ? typedNumber(f.run_to, lang) ?? null : null,
        target_pieces_per_hour: typedNumber(f.pieces_per_hour, lang) ?? 0,
        window_minutes: f.window_minutes, target_oee: typedNumber(f.target_oee, lang) ?? 0,
        display_order: was?.display_order ?? 0, enabled: f.enabled,
        respect_shifts: f.respect_shifts, respect_maintenance: f.respect_maintenance, availability_mode: f.availability_mode,
    };
}

/** A line turned on or off, all the rest as it is: the server gives a field left out its default. */
export const switched = (p: OEEProfile): OEEProfileRequest => ({
    name: p.name, description: p.description, area_id: p.area_id ?? null, gateway_id: p.gateway_id ?? null,
    run_time_tag_id: p.run_time_tag_id ?? null, produced_tag_id: p.produced_tag_id ?? null, good_tag_id: p.good_tag_id ?? null,
    run_from: p.run_from ?? null, run_to: p.run_to ?? null,
    target_pieces_per_hour: p.target_pieces_per_hour, window_minutes: p.window_minutes, target_oee: p.target_oee,
    display_order: p.display_order, enabled: !p.enabled,
    respect_shifts: p.respect_shifts, respect_maintenance: p.respect_maintenance, availability_mode: p.availability_mode,
});

export interface PickableTag {
    id: number;
    code: string;
    alias?: string;
    data_type: string;
    gateway_id: number;
}

/** The tags that can take a role: a counter counts, anything but a text can say whether the line runs. */
export const tagsFor = <T extends PickableTag>(tags: T[], role: TagRole): T[] =>
    tags.filter((t) => t.data_type !== 'STRING' && (role === 'running' || t.data_type !== 'BOOL'));

// The names such tags usually have, the surest first: whole words of the
// alias or of the code, so that "stop" is no "sto" and "protocollo" no "tot".
const NAMES: Record<'running' | 'produced' | 'good', string[]> = {
    running: ['in_marcia', 'marcia', 'running', 'run', 'is_running', 'in_run', 'attiva', 'attivo', 'stato_macchina', 'machine_state'],
    produced: ['pezzi_prodotti', 'prodotti', 'produced', 'pieces', 'pezzi', 'totalizzatore', 'piece_count', 'counter', 'contapezzi', 'pcs', 'pz'],
    good: ['pezzi_buoni', 'buoni', 'good', 'good_pieces', 'conformi', 'pz_ok', 'ok_count', 'pass_count'],
};

/** A tag that by its name could be the one for a role. */
function named<T extends PickableTag>(tags: T[], what: 'running' | 'produced' | 'good', taken: (number | null)[]): T | undefined {
    const words = (s: string | undefined) => `_${(s ?? '').toLowerCase().replace(/[^a-z0-9]+/g, '_')}_`;
    const says = (s: string | undefined, name: string) => words(s).includes(`_${name}_`);
    const free = tagsFor(tags, what === 'running' ? 'running' : 'counter')
        // "Pezzi buoni" are pieces, but not all those produced.
        .filter((t) => !taken.includes(t.id) && !(what === 'produced' && NAMES.good.some((name) => says(t.alias, name) || says(t.code, name))));
    for (const name of NAMES[what]) {
        const hit = free.find((t) => says(t.alias, name)) ?? free.find((t) => says(t.code, name));
        if (hit) return hit;
    }
    return undefined;
}

/**
 * The tags that by their names could be those of a line, to be offered and
 * not chosen: all of one gateway, that of the tags the line has. Good pieces
 * are nothing without the produced ones.
 */
export function likelyTags<T extends PickableTag>(tags: T[], f: Pick<ProfileForm, 'run_time_tag_id' | 'produced_tag_id' | 'good_tag_id'>): { running?: T; produced?: T; good?: T } {
    const taken = [f.run_time_tag_id, f.produced_tag_id, f.good_tag_id];
    const gateway = (tags.find((t) => taken.includes(t.id)) ?? named(tags, 'running', []) ?? named(tags, 'produced', []))?.gateway_id;
    const near = tags.filter((t) => t.gateway_id === gateway);
    return {
        running: named(near, 'running', taken),
        produced: named(near, 'produced', taken),
        good: f.produced_tag_id === null ? undefined : named(near, 'good', taken),
    };
}

/** Whether what was found out about a tag is a reason not to use it, or only something to know. */
export const isBlocking = (w: OEETagWarning): boolean => w !== 'never_stopped';

/** The periods that together are the last `days` days, today with them: the server works at most 31 days out at once. */
export const recomputeSteps = (days: number): { from: string; to?: string }[] =>
    Array.from({ length: Math.max(1, Math.ceil((days - 1) / 30)) }, (_, i) => {
        const back = days - 1 - i * 30;
        return { from: `today-${back}d`, to: back > 30 ? `today-${back - 30}d` : undefined };
    });
