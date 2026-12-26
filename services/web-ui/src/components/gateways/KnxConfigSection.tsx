import { useTranslation } from 'react-i18next';
import { defaultKnxConfig, type KnxConfig } from '@/lib/knxConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold, ToggleList } from './formParts';
import type { ConfigSectionProps } from './types';

export function KnxConfigSection({ value, onChange }: ConfigSectionProps<KnxConfig>) {
    const { t } = useTranslation();
    const f = configFields('knx', value, onChange);
    const routing = f.str('mode') === 'routing';
    return (
        <>
            <FieldGrid>
                {f.choice('mode', t('knx.config.mode'), [
                    { value: 'tunnel', label: t('knx.config.mode_tunnel') },
                    { value: 'routing', label: t('knx.config.mode_routing') },
                ], 'tunnel', { size: 'wide' })}
                {!routing && f.text('gateway_ip', t('knx.config.gateway_ip'), { placeholder: '192.168.1.10' })}
                {!routing && f.number('gateway_port', t('knx.config.gateway_port'), { placeholder: '3671' })}
                {routing && f.text('individual_address', t('knx.config.individual_address'), { placeholder: '15.15.250' })}
            </FieldGrid>
            <ToggleList>{f.flag('writes_enabled', t('knx.config.writes'), t('knx.config.writes_hint'))}</ToggleList>
            <Fold title={t('gatewaysPage.advanced')} summary={t('knx.config.advanced_summary')}
                defaultOpen={changedFrom(value, defaultKnxConfig(), ['local_ip', 'telegrams_per_s', 'route_back', 'read_on_start', 'monitor'])}>
                <FieldGrid>
                    {f.text('local_ip', t('knx.config.local_ip'), { optional: true })}
                    {f.number('telegrams_per_s', t('knx.config.telegrams_per_s'), { placeholder: '20', size: 'half' })}
                </FieldGrid>
                <ToggleList>
                    {!routing && f.flag('route_back', t('knx.config.route_back'), t('knx.config.route_back_hint'))}
                    {f.flag('read_on_start', t('knx.config.read_on_start'), t('knx.config.read_on_start_hint'), value.read_on_start !== false)}
                    {f.flag('monitor', t('knx.config.monitor'), t('knx.config.monitor_hint'), value.monitor !== false)}
                </ToggleList>
            </Fold>
        </>
    );
}
