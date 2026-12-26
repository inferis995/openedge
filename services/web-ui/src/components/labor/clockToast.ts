import axios from 'axios';
import type { TFunction } from 'i18next';
import { toast } from 'sonner';
import { showApiError } from '@/lib/api-error-handler';
import type { ClockResult } from '@/api/labor';

/** What a clocking did, said once: started on what, stopped how many, the
 * shift's end when it is near. */
export function clockToast(t: TFunction, r: ClockResult) {
    const started = r.started.map((e) => e.operation_name || e.order_code || e.work_order || e.activity_name).join(', ');
    if (r.started.length) toast.success(t('lab.clocked_in', { who: r.operator.name, what: started }));
    else if (r.stopped.length) toast.success(t('lab.clocked_out', { who: r.operator.name, count: r.stopped.length }));
    if (r.warning?.startsWith('shift_end:')) {
        toast.warning(t('lab.shift_ends_at', { time: new Date(r.warning.slice(10)).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) }));
    }
}

/** A code that belongs to nothing is the common case, not a fault of the server. */
export function scanFailed(t: TFunction, e: unknown) {
    if (axios.isAxiosError(e) && e.response?.status === 404) toast.error(t('lab.scan_failed'), { description: t('lab.scan_unknown') });
    else showApiError(e, t('lab.scan_failed'));
}
