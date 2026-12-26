import type { TFunction } from 'i18next';
import { historyErrorCode, type HistoryErrorCode } from '@/api/history';

/** The refusals said in the words of the page: the server's own are in English, and for who writes programs. */
const SAID = ['read_failed', 'too_much', 'too_many_intervals', 'tags_not_found', 'busy'] as const satisfies readonly HistoryErrorCode[];

/** The error to show for one of the history API: what happened and what to do, where the server said why. */
export function historyError(e: unknown, t: TFunction): unknown {
    const code = SAID.find((c) => c === historyErrorCode(e));
    return code ? new Error(t(`historyTools.error.${code}`)) : e;
}

/** Once more for a connection that dropped; what the server refused it would refuse again. */
export const retryHistory = (failures: number, e: unknown) => failures < 1 && !historyErrorCode(e);
