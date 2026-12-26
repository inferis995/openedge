import { useTranslation } from 'react-i18next';
import { defaultTelecontrolConfig, type TelecontrolConfig } from '@/lib/telecontrolConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold, ToggleList } from './formParts';
import type { ConfigSectionProps } from './types';

// The connection of an IEC 104 or DNP3 gateway: the station's address(es),
// its protocol addresses, the interrogation or poll intervals, commands.
export function TelecontrolConfigSection({ driver, value, onChange }: ConfigSectionProps<TelecontrolConfig> & { driver: 'IEC_104' | 'DNP3' }) {
    const { t } = useTranslation();
    const f = configFields('tc', value, onChange);
    const iec = driver === 'IEC_104';
    const defaults = defaultTelecontrolConfig(driver);
    const advanced = iec
        ? ['backup_host', 'time_zone', 'gi_interval_s', 'ci_interval_s', 'k', 'w', 'clock_sync', 'select_before_operate']
        : ['integrity_interval_s', 'event_poll_s', 'time_sync', 'unsolicited', 'select_before_operate'];
    return (
        <>
            <FieldGrid>
                {f.text('host', t('telecontrol.config.host'), { placeholder: iec ? '10.0.0.5' : '10.0.0.6' })}
                {f.number('port', t('telecontrol.config.port'), { placeholder: iec ? '2404' : '20000' })}
                {iec && f.number('common_address', t('telecontrol.config.common_address'), { placeholder: '1' })}
                {!iec && <div className="hidden sm:block" />}
                {!iec && f.number('master_address', t('telecontrol.config.master_address'), { placeholder: '1', size: 'half' })}
                {!iec && f.number('outstation_address', t('telecontrol.config.outstation_address'), { placeholder: '10', size: 'half' })}
            </FieldGrid>
            <ToggleList>{f.flag('writes_enabled', t('telecontrol.config.writes'), t('telecontrol.config.writes_hint'))}</ToggleList>
            <Fold title={t('gatewaysPage.advanced')} summary={t(iec ? 'telecontrol.config.advanced_summary_iec' : 'telecontrol.config.advanced_summary_dnp3')}
                defaultOpen={changedFrom(value, defaults, advanced)}>
                {iec ? (
                    <FieldGrid>
                        {f.text('backup_host', t('telecontrol.config.backup_host'), { placeholder: '10.0.1.5', optional: true })}
                        {f.text('time_zone', t('telecontrol.config.time_zone'), { placeholder: 'Europe/Rome' })}
                        {f.number('gi_interval_s', t('telecontrol.config.gi_interval'), { placeholder: '900', unit: 's', size: 'half' })}
                        {f.number('ci_interval_s', t('telecontrol.config.ci_interval'), { placeholder: '900', unit: 's', size: 'half' })}
                        {f.number('k', t('telecontrol.config.k'), { placeholder: '12', size: 'half' })}
                        {f.number('w', t('telecontrol.config.w'), { placeholder: '8', size: 'half' })}
                    </FieldGrid>
                ) : (
                    <FieldGrid>
                        {f.number('integrity_interval_s', t('telecontrol.config.integrity_interval'), { placeholder: '3600', unit: 's', size: 'half' })}
                        {f.number('event_poll_s', t('telecontrol.config.event_poll'), { placeholder: '5', unit: 's', size: 'half' })}
                        {f.choice('time_sync', t('telecontrol.config.time_sync'),
                            ['lan', 'nonlan', 'none'].map((m) => ({ value: m, label: t(`telecontrol.config.time_sync_${m}`) })), 'lan', { size: 'wide' })}
                    </FieldGrid>
                )}
                <ToggleList>
                    {!iec && f.flag('unsolicited', t('telecontrol.config.unsolicited'), t('telecontrol.config.unsolicited_hint'))}
                    {iec && f.flag('clock_sync', t('telecontrol.config.clock_sync'), t('telecontrol.config.clock_sync_hint'))}
                    {f.flag('select_before_operate', t('telecontrol.config.sbo'), t('telecontrol.config.sbo_hint'))}
                </ToggleList>
            </Fold>
        </>
    );
}
