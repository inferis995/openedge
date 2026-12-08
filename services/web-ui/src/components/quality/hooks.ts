import { useQuery } from '@tanstack/react-query';
import { qualityApi } from '@/api/qualityNc';
import { useNavigationStore } from '@/stores/useNavigationStore';

/** Who the caller is to the quality module: a manager or not. */
export function useQualityRole() {
    const { selectedOrgId } = useNavigationStore();
    const { data } = useQuery({ queryKey: ['qnc-me', selectedOrgId], queryFn: qualityApi.me, enabled: !!selectedOrgId, staleTime: 60_000 });
    return { manager: !!data?.manager, admin: !!data?.admin, userId: data?.user_id ?? 0, loaded: !!data };
}

/** The organization's users, for an owner picker. */
export function usePeople() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['qnc-people', selectedOrgId], queryFn: qualityApi.people, enabled: !!selectedOrgId, staleTime: 5 * 60_000 }).data ?? [];
}
