import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { useTranslation } from 'react-i18next';

import type { SnmpConfig } from '@/lib/snmpConfig';

interface Props {
  value: SnmpConfig;
  onChange: (c: SnmpConfig) => void;
}

const AUTH = ['MD5', 'SHA', 'SHA224', 'SHA256', 'SHA384', 'SHA512'];
const PRIV = ['DES', 'AES', 'AES192', 'AES256', 'AES192C', 'AES256C'];

export function SnmpConfigSection({ value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));
  const v3 = str('version') === '3';
  const field = (k: string, label: string, placeholder = '', type = 'text') => (
    <div className="grid gap-2">
      <Label htmlFor={`snmp-${k}`}>{label}</Label>
      <Input id={`snmp-${k}`} type={type} value={str(k)} placeholder={placeholder} autoComplete="off"
        onChange={(e) => (type === 'number' ? num(k, e.target.value) : set(k, e.target.value))} />
    </div>
  );

  return (
    <div className="space-y-4">
      <div className="p-3 bg-sky-50 dark:bg-sky-950/30 rounded-md border border-sky-200 dark:border-sky-800 text-xs text-sky-800 dark:text-sky-300">
        <p className="font-semibold mb-1">{t('snmp.config.title')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t('snmp.config.hint_agent')}</li>
          <li>{t('snmp.config.hint_code')} <code>1.3.6.1.2.1.33.1.2.4.0</code>, <code>1.3.6.1.2.1.33.1.2.5.0*0.1</code></li>
          <li>{t('snmp.config.hint_walk')}</li>
        </ul>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        {field('host', t('snmp.config.host'), '192.168.1.40')}
        {field('port', t('snmp.config.port'), '161', 'number')}
        <div className="grid gap-2">
          <Label>{t('snmp.config.version')}</Label>
          <Select value={str('version') || '2c'} onValueChange={(v) => set('version', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="1">v1</SelectItem>
              <SelectItem value="2c">v2c</SelectItem>
              <SelectItem value="3">v3 (USM)</SelectItem>
            </SelectContent>
          </Select>
        </div>
        {field('timeout_ms', t('snmp.config.timeout_ms'), '2000', 'number')}
        {!v3 && field('community', t('snmp.config.community'), 'public')}
        {!v3 && field('write_community', t('snmp.config.write_community'), t('snmp.config.write_community_ph'))}
        {v3 && field('username', t('snmp.config.username'))}
        {v3 && (
          <div className="grid gap-2">
            <Label>{t('snmp.config.security_level')}</Label>
            <Select value={str('security_level') || 'authPriv'} onValueChange={(v) => set('security_level', v)}>
              <SelectTrigger><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="noAuthNoPriv">noAuthNoPriv</SelectItem>
                <SelectItem value="authNoPriv">authNoPriv</SelectItem>
                <SelectItem value="authPriv">authPriv</SelectItem>
              </SelectContent>
            </Select>
          </div>
        )}
        {v3 && (
          <div className="grid gap-2">
            <Label>{t('snmp.config.auth_protocol')}</Label>
            <Select value={str('auth_protocol') || 'SHA'} onValueChange={(v) => set('auth_protocol', v)}>
              <SelectTrigger><SelectValue /></SelectTrigger>
              <SelectContent>{AUTH.map((a) => <SelectItem key={a} value={a}>{a}</SelectItem>)}</SelectContent>
            </Select>
          </div>
        )}
        {v3 && field('auth_passphrase', t('snmp.config.auth_passphrase'), '', 'password')}
        {v3 && (
          <div className="grid gap-2">
            <Label>{t('snmp.config.priv_protocol')}</Label>
            <Select value={str('priv_protocol') || 'AES'} onValueChange={(v) => set('priv_protocol', v)}>
              <SelectTrigger><SelectValue /></SelectTrigger>
              <SelectContent>{PRIV.map((a) => <SelectItem key={a} value={a}>{a}</SelectItem>)}</SelectContent>
            </Select>
          </div>
        )}
        {v3 && field('priv_passphrase', t('snmp.config.priv_passphrase'), '', 'password')}
        {field('trap_port', t('snmp.config.trap_port'), '1162', 'number')}
        {!v3 && field('trap_community', t('snmp.config.trap_community'), t('snmp.config.write_community_ph'))}
      </div>
      <p className="text-[11px] text-muted-foreground">{t('snmp.config.trap_hint')}</p>
      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label>{t('snmp.config.writes')}</Label>
          <p className="text-[11px] text-muted-foreground">{t('snmp.config.writes_hint')}</p>
        </div>
        <Switch checked={value.writes_enabled === true} onCheckedChange={(v) => set('writes_enabled', v)} />
      </div>
    </div>
  );
}
