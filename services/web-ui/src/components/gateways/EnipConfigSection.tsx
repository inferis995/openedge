import { useTranslation } from 'react-i18next';
import { defaultEnipConfig, type EnipConfig } from '@/lib/enipConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold, ToggleList } from './formParts';
import type { ConfigSectionProps } from './types';

export function EnipConfigSection({ value, onChange, scan }: ConfigSectionProps<EnipConfig>) {
    const { t } = useTranslation();
    const f = configFields('enip', value, onChange);
    return (
        <>
            <FieldGrid>
                {f.text('host', t('enip.config.host'), { placeholder: '192.168.1.50' })}
                {f.number('port', t('enip.config.port'), { placeholder: '44818' })}
                {f.text('path', t('enip.config.path'), { placeholder: '1,0', size: 'one' })}
                {scan}
                <p className="col-span-2 text-xs text-muted-foreground sm:col-span-4">{t('enip.config.path_hint')}</p>
            </FieldGrid>
            <ToggleList>{f.flag('writes_enabled', t('enip.config.writes'), t('enip.config.writes_hint'))}</ToggleList>
            <Fold title={t('gatewaysPage.advanced')} summary={t('enip.config.timeout_ms')}
                defaultOpen={changedFrom(value, defaultEnipConfig(), ['timeout_ms'])}>
                <FieldGrid>{f.number('timeout_ms', t('enip.config.timeout_ms'), { placeholder: '3000', unit: 'ms', size: 'half' })}</FieldGrid>
            </Fold>
        </>
    );
}
