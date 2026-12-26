import { useTranslation } from 'react-i18next';

import { runNote } from '@/lib/automation';
import { driverLabel } from '@/lib/gatewayDrivers';
import { fmtWhen } from '@/lib/mesFormat';

/** A note or an error of the engine in the reader's words, as it is when it is not a known one. */
export function useNote() {
    const { t } = useTranslation();
    return (text?: string) => {
        const n = runNote(text);
        if (n === null || typeof n === 'string') return n ?? '';
        const { until, reason, driver, ...rest } = n.params;
        const key = n.key === 'detail_forced' && reason ? 'detail_forced_why' : n.key;
        return t(`auto.${key}`, { ...rest, count: rest.n === undefined ? undefined : Number(rest.n), reason, driver: driver && driverLabel(driver), until: until && fmtWhen(until) });
    };
}
