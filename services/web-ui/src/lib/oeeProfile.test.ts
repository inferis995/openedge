import { describe, expect, it } from 'vitest';
import type { OEEProfile } from '@/api/dashboard';
import { isBlocking, likelyTags, newProfile, profileForm, profileProblems, profileRequest, recomputeSteps, switched, tagsFor } from './oeeProfile';

const line: OEEProfile = {
    id: 4, org_id: 2, name: 'Linea 1', area_id: 7, gateway_id: 9, run_time_tag_id: 11, produced_tag_id: 12, good_tag_id: undefined,
    run_from: 2, run_to: 3.5, target_pieces_per_hour: 120, window_minutes: 480, target_oee: 77.5, display_order: 3, enabled: true,
    respect_shifts: true, respect_maintenance: false, availability_mode: 'alarms',
} as OEEProfile;

describe('the form of a line', () => {
    it('gives back what the line had, also what it does not show', () => {
        expect(profileRequest(profileForm(line, 'it'), line, 'it')).toEqual({
            name: 'Linea 1', description: undefined, area_id: 7, gateway_id: 9, run_time_tag_id: 11, produced_tag_id: 12, good_tag_id: null,
            run_from: 2, run_to: 3.5, target_pieces_per_hour: 120, window_minutes: 480, target_oee: 77.5, display_order: 3, enabled: true,
            respect_shifts: true, respect_maintenance: false, availability_mode: 'alarms',
        });
    });
    it('sends no run values without a run tag', () => {
        const r = profileRequest({ ...profileForm(line, 'it'), run_time_tag_id: null }, line, 'it');
        expect([r.run_from, r.run_to]).toEqual([null, null]);
    });
    it('says what is wrong and where', () => {
        expect(profileProblems(newProfile, 'it')).toEqual({ name: 'name_required' });
        const f = { ...newProfile, name: 'A' };
        expect(profileProblems(f, 'it')).toEqual({});
        expect(profileProblems({ ...f, target_oee: '0' }, 'it')).toEqual({ target_oee: 'target_invalid' });
        expect(profileProblems({ ...f, target_oee: '120' }, 'it')).toEqual({ target_oee: 'target_invalid' });
        expect(profileProblems({ ...f, pieces_per_hour: '-1' }, 'it')).toEqual({ pieces_per_hour: 'rate_invalid' });
        expect(profileProblems({ ...f, run_from: 'x' }, 'it')).toEqual({ run: 'run_invalid' });
        expect(profileProblems({ ...f, run_from: '5', run_to: '4' }, 'it')).toEqual({ run: 'run_order' });
        expect(profileProblems({ ...f, run_from: '5' }, 'it')).toEqual({});
    });
});

describe('a line turned on or off', () => {
    it('keeps all the rest, null where there is nothing', () => {
        expect(switched(line)).toEqual({ ...profileRequest(profileForm(line, 'it'), line, 'it'), enabled: false });
        expect(switched({ ...line, enabled: false, run_from: undefined, area_id: undefined })).toMatchObject({ enabled: true, run_from: null, area_id: null, availability_mode: 'alarms' });
    });
});

describe('the days to work out again', () => {
    it('goes no further than 30 days at a time, without a gap, up to now', () => {
        expect(recomputeSteps(90)).toEqual([{ from: 'today-89d', to: 'today-59d' }, { from: 'today-59d', to: 'today-29d' }, { from: 'today-29d', to: undefined }]);
        expect(recomputeSteps(31)).toEqual([{ from: 'today-30d', to: undefined }]);
        expect(recomputeSteps(1)).toEqual([{ from: 'today-0d', to: undefined }]);
    });
});

describe('the tags of a line', () => {
    const tags = [
        { id: 1, code: 'DB1.DBX0.0', alias: 'Pressa in marcia', data_type: 'BOOL', gateway_id: 1 },
        { id: 2, code: 'DB1.DBD4', alias: 'Pezzi prodotti', data_type: 'DINT', gateway_id: 1 },
        { id: 3, code: 'DB1.DBD8', alias: 'Pezzi buoni', data_type: 'DINT', gateway_id: 1 },
        { id: 4, code: 'note', alias: 'Pezzi in lavorazione (testo)', data_type: 'STRING', gateway_id: 1 },
        { id: 5, code: 'net', alias: 'Protocollo di arresto', data_type: 'INT', gateway_id: 1 },
    ];
    it('lets a tag take only the roles it can have', () => {
        expect(tagsFor(tags, 'running').map((x) => x.id)).toEqual([1, 2, 3, 5]);
        expect(tagsFor(tags, 'counter').map((x) => x.id)).toEqual([2, 3, 5]);
    });
    const none = { run_time_tag_id: null, produced_tag_id: null, good_tag_id: null };
    const ids = (l: ReturnType<typeof likelyTags>) => [l.running?.id, l.produced?.id, l.good?.id];
    it('suggests by whole words, never a tag already taken, the good pieces after the produced ones', () => {
        expect(ids(likelyTags(tags, none))).toEqual([1, 2, undefined]);
        expect(ids(likelyTags(tags, { ...none, run_time_tag_id: 1, produced_tag_id: 2 }))).toEqual([undefined, undefined, 3]);
        expect(ids(likelyTags([tags[4]], none))).toEqual([undefined, undefined, undefined]);
    });
    it('suggests the tags of one machine', () => {
        const two = [{ id: 7, code: 'a', alias: 'linea2 pezzi prodotti', data_type: 'DINT', gateway_id: 2 }, ...tags];
        expect(ids(likelyTags(two, none))).toEqual([1, 2, undefined]);
        expect(ids(likelyTags(two, { ...none, produced_tag_id: 7 }))).toEqual([undefined, undefined, undefined]);
    });
    it('warns against a tag that says nothing, not against a line that never stops', () => {
        expect((['no_data', 'text', 'never_running', 'never_stopped', 'not_counting'] as const).filter(isBlocking)).toEqual(['no_data', 'text', 'never_running', 'not_counting']);
    });
});
