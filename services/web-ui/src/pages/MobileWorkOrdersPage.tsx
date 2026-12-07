import { Link, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight, Wrench } from 'lucide-react';
import { cmmsApi } from '@/api/buildings';
import { PriorityBadge, StatusBadge } from '@/components/buildings/common';
import WorkOrderDetail from '@/components/buildings/WorkOrderDetail';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The technician's phone (the PWA): the work orders assigned to me, then
// one at a time with big buttons — start, tick the checklist, add hours,
// take photos, complete with notes.

export default function MobileWorkOrdersPage() {
    const { t } = useTranslation();
    const { id } = useParams();
    const { selectedOrgId } = useNavigationStore();
    const mine = useQuery({
        queryKey: ['cmms-wos', 'mine', selectedOrgId],
        queryFn: () => cmmsApi.workOrders({ mine: true, status: 'open,assigned,in_progress,on_hold' }),
        enabled: !!selectedOrgId && !id,
        refetchInterval: 30_000,
    });
    if (id) {
        return (
            <div className="mx-auto max-w-lg p-3 space-y-3">
                <Link to="/m/work-orders" className="flex items-center text-sm text-muted-foreground"><ChevronLeft className="h-4 w-4" />{t('bld.cmms.my_work_orders')}</Link>
                <WorkOrderDetail id={Number(id)} compact />
            </div>
        );
    }
    return (
        <div className="mx-auto max-w-lg p-3 space-y-3">
            <h1 className="text-xl font-semibold flex items-center gap-2"><Wrench className="h-5 w-5" />{t('bld.cmms.my_work_orders')}</h1>
            {(mine.data ?? []).length === 0 && <p className="text-sm text-muted-foreground">{t('bld.cmms.nothing_assigned')}</p>}
            {(mine.data ?? []).map(w => (
                <Link key={w.id} to={`/m/work-orders/${w.id}`} className="flex items-center gap-3 rounded-lg border p-3 active:bg-muted">
                    <div className="flex-1 min-w-0">
                        <div className="font-medium truncate">{w.title}</div>
                        <div className="text-xs text-muted-foreground truncate">{w.number} · {w.asset}</div>
                        <div className="mt-1 flex gap-1"><PriorityBadge priority={w.priority} /><StatusBadge status={w.status} /></div>
                    </div>
                    <ChevronRight className="h-5 w-5 text-muted-foreground" />
                </Link>
            ))}
        </div>
    );
}
