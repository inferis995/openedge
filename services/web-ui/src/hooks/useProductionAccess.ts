import { useQuery } from '@tanstack/react-query';
import api from '@/api/client';
import { useAuthStore } from '@/stores/useAuthStore';

interface Scope { all: boolean; areas: number[] }
export interface ProductionAccess { manager: Scope; planner: Scope; read_only: Scope }

const any = (s?: Scope) => !!s && (s.all || s.areas.length > 0);

/** What a user may do on orders and stops somewhere in the plant: whether on this machine too, the server says. */
export function rightsOf(a: ProductionAccess | undefined, admin: boolean) {
    const manage = admin || any(a?.manager);
    return {
        /** Closes orders, takes operations back, corrects stops. */
        manage,
        /** The catalogs, which are the whole organization's. */
        manageAll: admin || !!a?.manager.all,
        /** Creates, changes, cancels orders. */
        plan: manage || any(a?.planner),
        /** Starts, pauses, enters pieces, justifies. */
        operate: manage || !a?.read_only.all,
    };
}

export function useProductionAccess(of: 'production-orders' | 'downtime' = 'production-orders') {
    const { user, isAdmin } = useAuthStore();
    const admin = isAdmin();
    const { data } = useQuery({
        queryKey: ['production-access', of, user?.id],
        queryFn: async (): Promise<ProductionAccess> => (await api.get(`/${of}/access`)).data,
        enabled: !admin, staleTime: 5 * 60_000,
    });
    return rightsOf(data, admin);
}
