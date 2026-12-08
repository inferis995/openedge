import { useQuery } from '@tanstack/react-query';
import { alarmsApi } from '@/api/alarms';
import { navSections, settingsSections, type NavAccess } from '@/components/layout/navigation';
import { usePageGate } from '@/hooks/useOrgModules';
import { useAsmOrgStore } from '@/hooks/useAssessmentOrg';
import { useAuthStore } from '@/stores/useAuthStore';

/**
 * The menus as this user sees them: role and the organization's modules
 * applied. The sidebar, the header, the settings area and the command palette
 * all read the same answer.
 */
export function useNavigation() {
    const { user, isAdmin, isGlobalAdmin, isOrgScoped } = useAuthStore();
    const pageGate = usePageGate(user?.org_id);
    const asmOrg = useAsmOrgStore((s) => s.orgId);
    const access: NavAccess = {
        isAdmin: isAdmin(),
        isGlobalAdmin: isGlobalAdmin(),
        isOrgScoped: isOrgScoped(),
        assessmentOnly: isAssessmentOnly(user?.role, user?.org_id, asmOrg),
    };
    return {
        access,
        pageGate,
        nav: navSections(access, pageGate),
        settings: settingsSections(access, pageGate),
    };
}

/**
 * Whether the menu holds the assessment pages only: an assessor with no
 * organization of its own, or working in another one it is assigned to
 * (the assessment pages' organization picker), where the core pages answer
 * 403. In its own organization an assessor is an ordinary user.
 */
export function isAssessmentOnly(role: string | undefined, homeOrg: number | null | undefined, workingOrg: number | null): boolean {
    if (role !== 'assessor') return false;
    return !homeOrg || (workingOrg != null && workingOrg !== homeOrg);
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
