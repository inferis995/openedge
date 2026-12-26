import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { onlineManager, QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import i18n from '@/i18n';
import { mesApi, type Lot, type LotLink, type OrderSummary, type ProductionOrder } from '@/api/mes';
import { mesOperationsApi, type MachineOperations, type Operation } from '@/api/mesOperations';
import { gs1Api } from '@/api/gs1';
import { qualityApi } from '@/api/qualityNc';
import { modulesApi } from '@/api/modules';
import { useAuthStore } from '@/stores/useAuthStore';
import LotQualityBar from '@/components/quality/LotQualityBar';
import { untilAnswered } from '@/lib/quantityEntry';
import * as confirm from '@/lib/confirm';
import OperatorPanelPage from '@/pages/OperatorPanelPage';
import ProductionOrdersPage from '@/pages/ProductionOrdersPage';
import TraceabilityPage from '@/pages/TraceabilityPage';
import { CurrentOperationCard } from './CurrentOperationCard';
import { EditLotDialog } from './EditLotDialog';
import { RecordMovementDialog } from './RecordMovementDialog';

function wrap(ui: React.ReactNode, at = '/') {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    return render(<MemoryRouter initialEntries={[at]}><QueryClientProvider client={qc}>{ui}</QueryClientProvider></MemoryRouter>);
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

    it('forgets that a refused code was new when it is corrected later', async () => {
        login('user');
        const add = vi.spyOn(mesApi, 'addLink').mockRejectedValue(refusal(400, 'lot_not_found'));
        await open();
        save();
        await screen.findByRole('alert');
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        fireEvent.change(screen.getByLabelText(/Quantità ricevuta/), { target: { value: '40' } });
        fireEvent.change(screen.getByLabelText('Codice lotto'), { target: { value: 'RAW-11' } });
        save();
        await waitFor(() => expect(add).toHaveBeenCalledTimes(2));
        expect(add.mock.calls[1][0]).toMatchObject({ lot_code: 'RAW-11', create_lot: false });
        expect(add.mock.calls[1][0].lot_quantity).toBeUndefined();
        fireEvent.click(screen.getByLabelText(/lotto nuovo/));
        expect((screen.getByLabelText(/Quantità ricevuta/) as HTMLInputElement).value).toBe('');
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
    const TOTAL = 'Quantità ricevuta o prodotta in tutto';
    const lot = { id: 4, code: 'L', item: 'ART', kind: 'raw', quantity: 5, uom: 'kg', supplier: 'Rossi', status: 'available', notes: '' } as unknown as Lot;

    it('sends only what changed', async () => {
        login('user');
        const save = vi.spyOn(mesApi, 'saveLot').mockResolvedValue(lot);
        const done = vi.fn();
        wrap(<EditLotDialog lot={lot} onClose={done} />);
        expect((screen.getByRole('button', { name: 'Salva' }) as HTMLButtonElement).disabled).toBe(true);
        fireEvent.change(screen.getByLabelText(TOTAL), { target: { value: '40' } });
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        await waitFor(() => expect(done).toHaveBeenCalled());
        expect(save.mock.calls[0][0]).toEqual({ id: 4, quantity: 40, seen_status: 'available' });
    });

    it('that is held leaves its quantity to quality', async () => {
        login('user');
        wrap(<EditLotDialog lot={{ ...lot, status: 'quarantine' }} onClose={() => {}} />);
        for (const name of [TOTAL, 'Unità', 'Articolo', 'Tipo']) expect((screen.getByLabelText(name) as HTMLInputElement).disabled).toBe(true);
        expect((screen.getByLabelText('Note') as HTMLInputElement).disabled).toBe(false);
        expect(screen.getByText(/solo la qualità/)).toBeTruthy();
    });

    it('that is held is changed by quality', async () => {
        login('user', true);
        wrap(<EditLotDialog lot={{ ...lot, status: 'quarantine' }} onClose={() => {}} />);
        await waitFor(() => expect((screen.getByLabelText(TOTAL) as HTMLInputElement).disabled).toBe(false));
    });
});

describe('a lot that moves while its page is open', () => {
    let now: Lot;
    beforeEach(async () => {
        login('user');
        now = { id: 4, code: 'L-4', item: 'ART', kind: 'raw', quantity: 5, uom: 'kg', supplier: '', status: 'available', notes: '' } as unknown as Lot;
        vi.spyOn(qualityApi, 'list').mockResolvedValue([]);
        vi.spyOn(mesApi, 'lotsPage').mockImplementation(async () => ({ rows: [{ ...now }], next: undefined }) as never);
        vi.spyOn(mesApi, 'lot').mockImplementation(async () => ({ lot: { ...now }, links: [] }));
        vi.spyOn(mesApi, 'trace').mockResolvedValue({ nodes: [], links: [] } as never);
        wrap(<TraceabilityPage />);
        fireEvent.click(await screen.findByRole('button', { name: /L-4/ }));
    });
    const saving = () => vi.spyOn(mesApi, 'saveLot').mockImplementation(async (l) => {
        if (l.seen_status && l.seen_status !== now.status) throw refusal(409, 'lot_moved');
        now = { ...now, ...l } as Lot;
        return now;
    });

    it('is read again after a refusal, and the change goes through the next time', async () => {
        const save = saving();
        now = { ...now, status: 'released', quantity: 25 };
        fireEvent.click(screen.getByRole('button', { name: 'Modifica' }));
        fireEvent.change(await screen.findByLabelText('Note'), { target: { value: 'umido' } });
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
        // What was not touched follows the lot, what was typed stays.
        await waitFor(() => expect((screen.getByLabelText(/Quantità ricevuta o prodotta/) as HTMLInputElement).value).toBe('25'));
        expect((screen.getByLabelText('Note') as HTMLInputElement).value).toBe('umido');
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
        expect(save.mock.calls[1][0]).toEqual({ id: 4, seen_status: 'released', notes: 'umido' });
        await waitFor(() => expect(screen.queryByLabelText('Note')).toBeNull());
    });

    it('held meanwhile, leaves out what only quality changes', async () => {
        const save = saving();
        now = { ...now, status: 'quarantine' };
        fireEvent.click(screen.getByRole('button', { name: 'Modifica' }));
        fireEvent.change(await screen.findByLabelText('Note'), { target: { value: 'umido' } });
        fireEvent.change(screen.getByLabelText(/Quantità ricevuta o prodotta/), { target: { value: '9' } });
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        await waitFor(() => expect((screen.getByLabelText(/Quantità ricevuta o prodotta/) as HTMLInputElement).disabled).toBe(true));
        expect((screen.getByLabelText(/Quantità ricevuta o prodotta/) as HTMLInputElement).value).toBe('5');
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
        expect(save.mock.calls[1][0]).toEqual({ id: 4, seen_status: 'quarantine', notes: 'umido' });
    });

    it('shows its new state after quality moved it', async () => {
        saving();
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        // Found with the scanner: not among the lots listed.
        vi.mocked(mesApi.lotsPage).mockImplementation(async () => ({ rows: [], next: undefined }) as never);
        fireEvent.click(await screen.findByRole('button', { name: 'Metti in quarantena' }));
        expect(await screen.findByText('Lo rilascia la qualità.')).toBeTruthy();
    });

    it('is read again when its label is scanned again', async () => {
        await screen.findByRole('button', { name: 'Metti in quarantena' });
        now = { ...now, status: 'quarantine' };
        vi.spyOn(gs1Api, 'parse').mockImplementation(async () => ({ elements: [], hri: '(10)L-4', lot: { ...now } }) as never);
        const box = screen.getByLabelText('Scansiona un codice GS1');
        fireEvent.change(box, { target: { value: '(10)L-4' } });
        fireEvent.keyDown(box, { key: 'Enter' });
        expect(await screen.findByText('Lo rilascia la qualità.')).toBeTruthy();
    });

    it('shows the dates given on its label, and the next change does not undo them', async () => {
        const save = saving();
        // Its article has no GTIN: the label says no more than the page.
        vi.spyOn(gs1Api, 'lotLabel').mockRejectedValue({ isAxiosError: true, response: { status: 422, data: { error: 'no GTIN' } } });
        const give = async (field: string, value: string) => {
            fireEvent.click(screen.getByRole('button', { name: 'Etichetta GS1' }));
            fireEvent.change(await screen.findByLabelText(field), { target: { value } });
            fireEvent.click(screen.getByRole('button', { name: 'Salva date' }));
        };
        await give('Data di scadenza', '2027-01-31');
        expect(await screen.findByText(/^31 gen 2027$/)).toBeTruthy();
        fireEvent.click(screen.getAllByRole('button', { name: 'Chiudi' })[0]);
        await give('Data di produzione', '2026-12-01');
        await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
        expect(save.mock.calls[1][0]).toEqual({ id: 4, production_date: '2026-12-01' });
    });

    it('is the one put in quarantine, even if another one is open when the network is back', async () => {
        const save = saving();
        vi.spyOn(confirm, 'confirmAction').mockResolvedValue(true);
        vi.mocked(mesApi.lotsPage).mockImplementation(async () => ({ rows: [{ ...now, id: 5, code: 'L-5' }], next: undefined }) as never);
        fireEvent.change(screen.getByPlaceholderText(i18n.t('mes.trace.search')), { target: { value: 'L-5' } });
        const other = await screen.findByRole('button', { name: /L-5/ });
        onlineManager.setOnline(false);
        try {
            fireEvent.click(screen.getByRole('button', { name: 'Metti in quarantena' }));
            await waitFor(() => expect((screen.getByRole('button', { name: 'Metti in quarantena' }) as HTMLButtonElement).disabled).toBe(true));
            fireEvent.click(other);
            await screen.findByRole('heading', { name: 'L-5' });
        } finally {
            onlineManager.setOnline(true);
        }
        await waitFor(() => expect(save).toHaveBeenCalled());
        expect(save.mock.calls[0][0]).toEqual({ id: 4, status: 'quarantine', seen_status: 'available' });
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

    const lost = { isAxiosError: true, code: 'ERR_NETWORK' };
    const summary = (id: number, status = 'running') => ({
        order: { id, code: `OP-${id}`, item: 'ART', item_description: '', uom: 'pz', status, source: 'manual', quantity: 100, good_qty: 0, scrap_qty: 0, progress: 0, operations: 0, notes: '' },
        oee: { availability: 0, performance: 0, quality: 0, oee: 0 }, active_seconds: 0, downtime: [], events: [], process_values: [],
    }) as unknown as OrderSummary;
    const app = (at: string) => {
        const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
        render(
            <MemoryRouter initialEntries={[at]}>
                <QueryClientProvider client={qc}>
                    <Link to="/production-orders/7">sette</Link>
                    <Link to="/production-orders/8">otto</Link>
                    <Link to="/operator-panel">pannello</Link>
                    <Link to="/altro">altro</Link>
                    <Routes>
                        <Route path="/production-orders/:id" element={<ProductionOrdersPage />} />
                        <Route path="/operator-panel" element={<OperatorPanelPage />} />
                        <Route path="*" element={<p>altra pagina</p>} />
                    </Routes>
                </QueryClientProvider>
            </MemoryRouter>,
        );
    };
    const button = (name: string | RegExp) => screen.getByRole('button', { name }) as HTMLButtonElement;

    it('stays with its order when another one is opened, and is found there coming back', async () => {
        login('user');
        vi.spyOn(mesApi, 'order').mockImplementation(async (id: number) => summary(id));
        let answer = false;
        const send = vi.spyOn(mesApi, 'quantity').mockImplementation(async () => { if (!answer) throw lost; return {} as ProductionOrder; });
        app('/production-orders/7');
        await screen.findAllByText(/OP-7/);
        fireEvent.change(screen.getAllByRole('spinbutton')[0], { target: { value: '10' } });
        fireEvent.click(button('Registra'));
        expect((await screen.findByRole('status')).textContent).toContain('non ha ancora risposto');
        // The order is not paused, completed or closed before its pieces are in.
        for (const name of ['Pausa', 'Completa']) expect(button(name).disabled).toBe(true);
        fireEvent.click(screen.getByText('otto'));
        await screen.findAllByText(/OP-8/);
        expect((screen.getAllByRole('spinbutton')[0] as HTMLInputElement).value).toBe('');
        expect(screen.queryByText(/non ha ancora risposto/)).toBeNull();
        expect(button('Completa').disabled).toBe(false);
        fireEvent.click(screen.getByText('sette'));
        await screen.findAllByText(/OP-7/);
        expect(screen.getByText(/non ha ancora risposto/)).toBeTruthy();
        fireEvent.change(screen.getAllByRole('spinbutton')[0], { target: { value: '10' } });
        expect(button('Registra').disabled).toBe(true);
        expect(button('Completa').disabled).toBe(true);
        answer = true;
        await waitFor(() => expect(screen.queryByText(/non ha ancora risposto/)).toBeNull(), { timeout: 5000 });
        expect(button('Completa').disabled).toBe(false);
        expect(new Set(send.mock.calls.map((c) => `${c[0]} ${c[1].good} ${c[1].client_id}`)).size).toBe(1);
    }, 10_000);

    it('is found on the operator panel coming back to it', async () => {
        login('user');
        localStorage.setItem('openedge.operator-panel.machine', '1');
        vi.spyOn(modulesApi, 'forOrg').mockResolvedValue([{ key: 'production_orders', enabled: true }] as never);
        vi.spyOn(mesOperationsApi, 'onMachine').mockResolvedValue({ operation: null, order: null, ready: [] } as unknown as MachineOperations);
        vi.spyOn(mesApi, 'current').mockImplementation(async () => summary(7));
        vi.spyOn(mesApi, 'machines').mockResolvedValue([]);
        const send = vi.spyOn(mesApi, 'quantity').mockRejectedValue(lost);
        app('/operator-panel');
        fireEvent.click(await screen.findByRole('button', { name: /\+10 buoni/ }));
        expect(await screen.findByText(/non ha ancora risposto/)).toBeTruthy();
        fireEvent.click(screen.getByText('altro'));
        await screen.findByText('altra pagina');
        fireEvent.click(screen.getByText('pannello'));
        const plus = await screen.findByRole('button', { name: /\+10 buoni/ }) as HTMLButtonElement;
        expect(screen.getByText(/non ha ancora risposto/)).toBeTruthy();
        expect(plus.disabled).toBe(true);
        expect(new Set(send.mock.calls.map((c) => c[1].client_id)).size).toBe(1);
        localStorage.removeItem('openedge.operator-panel.machine');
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

describe('a lot named by the address', () => {
    const lot = { id: 9, code: 'L-9', item: 'ART', kind: 'raw', quantity: 5, uom: 'kg', supplier: '', status: 'available', notes: '' } as unknown as Lot;
    beforeEach(() => {
        login('user');
        vi.spyOn(qualityApi, 'list').mockResolvedValue([]);
        vi.spyOn(mesApi, 'lotsPage').mockResolvedValue({ rows: [], next: undefined } as never);
        vi.spyOn(mesApi, 'trace').mockResolvedValue({ nodes: [], links: [] } as never);
    });

    it('is open, even if the list does not have it', async () => {
        const read = vi.spyOn(mesApi, 'lot').mockResolvedValue({ lot, links: [] });
        wrap(<TraceabilityPage />, '/traceability?lot=9');
        expect(await screen.findByRole('heading', { name: 'L-9' })).toBeTruthy();
        expect(read).toHaveBeenCalledWith(9);
    });

    it('that is not there says so', async () => {
        vi.spyOn(mesApi, 'lot').mockRejectedValue(refusal(404, 'not_found'));
        wrap(<TraceabilityPage />, '/traceability?lot=9');
        expect((await screen.findByRole('alert')).textContent).toContain('Il lotto non è stato caricato');
    });
});
