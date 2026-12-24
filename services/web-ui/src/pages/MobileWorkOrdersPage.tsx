import { Link, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, ChevronRight, Wrench } from '@/components/icons';
import { cmmsApi } from '@/api/buildings';
import { PriorityBadge, StatusBadge } from '@/components/buildings/common';
import WorkOrderDetail from '@/components/buildings/WorkOrderDetail';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The technician's phone (the PWA): the work orders assigned to me, then
// one at a time with big buttons — start, tick the checklist, add hours,
// take photos, complete with notes.

export default function MobileWorkOrdersPage() {
    const { t } = useTranslation();
    const { id } = useParams();
    const { selectedOrgId } = useNavigationStore();
    const health = useQueryHealth(['cmms-wo']);
    const listHealth = useQueryHealth(['cmms-wos']);
    const mine = useQuery({
        queryKey: ['cmms-wos', 'mine', selectedOrgId],
        queryFn: () => cmmsApi.workOrders({ mine: true, status: 'open,assigned,in_progress,on_hold' }),
        enabled: !!selectedOrgId && !id,
        refetchInterval: 30_000,
    });
    if (id) {
        return (
            <div className="mx-auto max-w-lg space-y-3">
                <PageHeader title={t('bld.cmms.work_order')} icon={Wrench}
                    breadcrumbs={[{ label: t('bld.cmms.my_work_orders'), to: '/m/work-orders' }, { label: `#${id}` }]} />
                <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate || undefined} />
                <WorkOrderDetail id={Number(id)} compact />
            </div>
        );
    }
    const list = mine.data ?? [];
    return (
        <div className="mx-auto max-w-lg space-y-3">
            <PageHeader title={t('bld.cmms.my_work_orders')} icon={Wrench} description={t('vx.mwo.help')} />
            <ConnectionBanner errors={listHealth.errors} lastUpdate={listHealth.lastUpdate || undefined} />
            {mine.isLoading ? <PageSkeleton variant="cards" rows={3} /> : mine.error && !mine.data ? <ErrorState error={mine.error} onRetry={() => void mine.refetch()} /> : list.length === 0 ? (
                <EmptyState icon={CheckCircle2} title={t('bld.cmms.nothing_assigned')} description={t('vx.mwo.nothing_hint')} className="rounded-lg border" />
            ) : list.map(w => (
                <Link key={w.id} to={`/m/work-orders/${w.id}`}
                    className={`flex min-h-16 items-center gap-3 rounded-lg border-2 bg-card p-3 active:bg-muted ${w.priority === 'urgent' ? 'border-status-critical/60' : 'border-border'}`}>
                    <div className="min-w-0 flex-1">
                        <div className="truncate font-medium">{w.title}</div>
                        <div className="truncate text-xs text-muted-foreground">{w.number}{w.asset && ` · ${w.asset}`}</div>
                        <div className="mt-1 flex flex-wrap gap-1"><PriorityBadge priority={w.priority} /><StatusBadge status={w.status} /></div>
                    </div>
                    <ChevronRight className="size-5 shrink-0 text-muted-foreground" aria-hidden />
                </Link>
            ))}
        </div>
    );
}
