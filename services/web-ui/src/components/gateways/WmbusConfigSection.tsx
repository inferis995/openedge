import { useTranslation } from 'react-i18next';
import { defaultWmbusConfig, type WmbusConfig } from '@/lib/wmbusConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold } from './formParts';
import type { ConfigSectionProps } from './types';

export function WmbusConfigSection({ value, onChange }: ConfigSectionProps<WmbusConfig>) {
    const { t } = useTranslation();
    const f = configFields('wmbus', value, onChange);
    const tcp = f.str('transport') === 'tcp';
    return (
        <>
            <FieldGrid>
                {f.choice('transport', t('wmbus.config.transport'), [
                    { value: 'serial', label: t('wmbus.config.transport_serial') },
                    { value: 'tcp', label: t('wmbus.config.transport_tcp') },
                ], 'serial')}
                {tcp
                    ? <>
                        {f.text('host', t('wmbus.config.host'), { placeholder: '192.168.1.60' })}
                        {f.number('port', t('wmbus.config.port'), { placeholder: '4001' })}
                    </>
                    : f.text('device', t('wmbus.config.device'), { placeholder: '/dev/ttyUSB0' })}
                {f.choice('mode', t('wmbus.config.mode'), ['T1', 'C1', 'S1'].map((m) => ({ value: m, label: t(`wmbus.config.mode_${m}`) })), 'T1',
                    { size: tcp ? 'one' : 'half' })}
                {f.choice('stick', t('wmbus.config.stick'), [{ value: 'im871a', label: 'IMST iM871A (HCI)' }], 'im871a')}
            </FieldGrid>
            <Fold title={t('gatewaysPage.advanced')} summary={t('wmbus.config.stale_s')}
                defaultOpen={changedFrom(value, defaultWmbusConfig(), ['stale_s'])}>
                <FieldGrid>
                    {f.number('stale_s', t('wmbus.config.stale_s'), { placeholder: '900', unit: 's', size: 'half', hint: t('wmbus.config.stale_hint') })}
                </FieldGrid>
            </Fold>
        </>
    );
}
