// The operator panel's "next in the plan": what the published plan has on
// this machine from now on (module scheduling).
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { schedulingApi } from '@/api/scheduling';
import { StatusBadge } from '@/components/ui/status-badge';
import { fmtNum } from '@/lib/mesFormat';

export function MachineQueueCard({ asset }: { asset: number }) {
    const { t, i18n } = useTranslation();
    const q = useQuery({ queryKey: ['sched-queue', asset], queryFn: () => schedulingApi.queue(asset), refetchInterval: 60_000, retry: false });
    const list = (q.data ?? []).slice(0, 6);
    if (q.isError || list.length === 0) return null;
    const fmt = (iso: string) => new Date(iso).toLocaleString(i18n.language || 'it', { weekday: 'short', hour: '2-digit', minute: '2-digit' });
    // "Late" as of the last reading.
    const now = q.dataUpdatedAt;
    return (
        <section className="overflow-hidden rounded-lg border bg-card" aria-labelledby="queue-title">
            <h2 id="queue-title" className="px-4 py-3 text-lg font-semibold">{t('sched.queue.title')}</h2>
            <ol className="divide-y border-t">
                {list.map((x) => {
                    const late = x.status !== 'running' && Date.parse(x.start) < now - 15 * 60_000;
                    return (
                        <li key={x.key} className="px-4 py-3">
                            <div className="flex items-start justify-between gap-3">
                                <div className="min-w-0 truncate text-base font-medium">{x.order_code}</div>
                                {x.status === 'running' ? <StatusBadge tone="good">{t('sched.op_status.running')}</StatusBadge>
                                    : late ? <StatusBadge tone="warning">{t('sched.queue.behind')}</StatusBadge>
                                        : <StatusBadge tone="neutral">{t(`sched.op_status.${x.status}`, t(`mes.status.${x.status}`))}</StatusBadge>}
                            </div>
                            <div className="flex flex-wrap justify-between gap-x-3 text-sm text-muted-foreground">
                                <span>{x.name}, {fmtNum(x.good)} {t('vx.panel.of', { total: fmtNum(x.quantity) })}</span>
                                <span>{fmt(x.start)} – {fmt(x.end)}</span>
                            </div>
                        </li>
                    );
                })}
            </ol>
        </section>
    );
}
