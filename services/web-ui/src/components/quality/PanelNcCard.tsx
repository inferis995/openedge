import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ClipboardX } from '@/components/icons';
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
        <section className="space-y-3 rounded-lg border-2 bg-card p-4" aria-labelledby="panel-nc">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <h2 id="panel-nc" className="flex items-center gap-2 text-lg font-semibold"><ClipboardX className="size-5" aria-hidden />{t('qnc.panel.title', { count: list.length })}</h2>
                <Button size="lg" variant="outline" className="h-14 border-status-warning/60 text-lg" disabled={!online} onClick={() => setOpen(true)}>{t('qnc.panel.report')}</Button>
            </div>
            {list.length > 0 && (
                <ul className="space-y-1">
                    {list.slice(0, 5).map((n) => (
                        <li key={n.id} className="flex items-center justify-between gap-2 text-sm">
                            <Link className="min-w-0 truncate underline" to={`/quality/nc?nc=${n.id}`}>{n.number} · {n.title}</Link><NcStatusBadge status={n.status} />
                        </li>
                    ))}
                </ul>
            )}
            {open && <NcForm compact defaults={{ asset_id: asset, order_id: ops.data?.operation?.order_id ?? order.data?.order.id, operation_id: ops.data?.operation?.id }} onClose={() => setOpen(false)} />}
        </section>
    );
}
