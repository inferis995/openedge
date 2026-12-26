import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@/i18n';
import i18n from '@/i18n';
import type { CCP } from '@/api/compliance';
import { limitsProblem } from '@/lib/haccp';
import CcpForm from './CcpForm';

function Harness({ initial, onValue }: { initial: Partial<CCP>; onValue: (c: Partial<CCP>) => void }) {
    const [v, setV] = useState(initial);
    return (
        <QueryClientProvider client={new QueryClient()}>
            <CcpForm value={v} onChange={(c) => { setV(c); onValue(c); }} />
        </QueryClientProvider>
    );
}

describe('CCP limits form', () => {
    it('a new point takes the usual limits of its kind, and a negative limit can be typed', async () => {
        await i18n.changeLanguage('it');
        let last: Partial<CCP> = {};
        render(<Harness initial={{ kind: 'cold_room', unit: '°C', limit_max: 4, enabled: true }} onValue={(c) => { last = c; }} />);
        expect(screen.getByText(/conforme se è ≤ 4 °C/)).toBeTruthy();
        fireEvent.change(screen.getByLabelText('Tipo'), { target: { value: 'cooking' } });
        expect(last).toMatchObject({ kind: 'cooking', unit: '°C', limit_min: 75, limit_max: null });
        const max = screen.getByLabelText('Limite critico massimo') as HTMLInputElement;
        fireEvent.change(max, { target: { value: '-' } });
        expect(max.value).toBe('-');
        fireEvent.change(max, { target: { value: '-18' } });
        expect(last.limit_max).toBe(-18);
        expect(screen.getByRole('alert').textContent).toMatch(/minimo è più alto/);
    });

    it('does not take a limit it cannot read for no limit', async () => {
        await i18n.changeLanguage('it');
        let last: Partial<CCP> = {};
        render(<Harness initial={{ id: 3, name: 'Cloro', kind: 'cooking', unit: 'ppm', limit_min: 2, limit_max: 900 }} onValue={(c) => { last = c; }} />);
        const max = screen.getByLabelText('Limite critico massimo') as HTMLInputElement;
        fireEvent.change(max, { target: { value: '1.500' } });
        expect(max.value).toBe('1.500');
        expect(max.getAttribute('aria-invalid')).toBe('true');
        expect(screen.getByRole('alert').textContent).toMatch(/senza separare le migliaia/);
        expect(limitsProblem(last)).toBe('tags.problem.bad_number');
        fireEvent.change(max, { target: { value: '1500' } });
        expect(limitsProblem(last)).toBeNull();
    });

    it('keeps the JSON view as the advanced option', async () => {
        await i18n.changeLanguage('it');
        let last: Partial<CCP> = {};
        render(<Harness initial={{ id: 3, name: 'Cella', kind: 'cold_room', unit: '°C', limit_max: 4 }} onValue={(c) => { last = c; }} />);
        fireEvent.click(screen.getByRole('button', { name: /Avanzate/ }));
        const area = screen.getByLabelText('JSON') as HTMLTextAreaElement;
        expect(JSON.parse(area.value)).toMatchObject({ id: 3, limit_max: 4 });
        fireEvent.change(area, { target: { value: JSON.stringify({ id: 3, name: 'Cella', kind: 'cold_room', unit: '°C', limit_max: 5 }) } });
        expect(last.limit_max).toBe(5);
    });
});
