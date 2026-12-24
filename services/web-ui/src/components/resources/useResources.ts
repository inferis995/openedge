import { useQuery, useQueryClient } from '@tanstack/react-query';

import { resourcesApi, type Booking } from '@/api/resources';
import { useNavigationStore } from '@/stores/useNavigationStore';

// What the pages of Risorse e prenotazioni read. Every key starts with
// "resources": a change reads again all that is on screen.

/** The resources with their state now. */
export function useResources(refetchInterval: number | false = false) {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['resources', selectedOrgId, 'list'], queryFn: resourcesApi.list, enabled: !!selectedOrgId, refetchInterval });
}

/** The commands of the last 24 hours, oldest first. */
export function useActions(refetchInterval: number | false = false) {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['resources', selectedOrgId, 'actions'], queryFn: resourcesApi.actions, enabled: !!selectedOrgId, refetchInterval });
}

/** The bookings around now, by id: what the windows are for. */
export function useBookingsNow(refetchInterval: number | false = false) {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({
        queryKey: ['resources', selectedOrgId, 'bookings', 'now'], queryFn: () => resourcesApi.bookings(), enabled: !!selectedOrgId, refetchInterval,
        select: byId,
    });
}
const byId = (list: Booking[]) => new Map(list.map((b) => [b.id, b]));

export function useServices() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['resources', selectedOrgId, 'services'], queryFn: resourcesApi.services, enabled: !!selectedOrgId });
}

export function useResourceSettings() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['resources', selectedOrgId, 'settings'], queryFn: resourcesApi.settings, enabled: !!selectedOrgId });
}

/** Reads again what the pages show, after a change. */
export function useReread() {
    const qc = useQueryClient();
    return () => void qc.invalidateQueries({ queryKey: ['resources'] });
}
