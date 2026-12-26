import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { qualityApi } from '@/api/qualityNc';
import { mesOperationsApi } from '@/api/mesOperations';
import { mesApi } from '@/api/mes';
import { Button } from '@/components/ui/button';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { NcForm } from './NcForm';
import { NcStatusBadge } from './common';

/** The operator panel's quality card: report an NC on this machine (its
 * order and operation filled in) and see the ones still open on it. */
export default function PanelNcCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const online = useOnlineStatus();
    const [open, setOpen] = useState(false);
    const ncs = useQuery({ queryKey: ['qnc-list', 'machine', asset], queryFn: () => qualityApi.list({ asset_id: asset, status: 'open,investigating,disposition,approved' }), refetchInterval: 60_000 });
    const ops = useQuery({ queryKey: ['mes-panel', 'ops', asset], queryFn: () => mesOperationsApi.onMachine(asset) });
    const order = useQuery({ queryKey: ['mes-panel', 'order', asset], queryFn: () => mesApi.current(asset) });
    const list = ncs.data ?? [];
    return (
        <section className="space-y-4 rounded-lg border bg-card p-4" aria-labelledby="panel-nc">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <h2 id="panel-nc" className="text-lg font-semibold">{t('qnc.panel.title', { count: list.length })}</h2>
                <Button variant="outline" className="h-14 px-6 text-lg max-sm:w-full" disabled={!online} onClick={() => setOpen(true)}>{t('qnc.panel.report')}</Button>
            </div>
            {list.length > 0 && (
                <ul className="divide-y border-y">
                    {list.slice(0, 5).map((n) => (
                        <li key={n.id} className="flex min-h-12 flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2">
                            <Link className="min-w-0 flex-1 basis-48 font-medium underline-offset-2 hover:underline" to={`/quality/nc?nc=${n.id}`}>{n.title}<span className="block text-sm font-normal text-muted-foreground">{n.number}</span></Link>
                            <NcStatusBadge status={n.status} />
                        </li>
                    ))}
                </ul>
            )}
            {open && <NcForm compact defaults={{ asset_id: asset, order_id: ops.data?.operation?.order_id ?? order.data?.order.id, operation_id: ops.data?.operation?.id }} onClose={() => setOpen(false)} />}
        </section>
    );
}
