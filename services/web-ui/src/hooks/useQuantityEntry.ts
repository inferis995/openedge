// Pieces entered by hand on an order, sent until the server answers. The
// entry outlives the page that sent it: whoever shows its order meanwhile
// (opened again, or on the operator panel) sees it waiting.
import { useMutation, useMutationState } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesApi } from '@/api/mes';
import { mesOperationsApi } from '@/api/mesOperations';
import { showApiError } from '@/lib/api-error-handler';
import { quantityEntry, untilAnswered, type EntryDetails, type QuantityEntry } from '@/lib/quantityEntry';

interface Sent { order: number; op?: number; entry: QuantityEntry }

/** An entry on its way: how often it was sent in vain, and whether it waits for the network. */
export interface WaitingEntry { failureCount: number; isPaused: boolean }

const keyOf = (order?: number) => ['mes-quantity', order ?? 0];

/** The entry sent on an order that has no answer yet, from whichever page. */
export function useWaitingEntry(order?: number): WaitingEntry | undefined {
    return useMutationState({
        filters: { mutationKey: keyOf(order), status: 'pending' },
        select: ({ state }): WaitingEntry => ({ failureCount: state.failureCount, isPaused: state.isPaused }),
    })[0];
}

/** Records pieces on an order, or on one of its operations. busy: wait before entering more, or changing the order's state. */
export function useQuantityEntry(order: number | undefined, onRecorded: () => void) {
    const { t } = useTranslation();
    const waiting = useWaitingEntry(order);
    const send = useMutation({
        ...untilAnswered,
        mutationKey: keyOf(order),
        mutationFn: ({ order: id, op, entry }: Sent): Promise<unknown> => (op ? mesOperationsApi.quantity(id, op, entry) : mesApi.quantity(id, entry)),
        onSuccess: onRecorded,
        onError: (e) => showApiError(e, t('mes.orders.quantity_failed')),
    });
    return {
        waiting,
        busy: send.isPending || waiting !== undefined,
        enter: (good: number, scrap: number, reason?: string, op?: number, details?: EntryDetails) => {
            if (order) send.mutate({ order, op, entry: quantityEntry(good, scrap, reason, details) });
        },
    };
}
