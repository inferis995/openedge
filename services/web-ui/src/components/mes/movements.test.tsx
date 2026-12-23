import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import i18n from '@/i18n';
import { mesApi, type Lot, type LotLink, type OrderSummary, type ProductionOrder } from '@/api/mes';
import { mesOperationsApi, type MachineOperations, type Operation } from '@/api/mesOperations';
import { qualityApi } from '@/api/qualityNc';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import LotQualityBar from '@/components/quality/LotQualityBar';
import { untilAnswered } from '@/lib/quantityEntry';
import ProductionOrdersPage from '@/pages/ProductionOrdersPage';
import { CurrentOperationCard } from './CurrentOperationCard';
import { EditLotDialog } from './EditLotDialog';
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

    it('says how much the new lot holds, when it is known', async () => {
        login('user');
        const add = vi.spyOn(mesApi, 'addLink').mockResolvedValue({} as LotLink);
        await open();
        expect(screen.queryByLabelText(/Quantità ricevuta/)).toBeNull();
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        fireEvent.change(screen.getByLabelText(/Quantità ricevuta/), { target: { value: '40' } });
        save();
        await waitFor(() => expect(add).toHaveBeenCalled());
        expect(add.mock.calls[0][0]).toMatchObject({ quantity: 5, create_lot: true, lot_quantity: 40 });
    });

    it('asks again whether a code corrected after a refusal is new', async () => {
        login('user');
        const add = vi.spyOn(mesApi, 'addLink').mockRejectedValue(refusal(400, 'lot_not_found'));
        await open();
        // Ticked first, then the code: it stays.
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        fireEvent.change(screen.getByLabelText('Codice lotto'), { target: { value: 'RWA-1' } });
        expect((screen.getByLabelText(/lotto nuovo/) as HTMLInputElement).checked).toBe(true);
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        save();
        await screen.findByRole('alert');
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        fireEvent.change(screen.getByLabelText('Codice lotto'), { target: { value: 'RAW-11' } });
        save();
        await waitFor(() => expect(add).toHaveBeenCalledTimes(2));
        expect(add.mock.calls[1][0]).toMatchObject({ lot_code: 'RAW-11', create_lot: false });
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

    it('is released by quality, as it was seen and nothing else', async () => {
        login('user', true);
        const save = vi.spyOn(mesApi, 'saveLot').mockResolvedValue(lot);
        wrap(<LotQualityBar lot={lot} />);
        fireEvent.click(await screen.findByRole('button', { name: 'Rilascia' }));
        await waitFor(() => expect(save).toHaveBeenCalled());
        expect(save.mock.calls[0][0]).toEqual({ id: 4, status: 'released', seen_status: 'quarantine' });
    });

    it('is not offered to an operator', async () => {
        login('user');
        wrap(<LotQualityBar lot={lot} />);
        expect(await screen.findByText('Lo rilascia la qualità.')).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Rilascia' })).toBeNull();
    });
});

describe('a change of a lot', () => {
    const lot = { id: 4, code: 'L', item: 'ART', kind: 'raw', quantity: 5, uom: 'kg', supplier: 'Rossi', status: 'available', notes: '' } as unknown as Lot;

    it('sends only what changed', async () => {
        login('user');
        const save = vi.spyOn(mesApi, 'saveLot').mockResolvedValue(lot);
        const done = vi.fn();
        wrap(<EditLotDialog lot={lot} onSaved={done} onClose={() => {}} />);
        expect((screen.getByRole('button', { name: 'Salva' }) as HTMLButtonElement).disabled).toBe(true);
        fireEvent.change(screen.getByLabelText('Quantità'), { target: { value: '40' } });
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        await waitFor(() => expect(done).toHaveBeenCalledWith(lot));
        expect(save.mock.calls[0][0]).toEqual({ id: 4, quantity: 40, seen_status: 'available' });
    });

    it('that is held leaves its quantity to quality', async () => {
        login('user');
        wrap(<EditLotDialog lot={{ ...lot, status: 'quarantine' }} onSaved={() => {}} onClose={() => {}} />);
        for (const name of ['Quantità', 'Unità', 'Articolo', 'Tipo']) expect((screen.getByLabelText(name) as HTMLInputElement).disabled).toBe(true);
        expect((screen.getByLabelText('Note') as HTMLInputElement).disabled).toBe(false);
        expect(screen.getByText(/solo la qualità/)).toBeTruthy();
    });

    it('that is held is changed by quality', async () => {
        login('user', true);
        wrap(<EditLotDialog lot={{ ...lot, status: 'quarantine' }} onSaved={() => {}} onClose={() => {}} />);
        await waitFor(() => expect((screen.getByLabelText('Quantità') as HTMLInputElement).disabled).toBe(false));
    });
});

describe('an entry with no answer', () => {
    it('is asked again until there is one, never after a refusal', () => {
        for (const error of [{ isAxiosError: true, code: 'ERR_NETWORK' }, ...[502, 503, 504].map((status) => refusal(status, ''))]) {
            expect(untilAnswered.retry(500, error)).toBe(true);
        }
        for (const status of [400, 403, 409, 500]) expect(untilAnswered.retry(0, refusal(status, ''))).toBe(false);
        expect(untilAnswered.retryDelay(0)).toBeLessThanOrEqual(1000);
        expect(untilAnswered.retryDelay(40)).toBe(10_000);
    });

    it('stays with its order when another one is opened', async () => {
        login('user');
        vi.spyOn(mesApi, 'order').mockImplementation(async (id: number) => ({
            order: { id, code: `OP-${id}`, item: 'ART', item_description: '', uom: 'pz', status: 'running', source: 'manual', quantity: 100, good_qty: 0, scrap_qty: 0, progress: 0, operations: 0, notes: '' },
            oee: { availability: 0, performance: 0, quality: 0, oee: 0 }, active_seconds: 0, downtime: [], events: [], process_values: [],
        }) as unknown as OrderSummary);
        const send = vi.spyOn(mesApi, 'quantity').mockRejectedValueOnce({ isAxiosError: true, code: 'ERR_NETWORK' }).mockResolvedValue({} as ProductionOrder);
        const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
        render(
            <MemoryRouter initialEntries={['/production-orders/7']}>
                <QueryClientProvider client={qc}>
                    <Link to="/production-orders/8">altro</Link>
                    <Routes><Route path="/production-orders/:id" element={<ProductionOrdersPage />} /></Routes>
                </QueryClientProvider>
            </MemoryRouter>,
        );
        await screen.findAllByText(/OP-7/);
        const [good] = screen.getAllByRole('spinbutton');
        fireEvent.change(good, { target: { value: '10' } });
        fireEvent.click(screen.getByRole('button', { name: 'Registra' }));
        await waitFor(() => expect(send).toHaveBeenCalledTimes(1));
        fireEvent.click(screen.getByText('altro'));
        await screen.findAllByText(/OP-8/);
        expect((screen.getAllByRole('spinbutton')[0] as HTMLInputElement).value).toBe('');
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2), { timeout: 3000 });
        expect(send.mock.calls.map((c) => c[0])).toEqual([7, 7]);
        expect(send.mock.calls[1][1]).toEqual(send.mock.calls[0][1]);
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
        expect((await screen.findByRole('status')).textContent).toContain('non ha ancora risposto');
        expect((plus as HTMLButtonElement).disabled).toBe(true);
        await waitFor(() => expect(send).toHaveBeenCalledTimes(2), { timeout: 3000 });
        await waitFor(() => expect(screen.queryByRole('status')).toBeNull());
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
