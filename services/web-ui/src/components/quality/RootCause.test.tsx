import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import '@/i18n';
import i18n from '@/i18n';
import { FiveWhys, Ishikawa } from './RootCause';
import { ScanInput } from '@/components/scan/ScanInput';

describe('root cause tools', () => {
    it('asks the next why from the answer before', async () => {
        await i18n.changeLanguage('it');
        const onChange = vi.fn();
        render(<FiveWhys value={[{ question: 'Perché le bave?', answer: 'Stampo usurato' }]} onChange={onChange} />);
        fireEvent.click(screen.getByRole('button', { name: 'Ancora perché' }));
        expect(onChange).toHaveBeenCalledWith([
            { question: 'Perché le bave?', answer: 'Stampo usurato' },
            { question: 'Perché Stampo usurato?', answer: '' },
        ]);
    });

    it('files a cause under its 6M bone and shows the problem at the head', async () => {
        await i18n.changeLanguage('it');
        const onChange = vi.fn();
        render(<Ishikawa value={{ machine: ['Stampo usurato'] }} onChange={onChange} problem="Bave su 20 pezzi" />);
        expect(screen.getByText('Bave su 20 pezzi')).toBeInTheDocument();
        expect(screen.getByText('• Stampo usurato')).toBeInTheDocument();
        const input = screen.getByLabelText('Aggiungi una causa a Metodo');
        fireEvent.change(input, { target: { value: 'Nessun piano di manutenzione' } });
        fireEvent.submit(input.closest('form') as HTMLFormElement);
        expect(onChange).toHaveBeenCalledWith({ machine: ['Stampo usurato'], method: ['Nessun piano di manutenzione'] });
    });

    it('takes a keyboard-wedge scan: the code and Enter', async () => {
        await i18n.changeLanguage('it');
        const onCode = vi.fn();
        render(<ScanInput onCode={onCode} />);
        const input = screen.getByLabelText('Scansiona o digita il codice');
        fireEvent.change(input, { target: { value: 'OE:B:0042' } });
        fireEvent.submit(input.closest('form') as HTMLFormElement);
        expect(onCode).toHaveBeenCalledWith('OE:B:0042');
        expect((input as HTMLInputElement).value).toBe('');
    });
});
