import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { organizationsApi } from '@/api/organizations';
import { Trend } from '@/components/icons';
import { TrendWorkspace } from '@/components/trend/TrendWorkspace';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** Curves of any tags over any period, and what the server says about them (docs/modules/HISTORIAN.md). */
export default function TrendPage() {
    const { t } = useTranslation();
    const orgId = useNavigationStore(s => s.selectedOrgId);
    const userId = useAuthStore(s => s.user?.id);
    const { data } = useQuery({ queryKey: ['organizations'], queryFn: organizationsApi.getAll, staleTime: 5 * 60_000 });
    if (!orgId) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('trendPage.title')} />
                <EmptyState icon={Trend} title={t('trendPage.no_org')} description={t('trendPage.no_org_text')} />
            </div>
        );
    }
    // Another organization is another page: nothing of the one before can be on it.
    return <TrendWorkspace key={`${orgId}.${userId}`} orgId={orgId} userId={userId} orgZone={data?.find(o => o.id === orgId)?.timezone || undefined} />;
}
