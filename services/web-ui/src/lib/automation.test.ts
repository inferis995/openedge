import { describe, expect, it } from 'vitest';
import {
    clockMinutes, copyDay, dayBlocks, dayProblem, dayRuns, formatValue, previewDays, programValues, runNote, sameDays, valueClass, valueFromInput, weekBlocks, zonedNow,
} from './automation';

describe('automation helpers', () => {
    it('reads times of day', () => {
        expect(clockMinutes('07:30')).toBe(450);
        expect(clockMinutes('00:00')).toBe(0);
        expect(clockMinutes('24:00')).toBeNull();
        expect(clockMinutes('7:30')).toBeNull();
    });

    it('builds a day from the value carried in', () => {
        expect(dayBlocks([{ time: '19:00', value: 16 }, { time: '07:00', value: 21 }], 16)).toEqual([
            { from: 0, to: 420, value: 16 }, { from: 420, to: 1140, value: 21 }, { from: 1140, to: 1440, value: 16 },
        ]);
        expect(dayBlocks([{ time: '00:00', value: true }], false)).toEqual([{ from: 0, to: 1440, value: true }]);
        expect(dayBlocks([], null)).toEqual([{ from: 0, to: 1440, value: null }]);
    });

    it('carries the week across days, or starts each day from the default', () => {
        const weekly = [[{ time: '07:00', value: 21 }], [], [], [], [{ time: '19:00', value: 16 }], [], []];
        const carried = weekBlocks({ weekly });
        expect(carried[0][0].value).toBe(16); // Monday starts from Friday's 19:00
        expect(carried[2]).toEqual([{ from: 0, to: 1440, value: 21 }]);
        const withDefault = weekBlocks({ weekly, default_value: 10 });
        expect(withDefault[2]).toEqual([{ from: 0, to: 1440, value: 10 }]);
    });

    it('checks a day', () => {
        expect(dayProblem([{ time: '07:00', value: 1 }, { time: '07:00', value: 2 }], 'number')).toBe('duplicate:07:00');
        expect(dayProblem([{ time: '07:00', value: 'x' }], 'number')).toBe('bad_value:07:00');
        expect(dayProblem([{ time: '07:00', value: true }], 'bool')).toBeNull();
    });

    it('copies a day and shows values', () => {
        const w = copyDay([[{ time: '08:00', value: 1 }], [], [], [], [], [], []], 0, [1, 2, 0]);
        expect(w[1]).toEqual([{ time: '08:00', value: 1 }]);
        expect(w[1]).not.toBe(w[0]);
        expect(formatValue(1, { value_type: 'enum', options: [{ value: 1, label: 'Comfort' }] })).toBe('Comfort');
        expect(formatValue(true, { value_type: 'bool' }, 'Acceso', 'Spento')).toBe('Acceso');
        expect(valueFromInput('21.5', 'number')).toBe(21.5);
        expect(valueFromInput('true', 'bool')).toBe(true);
    });

    it('orders the values of a program and fills them by their place', () => {
        const p = { value_type: 'number' as const, weekly: [[{ time: '06:00', value: 21 }, { time: '22:00', value: 16 }], [], [], [], [], [], []], exceptions: [], default_value: 10 };
        const values = programValues(p);
        expect(values).toEqual([10, 16, 21]);
        expect(valueClass(21, values)).toContain('bg-chart-1 ');
        expect(valueClass(10, values)).toContain('bg-chart-1/15');
        expect(valueClass(false, [false, true])).toContain('bg-muted');
    });

    it('groups the days that are alike', () => {
        const a = [{ time: '06:00', value: true }, { time: '22:00', value: false }];
        const g = sameDays([a, [...a].reverse(), a, a, a, [], []]);
        expect(g.map((x) => x.days)).toEqual([[0, 1, 2, 3, 4], [5, 6]]);
        expect(g[0].events[0].time).toBe('06:00');
    });

    it('tells the time of the program, not of the browser', () => {
        const at = new Date('2026-12-24T23:30:00Z'); // a Thursday
        expect(zonedNow('Europe/Rome', at)).toEqual({ day: 4, minutes: 30 });
        expect(zonedNow('UTC', at)).toEqual({ day: 3, minutes: 1410 });
    });

    it('lays the next days on their dates, with the exceptions', () => {
        const days = previewDays({
            zone: 'Europe/Rome', from: '2026-12-24T11:00:00+01:00', to: '2026-12-31T11:00:00+01:00',
            start: { in_force: true, value: 4 },
            transitions: [
                { at: '2026-12-24T22:00:00+01:00', value: 6, source: 'weekly', day: '2026-12-24' },
                { at: '2026-12-25T00:00:00+01:00', value: 8, source: 'exception:Natale', day: '2026-12-25' },
            ],
        }, 3);
        expect(days[0]).toEqual({ date: '2026-12-24', blocks: [{ from: 660, to: 1320, value: 4 }, { from: 1320, to: 1440, value: 6 }], exception: undefined });
        expect(days[1]).toEqual({ date: '2026-12-25', blocks: [{ from: 0, to: 1440, value: 8 }], exception: 'Natale' });
        expect(days[2].blocks).toEqual([{ from: 0, to: 1440, value: 8 }]);
    });

    it('joins consecutive days with one name', () => {
        expect(dayRuns([{ date: '2026-08-31', name: 'Ferie' }, { date: '2026-09-01', name: 'Ferie' }, { date: '2026-12-25', name: 'Natale' }]))
            .toEqual([{ from: '2026-08-31', to: '2026-09-01', name: 'Ferie' }, { from: '2026-12-25', to: '2026-12-25', name: 'Natale' }]);
    });

    it('reads the notes of the log', () => {
        expect(runNote('weekly')).toBeNull();
        expect(runNote('the value in force, written on request')).toBeNull();
        expect(runNote('forced until 2026-12-24T15:50:34+01:00: Cleaning: line 2')).toEqual({ key: 'detail_forced', params: { until: '2026-12-24T15:50:34+01:00', reason: 'Cleaning: line 2' } });
        expect(runNote('forced until 2026-12-24T15:50:34+01:00')).toEqual({ key: 'detail_forced', params: { until: '2026-12-24T15:50:34+01:00', reason: '' } });
        expect(runNote('something new')).toBe('something new');
    });

    it('knows why a gateway refuses a write', () => {
        const refused = (tail: string) => runNote(`this gateway's driver does not write values ${tail}`);
        expect(refused('(BACNET_IP): commands are off for this gateway (writes_enabled)')).toEqual({ key: 'error_writes_off', params: { driver: 'BACNET_IP' } });
        expect(refused('(SNMP): SET is off for this gateway (writes_enabled)')).toEqual({ key: 'error_writes_off', params: { driver: 'SNMP' } });
        expect(refused('(CALCULATED): a calculated tag is computed from its expression, not written')).toEqual({ key: 'error_calculated', params: { driver: 'CALCULATED' } });
        expect(refused('(MBUS): meters are read, not commanded')).toEqual({ key: 'error_meter', params: { driver: 'MBUS' } });
        expect(refused('(BACNET_IP): analog-input points are not commanded (only outputs and values; never inputs or life safety)')).toEqual({ key: 'error_point_read', params: { driver: 'BACNET_IP' } });
        expect(refused('(OPCUA)')).toEqual({ key: 'error_driver_read', params: { driver: 'OPCUA' } });
        expect(runNote("step 1: tag Boiler: supply cannot be written: this gateway's driver does not write values (OPCUA)"))
            .toEqual({ key: 'error_tag', params: { tag: 'Boiler: supply', why: "this gateway's driver does not write values (OPCUA)" } });
        // One not foreseen keeps its own words, whole.
        expect(refused('(KNX_IP): bad group address')).toBe("this gateway's driver does not write values (KNX_IP): bad group address");
    });
});
