import { useTranslation } from 'react-i18next';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import type { TelecontrolConfig } from '@/lib/telecontrolConfig';

interface Props {
  driver: 'IEC_104' | 'DNP3';
  value: TelecontrolConfig;
  onChange: (c: TelecontrolConfig) => void;
}

// The connection of an IEC 104 or DNP3 gateway: the station's address(es),
// its protocol addresses, the interrogation or poll intervals, commands.
export function TelecontrolConfigSection({ driver, value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));
  const field = (k: string, label: string, placeholder: string, numeric = true) => (
    <div className="grid gap-2" key={k}>
      <Label htmlFor={`tc-${k}`}>{label}</Label>
      <Input id={`tc-${k}`} type={numeric ? 'number' : 'text'} value={str(k)} placeholder={placeholder}
        onChange={(e) => (numeric ? num(k, e.target.value) : set(k, e.target.value))} />
    </div>
  );
  const flag = (k: string, label: string, hint: string) => (
    <div className="flex items-center justify-between rounded-md border p-3" key={k}>
      <div>
        <Label>{label}</Label>
        <p className="text-[11px] text-muted-foreground">{hint}</p>
      </div>
      <Switch checked={value[k] === true} onCheckedChange={(v) => set(k, v)} />
    </div>
  );
  const iec = driver === 'IEC_104';
  return (
    <div className="space-y-4">
      <div className="p-3 bg-sky-50 dark:bg-sky-950/30 rounded-md border border-sky-200 dark:border-sky-800 text-xs text-sky-800 dark:text-sky-300">
        <p className="font-semibold mb-1">{t(iec ? 'telecontrol.config.title_iec' : 'telecontrol.config.title_dnp3')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t(iec ? 'telecontrol.config.hint_code_iec' : 'telecontrol.config.hint_code_dnp3')}</li>
          <li>{t('telecontrol.config.hint_interrogate')}</li>
        </ul>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        {field('host', t('telecontrol.config.host'), iec ? '10.0.0.5' : '10.0.0.6', false)}
        {field('port', t('telecontrol.config.port'), iec ? '2404' : '20000')}
        {iec && field('backup_host', t('telecontrol.config.backup_host'), '10.0.1.5', false)}
        {iec && field('common_address', t('telecontrol.config.common_address'), '1')}
        {iec && field('time_zone', t('telecontrol.config.time_zone'), 'Europe/Rome', false)}
        {iec && field('gi_interval_s', t('telecontrol.config.gi_interval'), '900')}
        {iec && field('ci_interval_s', t('telecontrol.config.ci_interval'), '900')}
        {iec && field('k', 'k', '12')}
        {iec && field('w', 'w', '8')}
        {!iec && field('master_address', t('telecontrol.config.master_address'), '1')}
        {!iec && field('outstation_address', t('telecontrol.config.outstation_address'), '10')}
        {!iec && field('integrity_interval_s', t('telecontrol.config.integrity_interval'), '3600')}
        {!iec && field('event_poll_s', t('telecontrol.config.event_poll'), '5')}
        {!iec && field('time_sync', t('telecontrol.config.time_sync'), 'lan', false)}
      </div>
      {!iec && flag('unsolicited', t('telecontrol.config.unsolicited'), t('telecontrol.config.unsolicited_hint'))}
      {iec && flag('clock_sync', t('telecontrol.config.clock_sync'), t('telecontrol.config.clock_sync_hint'))}
      {flag('select_before_operate', t('telecontrol.config.sbo'), t('telecontrol.config.sbo_hint'))}
      {flag('writes_enabled', t('telecontrol.config.writes'), t('telecontrol.config.writes_hint'))}
    </div>
  );
}
