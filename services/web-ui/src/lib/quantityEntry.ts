// Pieces entered by hand, recorded once: the entry carries an id made when
// the person asked, and an answer that was lost is asked again with it.
import { newClientId } from '@/lib/assessmentQueue';
import { isNetworkError } from '@/lib/connection';

export interface QuantityEntry {
    good: number;
    scrap: number;
    reason?: string;
    client_id: string;
}

export function quantityEntry(good: number, scrap: number, reason = ''): QuantityEntry {
    return { good, scrap, reason, client_id: newClientId() };
}

/** The options of the mutation that sends one: only a lost answer is retried, never a refusal. */
export const untilAnswered = {
    retry: (failures: number, error: unknown) => failures < 3 && isNetworkError(error),
    retryDelay: (attempt: number) => 500 * 2 ** attempt,
};
