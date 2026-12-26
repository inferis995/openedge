import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeAll, describe, expect, it, vi } from 'vitest';
import type { HistoryAnswer } from '@/api/history';
import type { OtherPeriod } from '@/hooks/useTrendData';
import i18n from '@/i18n';
import { ComparedWith, NotStored } from './OverChart';

const FROM = Date.parse('2026-10-18T00:56:00Z'), TO = Date.parse('2026-10-18T04:56:00Z');
const found = (value: number | null) => ({ series: [{ id: 1, times: value === null ? [] : [FROM], columns: { value: value === null ? [] : [value] } }] }) as unknown as HistoryAnswer;
const other = (o: Partial<OtherPeriod>): OtherPeriod => ({ window: { from: FROM, to: TO }, answer: found(3), settled: true, error: null, refetch: vi.fn(), ...o });
const show = (o: OtherPeriod | null, onOff = vi.fn()) => render(<ComparedWith other={o} ids={[1]} tz="Europe/Rome" onOff={onOff} />);

describe('over the chart', () => {
    beforeAll(async () => { await i18n.changeLanguage('it'); });

    it('says which period the thin curves are of, and takes them away', () => {
        const off = vi.fn();
        show(other({}), off);
        expect(screen.getByText(/In sottile un altro periodo: 18\/10.*02:56 – 06:56/)).toBeInTheDocument();
        fireEvent.click(screen.getByRole('button', { name: 'Togli il confronto' }));
        expect(off).toHaveBeenCalled();
    });
    it('says why there is no other curve: nothing in that period, or it is this very one', () => {
        const h = show(other({ answer: found(null) }));
        expect(screen.getByText(/non c'è nessun valore: 18\/10/)).toBeInTheDocument();
        h.unmount();
        show(other({ window: null, answer: undefined }));
        expect(screen.getByText(/quello che il grafico mostra già/)).toBeInTheDocument();
    });
    it('says that the other period could not be read, and reads it again', () => {
        const o = other({ window: undefined, answer: undefined, error: new Error('no') });
        show(o);
        expect(screen.getByRole('alert')).toHaveTextContent('Il periodo di confronto non si è potuto leggere.');
        fireEvent.click(screen.getByRole('button', { name: 'Riprova' }));
        expect(o.refetch).toHaveBeenCalled();
    });
    it('is silent when there is nothing to say', () => {
        const { container } = show(null);
        expect(container).toBeEmptyDOMElement();
        expect(show(other({ window: undefined, answer: undefined })).container).toBeEmptyDOMElement();
    });
    it('names the pens that are not stored, three at most', () => {
        render(<MemoryRouter><NotStored names={['a', 'b', 'c', 'd']} /></MemoryRouter>);
        expect(screen.getByText(/a, b, c…/)).toBeInTheDocument();
        expect(screen.getByRole('link')).toHaveAttribute('href', '/history-storage');
    });
});
