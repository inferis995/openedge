import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@/i18n';
import i18n from '@/i18n';
import type { Lot } from '@/api/mes';
import { gs1Api } from '@/api/gs1';
import { mesApi } from '@/api/mes';
import Gs1LabelDialog from './Gs1LabelDialog';
import Gs1ScanBox from './Gs1ScanBox';

const lot: Lot = {
    id: 4, code: 'L2612A', item: 'BISC-1', kind: 'finished', quantity: 10, uom: 'pz', supplier: '', status: 'available',
    notes: '', created_at: '2026-12-01T08:00:00Z', production_date: '2026-12-01', expiry_date: null, custom: { secret: 'x' },
};

function wrap(ui: React.ReactNode) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>);
}

describe('GS1 label', () => {
    it('shows the codes of a lot and saves its dates without its custom values', async () => {
        await i18n.changeLanguage('it');
        vi.spyOn(gs1Api, 'lotLabel').mockResolvedValue({
            elements: [{ ai: '01', title: 'GTIN', value: '08012345678907' }, { ai: '11', title: 'PROD DATE', value: '261201', date: '2026-12-01' },
                { ai: '10', title: 'BATCH/LOT', value: 'L2612A' }],
            hri: '(01)08012345678907(11)261201(10)L2612A',
            digital_link: 'https://id.gs1.org/01/08012345678907/10/L2612A?11=261201',
            qr_png: 'data:image/png;base64,AA==', gs1_128_png: 'data:image/png;base64,AA==',
            article: { id: 1, code: 'BISC-1', name: 'Biscotti', uom: 'pz', gtin: '08012345678907' }, lot,
        });
        const save = vi.spyOn(mesApi, 'saveLot').mockResolvedValue(lot);
        wrap(<Gs1LabelDialog target={{ kind: 'lot', lot }} onClose={() => {}} />);
        expect(await screen.findByText('(01)08012345678907(11)261201(10)L2612A')).toBeTruthy();
        expect(screen.getByAltText('QR code GS1 Digital Link')).toBeTruthy();
        expect(screen.getByText('2026-12-01')).toBeTruthy();
        fireEvent.change(screen.getByLabelText('Data di scadenza'), { target: { value: '2027-12-31' } });
        fireEvent.click(screen.getByRole('button', { name: 'Salva date' }));
        await waitFor(() => expect(save).toHaveBeenCalled());
        const body = save.mock.calls[0][0];
        expect(body.expiry_date).toBe('2027-12-31');
        expect(body.production_date).toBe('2026-12-01');
        expect('custom' in body).toBe(false);
        // Nor its state: the lot may have been held since the page read it.
        expect('status' in body).toBe(false);
    });

    it('explains why a lot has no label', async () => {
        await i18n.changeLanguage('it');
        vi.spyOn(gs1Api, 'lotLabel').mockRejectedValue({ isAxiosError: true, response: { status: 422, data: { error: 'article BISC-1 has no GTIN' } } });
        wrap(<Gs1LabelDialog target={{ kind: 'lot', lot }} onClose={() => {}} />);
        expect(await screen.findByRole('alert')).toBeTruthy();
        expect((screen.getByRole('button', { name: /Stampa/ }) as HTMLButtonElement).disabled).toBe(true);
    });
});

describe('GS1 scan', () => {
    it('opens the lot a scanned code names', async () => {
        await i18n.changeLanguage('it');
        vi.spyOn(gs1Api, 'parse').mockResolvedValue({
            elements: [{ ai: '01', title: 'GTIN', value: '08012345678907' }, { ai: '10', title: 'BATCH/LOT', value: 'L2612A' }],
            hri: '(01)08012345678907(10)L2612A', lot,
            article: { id: 1, code: 'BISC-1', name: 'Biscotti', uom: 'pz', gtin: '08012345678907' },
        });
        const onLot = vi.fn();
        wrap(<Gs1ScanBox onLot={onLot} />);
        const box = screen.getByLabelText('Scansiona un codice GS1');
        fireEvent.change(box, { target: { value: 'https://id.gs1.org/01/08012345678907/10/L2612A' } });
        fireEvent.keyDown(box, { key: 'Enter' });
        await waitFor(() => expect(onLot).toHaveBeenCalledWith(lot));
        expect(screen.getByText('(01)08012345678907(10)L2612A')).toBeTruthy();
    });
});
