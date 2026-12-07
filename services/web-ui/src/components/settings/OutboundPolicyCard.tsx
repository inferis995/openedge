// Where the platform may connect on an organization's behalf: the outbound
// connectors and webhooks (outbound_block_private) and the MQTT forwards
// (mqtt_forward_block_private). Loopback, link-local and the cloud metadata
// services are always refused; these switches add the private networks.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { systemApi } from '@/api/system';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';

type Key = 'outbound_block_private' | 'mqtt_forward_block_private';

export function OutboundPolicyCard() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({ queryKey: ['system-settings'], queryFn: systemApi.getSettings });
    const save = useMutation({
        mutationFn: (v: Partial<Record<Key, boolean>>) => systemApi.updateSettings(v),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['system-settings'] });
            showApiSuccess(t('outboundPolicy.saved'));
        },
        onError: (e) => showApiError(e, t('outboundPolicy.save_failed')),
    });
    const on = (k: Key) => data?.[k] === 'true';
    return (
        <SettingsCard title={t('outboundPolicy.title')} description={t('outboundPolicy.description')}
            footer={<span className="text-sm text-muted-foreground">{t('outboundPolicy.saved_at_once')}</span>}>
            <div className="space-y-4">
                {(['outbound_block_private', 'mqtt_forward_block_private'] as Key[]).map((k) => (
                    <div key={k} className="flex items-start justify-between gap-4">
                        <div className="space-y-0.5">
                            <Label htmlFor={`policy-${k}`}>{t(`outboundPolicy.${k}`)}</Label>
                            <p className="text-sm text-muted-foreground">{t(`outboundPolicy.${k}_hint`)}</p>
                        </div>
                        <Switch id={`policy-${k}`} checked={on(k)} disabled={!data || save.isPending}
                            onCheckedChange={(v) => save.mutate({ [k]: v })} />
                    </div>
                ))}
            </div>
        </SettingsCard>
    );
}
