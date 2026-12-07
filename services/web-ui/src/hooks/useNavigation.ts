import { useQuery } from '@tanstack/react-query';
import { alarmsApi } from '@/api/alarms';
import { navSections, settingsSections, type NavAccess } from '@/components/layout/navigation';
import { usePageGate } from '@/hooks/useOrgModules';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * The menus as this user sees them: role and the organization's modules
 * applied. The sidebar, the header, the settings area and the command palette
 * all read the same answer.
 */
export function useNavigation() {
    const { user, isAdmin, isGlobalAdmin, isOrgScoped } = useAuthStore();
    const pageGate = usePageGate(user?.org_id);
    const access: NavAccess = {
        isAdmin: isAdmin(),
        isGlobalAdmin: isGlobalAdmin(),
        isOrgScoped: isOrgScoped(),
    };
    return {
        access,
        pageGate,
        nav: navSections(access, pageGate),
        settings: settingsSections(access, pageGate),
    };
}

/**
 * Unacknowledged alarms (active, not yet confirmed), for the badges of the
 * sidebar, the header bell and the phone's bottom bar. One query shared by
 * all three; the alarm console polls the same list.
 */
export function useUnackedAlarmCount(): number | undefined {
    const token = useAuthStore((s) => s.token);
    const { data } = useQuery({
        queryKey: ['alarms-active-count'],
        queryFn: alarmsApi.getActiveAlarms,
        enabled: !!token,
        refetchInterval: 30_000,
        select: (list) => list.filter((a) => a.status === 'ACTIVE').length,
    });
    return data;
}
