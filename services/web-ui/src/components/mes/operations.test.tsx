import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@/i18n';
import i18n from '@/i18n';
import { OrderOperations } from './OrderOperations';
import { CurrentOperationCard } from './CurrentOperationCard';
import { mesOperationsApi, operationActions, type Operation, type OperationSummary, type RoutedOrder } from '@/api/mesOperations';

const op = (id: number, seq: number, name: string, status: Operation['status'], last = false): OperationSummary => ({
    id, order_id: 7, order_code: 'OP-7', position: id, seq, stage: id, name, asset_name: 'Pressa 1', setup_s: 600, run_s: 2.5,
    quantity: 10, status, good_qty: status === 'completed' ? 10 : 0, scrap_qty: 0, progress: 0, last, active_seconds: 0,
    oee: { availability: 100 }, downtime: [],
});

const order = { id: 7, code: 'OP-7', status: 'running', operations: 3 } as RoutedOrder;

const wrap = (node: React.ReactNode) => render(<QueryClientProvider client={new QueryClient()}>{node}</QueryClientProvider>);

describe('routing', () => {
    it('offers the actions each state allows', () => {
        expect(operationActions('pending')).toEqual([]);
        expect(operationActions('ready')).toEqual(['start']);
        expect(operationActions('running')).toEqual(['pause', 'complete']);
        expect(operationActions('paused')).toEqual(['resume', 'complete']);
        expect(operationActions('completed')).toEqual([]);
    });

    it('lists the operations and completes one after a confirmation', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(mesOperationsApi, 'list').mockResolvedValue([op(1, 10, 'Taglio', 'completed'), op(2, 20, 'Piega', 'running'),
            op(3, 30, 'Collaudo', 'pending', true)]);
        const action = vi.spyOn(mesOperationsApi, 'action').mockResolvedValue(op(2, 20, 'Piega', 'completed'));
        wrap(<OrderOperations order={order} />);
        await screen.findByText('Piega');
        expect(screen.getByText('3 operations')).toBeTruthy();
        expect(screen.getByText('0010')).toBeTruthy();
        expect(screen.getByText('Running')).toBeTruthy();
        expect(screen.getByText('Pending')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Complete' }));
        expect(await screen.findByText('Complete Piega?')).toBeTruthy();
        expect(action).not.toHaveBeenCalled();
        const buttons = screen.getAllByRole('button', { name: 'Complete' });
        fireEvent.click(buttons[buttons.length - 1]);
        await waitFor(() => expect(action).toHaveBeenCalledWith(7, 2, 'complete', undefined));
    });

    it('shows nothing for an order without a routing', () => {
        const list = vi.spyOn(mesOperationsApi, 'list');
        const { container } = wrap(<OrderOperations order={{ ...order, operations: 0 }} />);
        expect(container.textContent).toBe('');
        expect(list).not.toHaveBeenCalled();
    });

    it('waits while offline: the panel cannot start an operation', async () => {
        await i18n.changeLanguage('en');
        const online = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
        vi.spyOn(mesOperationsApi, 'onMachine').mockResolvedValue({ operation: null, order: null, ready: [op(3, 30, 'Collaudo', 'ready', true)] });
        wrap(<CurrentOperationCard asset={1} />);
        await screen.findByText('1 operation ready to start here');
        expect(screen.getByText('Collaudo').closest('button')?.disabled).toBe(true);
        online.mockRestore();
    });

    it('starts a ready operation from the operator panel', async () => {
        await i18n.changeLanguage('en');
        vi.spyOn(mesOperationsApi, 'onMachine').mockResolvedValue({ operation: null, order: null, ready: [op(3, 30, 'Collaudo', 'ready', true)] });
        const action = vi.spyOn(mesOperationsApi, 'action').mockResolvedValue(op(3, 30, 'Collaudo', 'running', true));
        wrap(<CurrentOperationCard asset={1} />);
        await screen.findByText('1 operation ready to start here');
        fireEvent.click(screen.getByText('Collaudo'));
        await waitFor(() => expect(action).toHaveBeenCalledWith(7, 3, 'start', undefined));
    });
});
