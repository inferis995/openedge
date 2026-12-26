import { useTranslation } from 'react-i18next';
import { defaultMbusConfig, type MbusConfig } from '@/lib/mbusConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold } from './formParts';
import type { ConfigSectionProps } from './types';

const BAUDS = [300, 600, 1200, 2400, 4800, 9600, 19200, 38400].map((b) => ({ value: String(b), label: b }));

export function MbusConfigSection({ value, onChange, scan }: ConfigSectionProps<MbusConfig>) {
    const { t } = useTranslation();
    const f = configFields('mbus', value, onChange);
    const serial = f.str('transport') === 'serial';
    return (
        <>
            <FieldGrid>
                {f.choice('transport', t('mbus.config.transport'), [
                    { value: 'tcp', label: t('mbus.config.transport_tcp') },
                    { value: 'serial', label: t('mbus.config.transport_serial') },
                ], 'tcp')}
                {f.choice('baud', t('mbus.config.baud'), BAUDS, '2400', { numeric: true, size: 'one' })}
                {scan}
                {serial
                    ? f.text('device', t('mbus.config.device'), { placeholder: '/dev/ttyUSB0' })
                    : <>
                        {f.text('host', t('mbus.config.host'), { placeholder: '192.168.1.30' })}
                        {f.number('port', t('mbus.config.port'), { placeholder: '10001' })}
                    </>}
                <p className="col-span-2 text-xs text-muted-foreground sm:col-span-4">{t('mbus.config.scan_rate_hint')}</p>
            </FieldGrid>
            <Fold title={t('gatewaysPage.advanced')} summary={t('mbus.config.timeout_ms')}
                defaultOpen={changedFrom(value, defaultMbusConfig(), ['timeout_ms'])}>
                <FieldGrid>{f.number('timeout_ms', t('mbus.config.timeout_ms'), { placeholder: '1000', unit: 'ms', size: 'half' })}</FieldGrid>
            </Fold>
        </>
    );
}
