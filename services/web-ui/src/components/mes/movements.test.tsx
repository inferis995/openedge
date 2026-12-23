import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { mesApi, type Lot, type LotLink, type ProductionOrder } from '@/api/mes';
import { mesOperationsApi, type MachineOperations, type Operation } from '@/api/mesOperations';
import { qualityApi } from '@/api/qualityNc';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import LotQualityBar from '@/components/quality/LotQualityBar';
import { CurrentOperationCard } from './CurrentOperationCard';
import { RecordMovementDialog } from './RecordMovementDialog';

function wrap(ui: React.ReactNode) {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return render(<MemoryRouter><QueryClientProvider client={qc}>{ui}</QueryClientProvider></MemoryRouter>);
}

const refusal = (status: number, code: string) => ({ isAxiosError: true, response: { status, data: { error: code, code } } });

function login(role: 'user' | 'admin', manager = false) {
    useAuthStore.setState({ user: { id: 3, username: 'carla', role, org_id: 1 } as never });
    vi.spyOn(qualityApi, 'me').mockResolvedValue({ user_id: 3, manager, admin: role === 'admin' });
}

beforeEach(async () => {
    await i18n.changeLanguage('it');
    vi.spyOn(modulesApi, 'forOrg').mockResolvedValue([] as never);
    vi.spyOn(mesApi, 'orders').mockResolvedValue([{ id: 7, code: 'OP-7', item: 'ART', status: 'running' } as ProductionOrder]);
});
afterEach(() => { vi.restoreAllMocks(); useAuthStore.setState({ user: null }); });

describe('a consumption', () => {
    const open = async () => {
        wrap(<RecordMovementDialog onClose={() => {}} />);
        await screen.findByRole('option', { name: /OP-7/ });
        fireEvent.change(screen.getByLabelText('Ordine'), { target: { value: '7' } });
        fireEvent.change(screen.getByLabelText('Codice lotto'), { target: { value: 'RAW-1' } });
        fireEvent.change(screen.getByLabelText('Quantità'), { target: { value: '5' } });
    };
    const save = () => fireEvent.click(screen.getByRole('button', { name: 'Salva' }));

    it('makes a lot nobody received only when asked', async () => {
        login('user');
        const add = vi.spyOn(mesApi, 'addLink').mockRejectedValueOnce(refusal(400, 'lot_not_found')).mockResolvedValue({} as LotLink);
        await open();
        save();
        expect((await screen.findByRole('alert')).textContent).toContain('Nessun lotto con questo codice');
        expect(add.mock.calls[0][0].create_lot).toBe(false);
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        save();
        await waitFor(() => expect(add).toHaveBeenCalledTimes(2));
        expect(add.mock.calls[1][0]).toMatchObject({ kind: 'consumed', order_id: 7, lot_code: 'RAW-1', quantity: 5, create_lot: true });
    });

    it('of a held lot is offered to quality with a reason', async () => {
        login('user', true);
        const add = vi.spyOn(mesApi, 'addLink').mockRejectedValueOnce(refusal(409, 'lot_not_available')).mockResolvedValue({} as LotLink);
        await open();
        save();
        fireEvent.change(await screen.findByLabelText('Motivo della deroga'), { target: { value: 'deroga 12' } });
        save();
        await waitFor(() => expect(add).toHaveBeenCalledTimes(2));
        expect(add.mock.calls[1][0].override).toBe('deroga 12');
    });

    it('of a held lot is refused to the others', async () => {
        login('user');
        vi.spyOn(mesApi, 'addLink').mockRejectedValue(refusal(409, 'lot_expired'));
        await open();
        save();
        expect((await screen.findByRole('alert')).textContent).toContain('scaduto');
        expect(screen.queryByLabelText('Motivo della deroga')).toBeNull();
    });
});

describe('a lot in quarantine', () => {
    const lot = { id: 4, code: 'L', item: '', kind: 'raw', quantity: 1, uom: '', supplier: '', status: 'quarantine', notes: '' } as unknown as Lot;
    beforeEach(() => { vi.spyOn(qualityApi, 'list').mockResolvedValue([]); });

    it('is released by quality', async () => {
        login('user', true);
        wrap(<LotQualityBar lot={lot} />);
        expect(await screen.findByRole('button', { name: 'Rilascia' })).toBeTruthy();
    });

    it('is not offered to an operator', async () => {
        login('user');
        wrap(<LotQualityBar lot={lot} />);
        expect(await screen.findByText('Lo rilascia la qualità.')).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Rilascia' })).toBeNull();
    });
});

describe('pieces counted by hand', () => {
    it('are sent again with the same id when the answer is lost, with a new one the next time', async () => {
        const op = { id: 5, order_id: 7, order_code: 'OP-7', name: 'taglio', seq: 10, status: 'running', good_qty: 0, scrap_qty: 0, quantity: 10, progress: 0 } as unknown as Operation;
        vi.spyOn(mesOperationsApi, 'onMachine').mockResolvedValue({ operation: op, order: null, ready: [] } as unknown as MachineOperations);
        const send = vi.spyOn(mesOperationsApi, 'quantity').mockRejectedValueOnce({ isAxiosError: true, code: 'ERR_NETWORK' }).mockResolvedValue(op);
        wrap(<CurrentOperationCard asset={1} />);
        const plus = await screen.findByRole('button', { name: /\+1 buoni/ });
        fireEvent.click(plus);
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2), { timeout: 3000 });
        await waitFor(() => expect((plus as HTMLButtonElement).disabled).toBe(false));
        fireEvent.click(plus);
        await waitFor(() => expect(send).toHaveBeenCalledTimes(3));
        const ids = send.mock.calls.map((c) => c[2].client_id);
        expect(ids[0]).toBeTruthy();
        expect(ids[1]).toBe(ids[0]);
        expect(ids[2]).not.toBe(ids[0]);
    });

    it('that the server refuses are not sent again', async () => {
        const op = { id: 5, order_id: 7, order_code: 'OP-7', name: 'taglio', seq: 10, status: 'running', good_qty: 0, scrap_qty: 0, quantity: 10, progress: 0 } as unknown as Operation;
        vi.spyOn(mesOperationsApi, 'onMachine').mockResolvedValue({ operation: op, order: null, ready: [] } as unknown as MachineOperations);
        const send = vi.spyOn(mesOperationsApi, 'quantity').mockRejectedValue(refusal(400, ''));
        wrap(<CurrentOperationCard asset={1} />);
        const plus = await screen.findByRole('button', { name: /\+1 buoni/ });
        fireEvent.click(plus);
        await waitFor(() => expect((plus as HTMLButtonElement).disabled).toBe(false));
        expect(send).toHaveBeenCalledTimes(1);
    });
});
