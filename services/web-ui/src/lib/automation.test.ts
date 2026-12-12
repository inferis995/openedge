import { describe, expect, it } from 'vitest';
import { clockMinutes, copyDay, dayBlocks, dayProblem, formatValue, valueFromInput, weekBlocks } from './automation';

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
});
