import '@testing-library/jest-dom/vitest';
import { fireEvent, render, screen, within } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import i18n from '@/i18n';
import type { Mark } from './chart/types';
import { EventsPanel } from './EventsPanel';

const H = 3600e3, now = Date.parse('2026-12-24T12:00:00Z');
const marks: Mark[] = [
    { id: 'alarm-1', kind: 'alarm', from: now - 5 * H, to: now - 4 * H, open: false, tone: 'critical', severity: 'HIGH', title: 'Troppo caldo', text: '', source: 'temperatura' },
    { id: 'alarm-2', kind: 'alarm', from: now - 2 * H, to: null, open: true, tone: 'warning', severity: 'warning', title: 'Pressione bassa', text: '', source: 'pressione' },
    { id: 'outage-1', kind: 'outage', from: now - 3 * H, to: now - H, open: false, tone: 'neutral', title: 'plc1 non connesso', text: '' },
    { id: 'note-1', kind: 'note', from: now - H, to: null, tone: 'info', title: 'Cambio filtro', text: '', source: 'Tutto l\'impianto, anna' },
];
const base = { marks, now, tz: 'Europe/Rome', loading: false, error: null, tooMany: false, onRetry: vi.fn(), onGo: vi.fn(), onNote: vi.fn(), onAdd: vi.fn() };

describe('EventsPanel', () => {
    beforeEach(async () => { await i18n.changeLanguage('it'); });

    it('lists what happened, newest first, with the priority of an alarm by name', () => {
        render(<EventsPanel {...base} />);
        const rows = screen.getAllByRole('row').slice(1);
        expect(rows.map((r) => r.querySelectorAll('td')[3].textContent)).toEqual([
            'Cambio filtroTutto l\'impianto, anna', 'Pressione bassapressione', 'plc1 non connesso', 'Troppo caldotemperatura',
        ]);
        expect(within(rows[1]).getByRole('img', { name: 'avviso' })).toHaveTextContent('3');
        expect(within(rows[3]).getByRole('img', { name: 'alto' })).toHaveTextContent('2');
        // Over: the shape and the number stay, the colour goes.
        expect(rows[3].querySelector('path')).toHaveClass('fill-transparent');
        expect(rows[1].querySelector('path')).toHaveClass('fill-signal-warning');
        expect(within(rows[2]).queryByRole('img')).toBeNull();
    });

    it('goes to the moment of one', () => {
        const onGo = vi.fn();
        render(<EventsPanel {...base} onGo={onGo} />);
        fireEvent.click(screen.getByRole('button', { name: '24/12, 11:00:00' }));
        expect(onGo).toHaveBeenCalledWith(marks[1]);
    });
});
