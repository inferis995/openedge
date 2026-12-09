// The organization the assessment pages work in (docs/modules/ASSESSMENT.md): a
// global administrator the platform's selected organization; anybody else
// its own and those it is assigned to as assessor.
import { useQuery } from '@tanstack/react-query';
import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import { assessmentApi } from '@/api/assessment';
import { useOrganizations } from '@/hooks/useOrganizations';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

interface AsmOrgState { orgId: number | null; setOrgId: (id: number | null) => void }

/** The organization an assessor chose to work in (it may be assigned to several). */
export const useAsmOrgStore = create<AsmOrgState>()(persist((set) => ({ orgId: null, setOrgId: (orgId) => set({ orgId }) }), { name: 'assessment-org' }));

/**
 * The organization the assessment pages work in, and the ones the caller
 * may choose: a global administrator the platform's selected organization;
 * anybody else its own and those it is assigned to as assessor.
 */
export function useAssessmentOrg() {
    const user = useAuthStore((s) => s.user);
    const selected = useNavigationStore((s) => s.selectedOrgId);
    const setSelected = useNavigationStore((s) => s.setSelectedOrgId);
    const stored = useAsmOrgStore();
    const isGlobal = user?.role === 'admin' && !user?.org_id;
    const me = useQuery({ queryKey: ['asm-me-orgs', user?.id], queryFn: () => assessmentApi.me(null), enabled: !!user && !isGlobal, staleTime: 60_000 });
    const all = useOrganizations();
    const orgs = isGlobal
        ? (all.organizations ?? []).map((o) => ({ id: o.id, name: o.name }))
        : (me.data?.organizations ?? (user?.org_id ? [{ id: user.org_id, name: '' }] : []));
    let org: number | null;
    if (isGlobal) org = selected ?? null;
    else if (stored.orgId && orgs.some((o) => o.id === stored.orgId)) org = stored.orgId;
    else org = user?.org_id ?? orgs[0]?.id ?? null;
    const setOrg = (id: number) => (isGlobal ? setSelected(id) : stored.setOrgId(id));
    const access = useQuery({ queryKey: ['asm-me', org], queryFn: () => assessmentApi.me(org), enabled: !!org, staleTime: 30_000 });
    return { org, setOrg, orgs, isGlobal, writer: !!access.data?.writer || user?.role === 'admin', loading: me.isLoading };
}

