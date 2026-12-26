import { expect, it } from 'vitest';
import cases from './tagScaling.cases.json';
import { convert, euRange, reversible, type Conversion } from './tagScaling';

type Case = { name: string; conversion: Conversion; readings: [raw: number, value: number | null, reason: string][] };

// The server runs on the same cases (internal/scaling/shared_test.go).
it.each(cases as unknown as Case[])('converts as the server does: $name', ({ conversion, readings }) => {
    for (const [raw, value, reason] of readings) {
        const got = convert(raw, conversion);
        expect([raw, got.reason ?? '']).toEqual([raw, reason]);
        if (value === null) expect(got.value).toBeNull();
        else expect(got.value).toBeCloseTo(value, 6);
    }
});

it('gives the range of a table by its points', () => {
    expect(euRange({ ...(cases[0].conversion as Conversion), scaling_mode: 'table', scaling_table: [[0, 0], [50, 120], [100, 300]] })).toEqual([0, 300]);
});

it('knows a table that cannot be written through', () => {
    expect(reversible([[0, 0], [1, 5], [2, 9]])).toBe(true);
    expect(reversible([[0, 9], [1, 5], [2, 1]])).toBe(true);
    expect(reversible([[0, 0], [1, 5], [2, 5]])).toBe(false);
});
