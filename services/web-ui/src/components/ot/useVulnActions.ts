// What a person does with a vulnerability match: confirm it, dismiss it, open
// the remediation action. Shared by the vulnerabilities page and the asset's.
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { otApi, type MatchStatus, type VulnMatch } from '@/api/otAssets';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

export interface VulnActions {
    decide: (m: VulnMatch, status: MatchStatus) => void;
    action: (m: VulnMatch) => void;
    busy: boolean;
}

export function useVulnActions(org: number): VulnActions {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const decide = useMutation({
        mutationFn: ({ m, status }: { m: VulnMatch; status: MatchStatus }) => otApi.decide(org, m.id, status),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.vuln.decide_failed')),
    });
    const action = useMutation({
        mutationFn: (m: VulnMatch) => otApi.action(org, m.id),
        onSuccess: () => { refresh(); showApiSuccess(t('ota.vuln.action_made')); }, onError: (e) => showApiError(e, t('ota.vuln.action_failed')),
    });
    return { decide: (m, status) => decide.mutate({ m, status }), action: (m) => action.mutate(m), busy: decide.isPending || action.isPending };
}
