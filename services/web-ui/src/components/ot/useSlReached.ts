// The security level each inventory zone has reached (SL-A): the lowest among
// the foundational requirements of the IEC 62443 assessment it is linked to.
// The assessment's own score, read with the assessment page's query key.
import { useQueries } from '@tanstack/react-query';
import { assessmentApi } from '@/api/assessment';
import type { Zone } from '@/api/otAssets';

export interface Reached { level: number; assessment: string }

/** `loading`: some of the scores are still on their way, so a missing level says nothing yet. */
export function useSlReached(org: number, zones: Zone[]): { reached: Record<number, Reached>; loading: boolean } {
    const ids = [...new Set(zones.flatMap((z) => z.assessments.map((l) => l.assessment_id)))].sort((a, b) => b - a);
    const scores = useQueries({
        queries: ids.map((id) => ({
            queryKey: ['asm', 'score', org, id], queryFn: () => assessmentApi.score(org, id), retry: false, staleTime: 60_000,
        })),
    });
    const out: Record<number, Reached> = {};
    for (const z of zones) {
        // The latest assessment that has answers for the zone.
        for (const [i, id] of ids.entries()) {
            const from = z.assessments.find((l) => l.assessment_id === id);
            const score = from && scores[i].data?.frameworks.flatMap((f) => f.zones ?? []).find((s) => s.zone_id === from.zone_id);
            const frs = (score?.frs ?? []).filter((f) => f.applicable > 0);
            if (!from || frs.length === 0 || !frs.some((f) => f.answered > 0)) continue;
            out[z.id] = { level: Math.min(...frs.map((f) => f.sl_achieved)), assessment: from.assessment_number };
            break;
        }
    }
    return { reached: out, loading: scores.some((s) => s.isLoading) };
}
