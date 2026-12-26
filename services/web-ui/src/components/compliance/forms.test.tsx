import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { complianceApi, haccpApi, type CCP, type Deviation } from '@/api/compliance';
import i18n from '@/i18n';
import CorrectiveDialog from './CorrectiveDialog';
import LegalHolds from './LegalHolds';
import VerificationDialog from './VerificationDialog';

vi.mock('@/components/automation/common', () => ({
    TagsField: ({ onChange }: { onChange: (ids: number[]) => void }) => <button type="button" onClick={() => onChange([12])}>pick tag</button>,
}));
vi.mock('@/components/automation/useOrgTags', () => ({ useOrgTags: () => ({ data: [] }) }));

const wrap = (ui: ReactNode) => <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>;
const deviation = (id: number, name: string) => ({ id, ccp_id: id, ccp_name: name, started_at: '2026-12-26T09:00:00Z', limit_max: 4, peak_value: 6, status: 'open' }) as Deviation;

describe('compliance forms', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        vi.spyOn(haccpApi, 'ccps').mockResolvedValue([]);
        vi.spyOn(complianceApi, 'holds').mockResolvedValue([]);
    });

    it('does not carry a corrective action from one deviation to the next', async () => {
        const client = wrap(<CorrectiveDialog deviation={deviation(1, 'A')} onClose={vi.fn()} />);
        const { rerender } = render(client);
        fireEvent.change(await screen.findByLabelText('Che cosa è stato fatto'), { target: { value: 'porta chiusa' } });
        expect((screen.getByRole('button', { name: "Registra l'azione" }) as HTMLButtonElement).disabled).toBe(false);
        rerender(wrap(<CorrectiveDialog deviation={deviation(2, 'B')} onClose={vi.fn()} />));
        expect((await screen.findByLabelText<HTMLTextAreaElement>('Che cosa è stato fatto')).value).toBe('');
        expect((screen.getByRole('button', { name: "Registra l'azione" }) as HTMLButtonElement).disabled).toBe(true);
    });

    it('leaves out the tags of a hold that is no longer on the history', async () => {
        const create = vi.spyOn(complianceApi, 'createHold').mockResolvedValue({} as never);
        render(wrap(<LegalHolds />));
        fireEvent.click(await screen.findByRole('button', { name: 'Nuovo blocco legale' }));
        fireEvent.change(screen.getByLabelText('Nome'), { target: { value: 'Verifica' } });
        fireEvent.click(screen.getByText('pick tag'));
        fireEvent.change(screen.getByLabelText('Dati'), { target: { value: 'all' } });
        fireEvent.click(screen.getByRole('button', { name: 'Metti il blocco' }));
        await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: 'Verifica', data_class: 'all', tag_ids: [] })));
    });

    it('wants to know what was wrong with a check that failed', async () => {
        const add = vi.spyOn(haccpApi, 'addVerification').mockResolvedValue({});
        const onClose = vi.fn();
        render(wrap(<VerificationDialog ccps={[{ id: 1, name: 'A' }, { id: 2, name: 'B' }] as CCP[]} point={2} onClose={onClose} />));
        const save = screen.getByRole<HTMLButtonElement>('button', { name: 'Registra la verifica' });
        expect(save.disabled).toBe(false);
        fireEvent.change(screen.getByLabelText('Esito'), { target: { value: 'not_ok' } });
        expect(save.disabled).toBe(true);
        fireEvent.change(screen.getByLabelText('Nota'), { target: { value: 'segna 2 °C in più' } });
        fireEvent.click(save);
        await waitFor(() => expect(add).toHaveBeenCalledWith({ ccp_id: 2, kind: 'record_review', result: 'not_ok', note: 'segna 2 °C in più' }));
        await waitFor(() => expect(onClose).toHaveBeenCalled());
    });
});
