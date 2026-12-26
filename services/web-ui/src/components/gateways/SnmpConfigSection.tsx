import { useTranslation } from 'react-i18next';
import { InfoTip } from '@/components/verticals/kit';
import { defaultSnmpConfig, type SnmpConfig } from '@/lib/snmpConfig';
import { changedFrom, configFields } from './configFields';
import { FieldGrid, Fold, ToggleList } from './formParts';
import type { ConfigSectionProps } from './types';

const same = (names: string[]) => names.map((n) => ({ value: n, label: n }));
const AUTH = same(['MD5', 'SHA', 'SHA224', 'SHA256', 'SHA384', 'SHA512']);
const PRIV = same(['DES', 'AES', 'AES192', 'AES256', 'AES192C', 'AES256C']);

export function SnmpConfigSection({ value, onChange, scan }: ConfigSectionProps<SnmpConfig>) {
    const { t } = useTranslation();
    const f = configFields('snmp', value, onChange);
    const v3 = f.str('version') === '3';
    const level = f.str('security_level') || 'authPriv';
    const writes = value.writes_enabled === true;
    return (
        <>
            <FieldGrid>
                {f.text('host', t('snmp.config.host'), { placeholder: '192.168.1.40' })}
                {f.number('port', t('snmp.config.port'), { placeholder: '161' })}
                {scan}
                {f.choice('version', t('snmp.config.version'), [
                    { value: '1', label: 'v1' }, { value: '2c', label: 'v2c' }, { value: '3', label: 'v3 (USM)' },
                ], '2c')}
                {!v3 && f.text('community', t('snmp.config.community'), { placeholder: 'public' })}
                {v3 && f.text('username', t('snmp.config.username'))}
                {v3 && f.choice('security_level', t('snmp.config.security_level'),
                    ['noAuthNoPriv', 'authNoPriv', 'authPriv'].map((l) => ({ value: l, label: t(`snmp.config.level_${l}`) })), 'authPriv', { size: 'wide' })}
                {v3 && level !== 'noAuthNoPriv' && f.choice('auth_protocol', t('snmp.config.auth_protocol'), AUTH, 'SHA')}
                {v3 && level !== 'noAuthNoPriv' && f.secret('auth_passphrase', t('snmp.config.auth_passphrase'))}
                {v3 && level === 'authPriv' && f.choice('priv_protocol', t('snmp.config.priv_protocol'), PRIV, 'AES')}
                {v3 && level === 'authPriv' && f.secret('priv_passphrase', t('snmp.config.priv_passphrase'))}
            </FieldGrid>
            <ToggleList>
                {f.flag('writes_enabled', t('snmp.config.writes'), t('snmp.config.writes_hint'), writes, writes && !v3 && (
                    <FieldGrid>{f.text('write_community', t('snmp.config.write_community'), { placeholder: t('snmp.config.write_community_ph') })}</FieldGrid>
                ))}
            </ToggleList>
            <Fold title={t('gatewaysPage.advanced')} summary={t('snmp.config.advanced_summary')}
                defaultOpen={changedFrom(value, defaultSnmpConfig(), ['timeout_ms', 'trap_port', 'trap_community'])}>
                <FieldGrid>
                    {f.number('timeout_ms', t('snmp.config.timeout_ms'), { placeholder: '2000', unit: 'ms', size: 'half' })}
                </FieldGrid>
                <div className="flex items-center gap-1">
                    <h4 className="text-sm font-medium">{t('snmp.config.traps')}</h4>
                    <InfoTip label={t('snmp.config.traps')}>{t('snmp.config.trap_hint')}</InfoTip>
                </div>
                <FieldGrid>
                    {f.number('trap_port', t('snmp.config.trap_port'), { placeholder: '1162', size: 'half', hint: t('snmp.config.trap_port_hint') })}
                    {!v3 && f.text('trap_community', t('snmp.config.trap_community'), { placeholder: t('snmp.config.write_community_ph') })}
                </FieldGrid>
            </Fold>
        </>
    );
}
