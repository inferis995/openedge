// "Crea incidente da allarme": on an alarm of the console, opens the NIS2
// incident of the alarm with its context (or the one it already opened).
// Shown only when the organization has the nis2_incidents module.
import { useMutation } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { ShieldAlert } from '@/components/icons';
import { incidentsApi } from '@/api/incidents';
import { Button } from '@/components/ui/button';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { useOrgModules } from '@/hooks/useOrgModules';
import { showApiError } from '@/lib/api-error-handler';

export function IncidentFromAlarmButton({ alarmId, className }: { alarmId: number; className?: string }) {
    const { t } = useTranslation();
    const navigate = useNavigate();
    const { org } = useAssessmentOrg();
    const mods = useOrgModules(org);
    const open = useMutation({
        mutationFn: () => incidentsApi.fromAlarm(org as number, alarmId),
        onSuccess: (x) => {
            toast.success(t('nis2.from_alarm_ok', { number: x.number }));
            navigate(`/incidents/${x.id}`);
        },
        onError: (e) => showApiError(e, t('nis2.from_alarm_failed')),
    });
    if (!org || !mods?.has('nis2_incidents') || !(alarmId > 0)) return null;
    return (
        <Button variant="outline" size="sm" className={className} onClick={() => open.mutate()} disabled={open.isPending}>
            <ShieldAlert className="mr-1 size-4" aria-hidden />{t('nis2.from_alarm_button')}
        </Button>
    );
}
