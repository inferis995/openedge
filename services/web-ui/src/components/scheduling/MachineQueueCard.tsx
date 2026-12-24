// The operator panel's "next in the plan": what the published plan has on
// this machine from now on (module scheduling).
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarClock } from '@/components/icons';

import { schedulingApi } from '@/api/scheduling';
import { StatusBadge } from '@/components/ui/status-badge';

export function MachineQueueCard({ asset }: { asset: number }) {
    const { t, i18n } = useTranslation();
    const q = useQuery({ queryKey: ['sched-queue', asset], queryFn: () => schedulingApi.queue(asset), refetchInterval: 60_000, retry: false });
    const list = (q.data ?? []).slice(0, 6);
    if (q.isError || list.length === 0) return null;
    const fmt = (iso: string) => new Date(iso).toLocaleString(i18n.language || 'it', { weekday: 'short', hour: '2-digit', minute: '2-digit' });
    // "Late" as of the last reading.
    const now = q.dataUpdatedAt;
    return (
        <section className="rounded-lg border bg-card p-4" aria-labelledby="queue-title">
            <h2 id="queue-title" className="mb-3 flex items-center gap-2 text-lg font-semibold"><CalendarClock className="size-5" />{t('sched.queue.title')}</h2>
            <ol className="divide-y">
                {list.map((x) => {
                    const late = x.status !== 'running' && Date.parse(x.start) < now - 15 * 60_000;
                    return (
                        <li key={x.key} className="flex items-center justify-between gap-3 py-2">
                            <div className="min-w-0">
                                <div className="truncate font-medium">{x.order_code} · {x.name}</div>
                                <div className="text-sm text-muted-foreground">{fmt(x.start)} – {fmt(x.end)} · {x.good}/{x.quantity}</div>
                            </div>
                            {x.status === 'running' ? <StatusBadge tone="good" pulse>{t('sched.op_status.running')}</StatusBadge>
                                : late ? <StatusBadge tone="warning">{t('sched.queue.behind')}</StatusBadge>
                                    : <StatusBadge tone="neutral">{t(`sched.op_status.${x.status}`, x.status)}</StatusBadge>}
                        </li>
                    );
                })}
            </ol>
        </section>
    );
}
