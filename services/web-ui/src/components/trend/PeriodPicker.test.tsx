import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import i18n from '@/i18n';
import type { TrendPeriod } from '@/lib/trendPeriod';
import { PeriodPicker } from './PeriodPicker';

const at = (s: string) => Date.parse(s);
const now = at('2026-12-24T05:00:00Z'); // 6 in Rome

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

beforeEach(async () => {
    vi.useFakeTimers({ now, toFake: ['Date'] });
    await i18n.changeLanguage('it');
});
afterEach(() => vi.useRealTimers());

function open(value: TrendPeriod = { preset: '8h' }, extra: { tz?: string; since?: number } = {}) {
    const onChange = vi.fn();
    render(<PeriodPicker value={value} onChange={onChange} tz="Europe/Rome" {...extra} />);
    fireEvent.click(screen.getByRole('button', { name: /Periodo/ }));
    return { onChange, form: within(screen.getByRole('dialog', { name: 'Periodo' })) };
}
const field = (form: ReturnType<typeof open>['form'], name: string) => form.getByLabelText<HTMLInputElement>(name);
const type = (el: HTMLInputElement, text: string) => { fireEvent.change(el, { target: { value: text } }); fireEvent.blur(el); };

describe('PeriodPicker', () => {
    it('chooses a preset with one click', () => {
        const { onChange, form } = open();
        expect(form.getByRole('button', { name: 'Ultime 8 ore' })).toHaveAttribute('aria-pressed', 'true');
        fireEvent.click(form.getByRole('button', { name: 'Ieri' }));
        expect(onChange).toHaveBeenCalledWith({ preset: 'yesterday' });
        expect(screen.queryByRole('dialog')).toBeNull();
    });
    it('shows what is on screen, on the clock of the plant', () => {
        const { onChange, form } = open();
        expect(field(form, 'Inizio, data').value).toBe('23/12/2026');
        expect(field(form, 'Inizio, ora').value).toBe('22:00');
        expect(field(form, 'Fine, ora').value).toBe('06:00');
        // Applied as it is, it still follows the time that passes.
        fireEvent.click(form.getByRole('button', { name: 'Applica periodo' }));
        expect(onChange).toHaveBeenCalledWith({ preset: '8h' });
    });
    it('takes times as they are typed', () => {
        const { onChange, form } = open();
        type(field(form, 'Inizio, data'), '1/7');
        type(field(form, 'Inizio, ora'), '6');
        expect(field(form, 'Inizio, data').value).toBe('01/07/2026');
        expect(field(form, 'Inizio, ora').value).toBe('06:00');
        type(field(form, 'Fine, data'), '1/7/26');
        type(field(form, 'Fine, ora'), '1400');
        fireEvent.click(form.getByRole('button', { name: 'Applica periodo' }));
        expect(onChange).toHaveBeenCalledWith({ from: at('2026-07-01T04:00:00Z'), to: at('2026-07-01T12:00:00Z') });
    });
    it('says at the field that the end comes before the start', () => {
        const { onChange, form } = open();
        type(field(form, 'Fine, data'), '20/12/2026');
        expect(form.getByRole('alert')).toHaveTextContent('La fine deve essere dopo l\'inizio');
        expect(field(form, 'Fine, data')).toBeInvalid();
        fireEvent.click(form.getByRole('button', { name: 'Applica periodo' }));
        expect(onChange).not.toHaveBeenCalled();
    });
    it('names the zone where the clock of the reader shows another time', () => {
        const { form } = open({ preset: '8h' }, { tz: 'Pacific/Auckland' });
        expect(form.getByText(/Pacific\/Auckland/)).toBeInTheDocument();
    });
    it('goes back to the first reading', () => {
        const since = at('2025-12-24T09:00:00Z');
        const { onChange, form } = open({ preset: '8h' }, { since });
        fireEvent.click(form.getByRole('button', { name: 'Dalla prima lettura, 24/12/2025' }));
        expect(onChange).toHaveBeenCalledWith({ from: since, to: now });
    });
    it('goes through the presets with the arrows', () => {
        const { form } = open();
        const eight = form.getByRole('button', { name: 'Ultime 8 ore' });
        eight.focus();
        fireEvent.keyDown(eight, { key: 'ArrowRight' });
        expect(form.getByRole('button', { name: 'Ultime 12 ore' })).toHaveFocus();
    });
});
