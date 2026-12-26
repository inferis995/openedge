// Pieces entered by hand, recorded once: the entry carries an id made when
// the person asked, and an answer that was lost is asked again with it.
import { newClientId } from '@/lib/assessmentQueue';
import { isNetworkError } from '@/lib/connection';

/** What else is said of the pieces: of the good ones how many worked again, why the scrap was scrapped. */
export interface EntryDetails { rework?: number; defect_id?: number }

export interface QuantityEntry extends EntryDetails {
    good: number;
    scrap: number;
    reason?: string;
    client_id: string;
}

export function quantityEntry(good: number, scrap: number, reason = '', details: EntryDetails = {}): QuantityEntry {
    return { ...details, good, scrap, reason, client_id: newClientId() };
}

/** No answer about the entry: nobody replied, or the proxy did because the server is not there. */
function isUnanswered(error: unknown): boolean {
    const status = (error as { response?: { status?: number } } | null)?.response?.status;
    return isNetworkError(error) || status === 502 || status === 503 || status === 504;
}

/**
 * The options of the mutation that sends one. It is asked again until there
 * is an answer, however long it takes: given up, the pieces may be recorded
 * or not, and who presses again counts them twice. A refusal is an answer.
 */
export const untilAnswered = {
    retry: (_failures: number, error: unknown) => isUnanswered(error),
    retryDelay: (attempt: number) => Math.min(500 * 2 ** attempt, 10_000),
};
