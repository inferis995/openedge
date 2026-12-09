// The organization the OT inventory pages work in and whether the caller
// writes there (docs/modules/OT_ASSETS.md): the assessment pages' organization (an
// assessor works in those it is assigned to), the writer right from the
// inventory's own /me.
import { useQuery } from '@tanstack/react-query';
import { otApi } from '@/api/otAssets';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';

export function useOtOrg() {
    const base = useAssessmentOrg();
    const me = useQuery({ queryKey: ['ota-me', base.org], queryFn: () => otApi.me(base.org as number), enabled: !!base.org, staleTime: 30_000 });
    return { ...base, writer: !!me.data?.writer, meLoading: me.isLoading };
}
