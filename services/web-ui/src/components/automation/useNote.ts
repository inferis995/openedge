import { useTranslation } from 'react-i18next';

import { formatApiError, showApiError } from '@/lib/api-error-handler';
import { runNote } from '@/lib/automation';
import { driverLabel } from '@/lib/gatewayDrivers';
import { fmtWhen } from '@/lib/mesFormat';

/** A note or an error of the engine in the reader's words, as it is when it is not a known one. */
export function useNote() {
    const { t } = useTranslation();
    const say = (text?: string): string => {
        const n = runNote(text);
        if (n === null || typeof n === 'string') return n ?? '';
        const { until, reason, driver, why, ...rest } = n.params;
        const key = n.key === 'detail_forced' && reason ? 'detail_forced_why' : n.key;
        return t(`auto.${key}`, {
            ...rest, count: rest.n === undefined ? undefined : Number(rest.n), reason,
            driver: driver && driverLabel(driver), until: until && fmtWhen(until), why: why && say(why),
        });
    };
    return say;
}

/** The toast of a save that the server refused, with a refused tag said in the reader's words. */
export function useRefusal() {
    const note = useNote();
    return (e: unknown) => {
        const { message } = formatApiError(e);
        const said = note(message);
        showApiError(said && said !== message ? new Error(said) : e);
    };
}
