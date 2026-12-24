import { Link, useParams } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, ChevronRight } from '@/components/icons';
import { cmmsApi } from '@/api/buildings';
import WorkOrderPhone from '@/components/buildings/WorkOrderPhone';
import { WorkOrderRow } from '@/components/buildings/WorkOrderParts';
import { groupByDue } from '@/components/buildings/workOrderDue';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { ConnectionBanner } from '@/components/verticals/kit';
import { useQueryHealth } from '@/hooks/useQueryHealth';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { cn } from '@/lib/utils';

// The technician's phone (the PWA): the work orders assigned to me, the job
// in hand first and then by due date, one at a time when it is opened.

export default function MobileWorkOrdersPage() {
    const { id } = useParams();
    return id ? <OneOrder id={Number(id)} /> : <MyOrders />;
}

function OneOrder({ id }: { id: number }) {
    const health = useQueryHealth(['cmms-wo']);
    return (
        <div className="mx-auto max-w-lg space-y-5">
            <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate || undefined} />
            <WorkOrderPhone key={id} id={id} />
        </div>
    );
}

function MyOrders() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const health = useQueryHealth(['cmms-wos']);
    const mine = useQuery({
        queryKey: ['cmms-wos', 'mine', selectedOrgId],
        queryFn: () => cmmsApi.workOrders({ mine: true, status: 'open,assigned,in_progress,on_hold' }),
        enabled: !!selectedOrgId,
        refetchInterval: 30_000,
    });
    const groups = groupByDue(mine.data ?? []);
    return (
        <div className="mx-auto max-w-lg space-y-5">
            <PageHeader title={t('bld.cmms.my_work_orders')} description={t('vx.mwo.help')} />
            <ConnectionBanner errors={health.errors} lastUpdate={health.lastUpdate || undefined} />
            {mine.isLoading ? <PageSkeleton rows={4} />
                : mine.error && !mine.data ? <ErrorState title={t('vx.mwo.load_failed')} error={mine.error} onRetry={() => void mine.refetch()} />
                    : groups.length === 0 ? (
                        <EmptyState icon={CheckCircle2} title={t('bld.cmms.nothing_assigned')} description={t('vx.mwo.nothing_hint')} className="rounded-lg border bg-card" />
                    ) : groups.map((g) => (
                        <section key={g.key} aria-labelledby={`mwo-${g.key}`} className="space-y-2">
                            <h2 id={`mwo-${g.key}`} className={cn('text-base font-semibold', g.key === 'late' && 'text-status-critical')}>
                                {t(`vx.mwo.group.${g.key}`)} <span className="font-normal text-muted-foreground">{g.items.length}</span>
                            </h2>
                            <ul className="divide-y overflow-hidden rounded-lg border bg-card">
                                {g.items.map((w) => (
                                    <li key={w.id}>
                                        <Link to={`/m/work-orders/${w.id}`} className="block hover:bg-accent/60 focus-visible:-outline-offset-2 active:bg-accent">
                                            <WorkOrderRow w={w} plain={g.key === 'now'} end={<ChevronRight size={20} className="self-center text-muted-foreground" aria-hidden />} />
                                        </Link>
                                    </li>
                                ))}
                            </ul>
                        </section>
                    ))}
        </div>
    );
}
