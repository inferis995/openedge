import { useQuery } from '@tanstack/react-query';
import { qualityApi } from '@/api/qualityNc';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useAuthStore } from '@/stores/useAuthStore';

/** Whether the user answers for quality: its managers and the administrators (what the server checks). */
export function useIsQuality(): boolean {
    const { user } = useAuthStore();
    const mods = useOrgModules(user?.org_id);
    const admin = user?.role === 'admin';
    const { data } = useQuery({
        queryKey: ['qnc-me'],
        queryFn: qualityApi.me,
        enabled: !!user && !admin && (!mods || mods.has('quality_nc')),
        staleTime: 60_000,
        retry: false,
    });
    return admin || !!data?.manager;
}
