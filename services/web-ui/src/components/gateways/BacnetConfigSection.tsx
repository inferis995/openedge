import { useTranslation } from 'react-i18next';
import { defaultBacnetConfig, type BacnetConfig } from '@/lib/bacnetConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold, ToggleList } from './formParts';
import type { ConfigSectionProps } from './types';

const PRIORITIES = [8, 9, 10, 11, 12, 13, 14, 15, 16];

export function BacnetConfigSection({ value, onChange, scan }: ConfigSectionProps<BacnetConfig>) {
    const { t } = useTranslation();
    const f = configFields('bacnet', value, onChange);
    const alarms = value.alarms_enabled !== false;
    const writes = value.writes_enabled === true;
    // Off the host's network there is no broadcast: the addresses are what finds the devices.
    const bridge = f.str('network_mode') === 'bridge';
    const bbmd = f.text('bbmd_address', t('bacnet.config.bbmd'), { placeholder: '10.10.0.1', optional: true });
    const targets = f.lines('discovery_targets', t('bacnet.config.targets'), {
        placeholder: '10.20.0.15\n10.20.1.0:47808', hint: t('bacnet.config.targets_hint'),
    });

    return (
        <>
            <FieldGrid>
                {f.choice('network_mode', t('bacnet.config.network_mode'), [
                    { value: 'host', label: t('bacnet.config.mode_host') },
                    { value: 'bridge', label: t('bacnet.config.mode_bridge') },
                ], 'host', { hint: t(bridge ? 'bacnet.config.mode_bridge_hint' : 'bacnet.config.mode_host_hint') })}
                {f.number('local_port', t('bacnet.config.local_port'), { placeholder: '47808' })}
                {scan}
                {bridge && bbmd}
                {bridge && targets}
            </FieldGrid>
            <ToggleList>
                {f.flag('cov_enabled', t('bacnet.config.cov'), t('bacnet.config.cov_hint'))}
                {f.flag('alarms_enabled', t('bacnet.config.alarms'), t('bacnet.config.alarms_hint'), alarms)}
                {f.flag('writes_enabled', t('bacnet.config.writes'), t('bacnet.config.writes_hint'), writes, writes && (
                    <FieldGrid>
                        {f.choice('write_priority', t('bacnet.config.write_priority'), PRIORITIES.map((p) => ({
                            value: String(p), label: t(`bacnet.config.priority_${p === 8 ? 'manual' : p === 16 ? 'lowest' : 'n'}`, { p }),
                        })), '10', { numeric: true })}
                    </FieldGrid>
                ))}
            </ToggleList>
            <Fold title={t('gatewaysPage.advanced')} summary={t('bacnet.config.advanced_summary')}
                defaultOpen={changedFrom(value, defaultBacnetConfig(), ['broadcast_address', 'device_instance', 'timeout_ms', 'device_addresses', 'alarm_poll_s',
                    ...(bridge ? [] : ['bbmd_address', 'discovery_targets'])])}>
                <FieldGrid>
                    {f.text('broadcast_address', t('bacnet.config.broadcast'), { placeholder: t('bacnet.config.broadcast_placeholder') })}
                    {!bridge && bbmd}
                    {f.number('device_instance', t('bacnet.config.default_device'), { optional: true, size: 'half' })}
                    {f.number('timeout_ms', t('bacnet.config.timeout_ms'), { placeholder: '3000', unit: 'ms' })}
                    {alarms && f.number('alarm_poll_s', t('bacnet.config.alarm_poll'), { placeholder: '30', unit: 's' })}
                    {!bridge && targets}
                    {f.lines('device_addresses', t('bacnet.config.static'), {
                        placeholder: '1001=10.20.0.15\n2002=10.20.0.1@5:0a', hint: t('bacnet.config.static_hint'),
                    })}
                </FieldGrid>
                {alarms && <ToggleList>{f.flag('alarm_auto_tags', t('bacnet.config.alarm_auto_tags'), undefined, value.alarm_auto_tags !== false)}</ToggleList>}
            </Fold>
        </>
    );
}
