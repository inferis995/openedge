import { describe, expect, it } from 'vitest';

import { allProblems, canApply, fileToBase64, type Plan } from './engineering';

const plan = (over: Partial<Plan['summary']>, problems: Plan['problems'] = []): Plan => ({
    source: 'template', machines: [], points: [], problems, applied: false,
    summary: {
        machines_create: 0, machines_update: 0, machines_unchanged: 0, machines_invalid: 0,
        create: 0, update: 0, unchanged: 0, invalid: 0, alarms: 0, gateways: [], ...over,
    },
});

describe('bulk engineering plans', () => {
    it('applies only a plan with changes and nothing invalid', () => {
        expect(canApply(plan({ create: 3 }))).toBe(true);
        expect(canApply(plan({ unchanged: 80 }))).toBe(false);
        expect(canApply(plan({ create: 3, invalid: 1 }))).toBe(false);
        expect(canApply(plan({ create: 3 }, [{ line: 0, code: 'no_rows' }]))).toBe(false);
    });
    it('gathers the problems of the input, the units and the points', () => {
        const p = plan({ invalid: 1 }, [{ line: 0, code: 'too_many_points' }]);
        p.machines = [{ line: 2, name: 'AHU01', action: 'invalid', points: 0, problems: [{ line: 2, code: 'unknown_gateway' }] }];
        p.points = [{ line: 2, gateway_id: 0, address: 'x', alias: 'y', data_type: 'REAL', action: 'invalid', problems: [{ line: 2, code: 'bad_type' }] }];
        expect(allProblems(p).map((x) => x.code)).toEqual(['too_many_points', 'unknown_gateway', 'bad_type']);
    });
    it('sends a binary sheet as base64', async () => {
        const bytes = new Uint8Array([0x50, 0x4b, 0x03, 0x04, 0xff]);
        expect(await fileToBase64(new Blob([bytes]))).toBe('UEsDBP8=');
    });
});
