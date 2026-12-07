import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import '@/i18n';
import i18n from '@/i18n';
import type { Calendar } from '@/api/reports';
import BandCalendarEditor from './BandCalendarEditor';
import {
    calendarWithGrid, gridCompatible, gridFromCalendar, hoursByBand, parseCalendar, parseHoliday, rulesFromGrid,
} from '@/lib/bandCalendar';

// The ARERA F1/F2/F3 preset, as internal/reports/bands.go ships it.
const arera: Calendar = {
    bands: [
        { key: 'F1', name: 'F1 – punta', color: '#dc2626' },
        { key: 'F2', name: 'F2 – intermedia', color: '#f59e0b' },
        { key: 'F3', name: 'F3 – fuori punta', color: '#16a34a' },
    ],
    rules: [
        { days: [1, 2, 3, 4, 5], from: '08:00', to: '19:00', band: 'F1' },
        { days: [1, 2, 3, 4, 5], from: '07:00', to: '08:00', band: 'F2' },
        { days: [1, 2, 3, 4, 5], from: '19:00', to: '23:00', band: 'F2' },
        { days: [6], from: '07:00', to: '23:00', band: 'F2' },
    ],
    default_band: 'F3',
    holiday_band: 'F3',
    holidays: { fixed: ['01-01', '12-25'], easter_monday: true },
};

const sortRules = (c: Calendar) => [...c.rules].sort((a, b) => `${a.band}${a.from}${a.days}`.localeCompare(`${b.band}${b.from}${b.days}`));

describe('band calendar grid', () => {
    it('reads the ARERA week: 55 h of F1, 41 h of F2, 72 h of F3', () => {
        const g = gridFromCalendar(arera);
        expect(g[0][7]).toBe('F2');
        expect(g[0][8]).toBe('F1');
        expect(g[0][18]).toBe('F1');
        expect(g[0][19]).toBe('F2');
        expect(g[0][23]).toBe('F3');
        expect(g[5][12]).toBe('F2');
        expect(g[6][12]).toBe('F3');
        expect(hoursByBand(g)).toEqual({ F1: 55, F2: 41, F3: 72 });
    });

    it('round-trips: calendar → grid → calendar gives the same rules and keeps the rest', () => {
        expect(gridCompatible(arera)).toBe(true);
        const back = calendarWithGrid(arera, gridFromCalendar(arera));
        expect(sortRules(back)).toEqual(sortRules(arera));
        expect(back.bands).toEqual(arera.bands);
        expect(back.holidays).toEqual(arera.holidays);
        expect(back.holiday_band).toBe('F3');
        // And the JSON of the round trip reads back to the same week.
        expect(gridFromCalendar(JSON.parse(JSON.stringify(back)) as Calendar)).toEqual(gridFromCalendar(arera));
    });

    it('merges the days with the same hours into one rule, all days without "days"', () => {
        const g = gridFromCalendar({ ...arera, rules: [] });
        for (const d of g) for (let h = 9; h < 12; h++) d[h] = 'F1';
        expect(rulesFromGrid(g, 'F3')).toEqual([{ from: '09:00', to: '12:00', band: 'F1' }]);
    });

    it('first rule wins on overlaps, as on the server', () => {
        const c: Calendar = { ...arera, rules: [{ from: '08:00', to: '12:00', band: 'F1' }, { from: '10:00', to: '14:00', band: 'F2' }] };
        const g = gridFromCalendar(c);
        expect(g[2].slice(8, 14)).toEqual(['F1', 'F1', 'F1', 'F1', 'F2', 'F2']);
    });

    it('does not pretend to show half hours or seasonal rules', () => {
        expect(gridCompatible({ ...arera, rules: [{ from: '07:30', to: '08:00', band: 'F2' }] })).toBe(false);
        expect(gridCompatible({ ...arera, rules: [{ months: [6, 7], from: '08:00', to: '20:00', band: 'F1' }] })).toBe(false);
    });

    it('parses holidays and calendars', () => {
        expect(parseHoliday('12-25')).toEqual({ kind: 'fixed', value: '12-25' });
        expect(parseHoliday('2026-08-14')).toEqual({ kind: 'dates', value: '2026-08-14' });
        expect(parseHoliday('02-30')).toBeNull();
        expect(parseHoliday('25/12')).toBeNull();
        expect(parseCalendar('{"bands":[{"key":"A"}],"rules":[],"default_band":"A"}')?.holidays).toEqual({});
        expect(parseCalendar('nope')).toBeNull();
    });
});

function Harness({ initial, onValue }: { initial: Calendar; onValue: (c: Calendar) => void }) {
    const [v, setV] = useState(initial);
    return <BandCalendarEditor value={v} onChange={(c) => { setV(c); onValue(c); }} />;
}

describe('BandCalendarEditor', () => {
    it('paints an hour with the chosen band and writes the rules', async () => {
        await i18n.changeLanguage('it');
        let last: Calendar = arera;
        render(<Harness initial={arera} onValue={(c) => { last = c; }} />);
        // Sunday 10:00 is F3; paint it F1.
        fireEvent.click(screen.getByRole('radio', { name: /F1/ }));
        const cell = document.querySelector('[data-day="6"][data-hour="10"]') as HTMLElement;
        fireEvent.pointerDown(cell);
        fireEvent.pointerUp(cell);
        expect(gridFromCalendar(last)[6][10]).toBe('F1');
        expect(last.rules).toContainEqual({ days: [7], from: '10:00', to: '11:00', band: 'F1' });
        // The other hours did not move.
        const before = gridFromCalendar(arera);
        const after = gridFromCalendar(last);
        after[6][10] = before[6][10];
        expect(after).toEqual(before);
    });

    it('adds a holiday and keeps the JSON view in step', async () => {
        await i18n.changeLanguage('it');
        let last: Calendar = arera;
        render(<Harness initial={arera} onValue={(c) => { last = c; }} />);
        const input = screen.getByLabelText(/Aggiungi data/);
        fireEvent.change(input, { target: { value: '08-14' } });
        fireEvent.keyDown(input, { key: 'Enter' });
        expect(last.holidays.fixed).toEqual(['01-01', '08-14', '12-25']);
        fireEvent.click(screen.getByRole('button', { name: /Avanzate/ }));
        const area = screen.getByLabelText('JSON') as HTMLTextAreaElement;
        expect(JSON.parse(area.value)).toEqual(last);
        // An edit in the JSON reaches the calendar; a broken one is reported.
        fireEvent.change(area, { target: { value: JSON.stringify({ ...last, default_band: 'F2' }) } });
        expect(last.default_band).toBe('F2');
        fireEvent.change(area, { target: { value: '{' } });
        expect(screen.getByRole('alert').textContent).toMatch(/JSON non valido/);
    });
});
