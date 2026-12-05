import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useTranslation } from 'react-i18next';

import type { MbusConfig } from '@/lib/mbusConfig';

interface Props {
  value: MbusConfig;
  onChange: (c: MbusConfig) => void;
}

export function MbusConfigSection({ value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));
  const serial = str('transport') === 'serial';

  return (
    <div className="space-y-4">
      <div className="p-3 bg-amber-50 dark:bg-amber-950/30 rounded-md border border-amber-200 dark:border-amber-800 text-xs text-amber-800 dark:text-amber-300">
        <p className="font-semibold mb-1">{t('mbus.config.title')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t('mbus.config.hint_bus')}</li>
          <li>{t('mbus.config.hint_code')} <code>5/0</code>, <code>12345678/0</code></li>
          <li>{t('mbus.config.hint_scan')}</li>
        </ul>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div className="grid gap-2">
          <Label>{t('mbus.config.transport')}</Label>
          <Select value={str('transport') || 'tcp'} onValueChange={(v) => set('transport', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="tcp">{t('mbus.config.transport_tcp')}</SelectItem>
              <SelectItem value="serial">{t('mbus.config.transport_serial')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        {serial ? (
          <div className="grid gap-2">
            <Label htmlFor="mbus-dev">{t('mbus.config.device')}</Label>
            <Input id="mbus-dev" value={str('device')} placeholder="/dev/ttyUSB0" onChange={(e) => set('device', e.target.value)} />
          </div>
        ) : (
          <>
            <div className="grid gap-2">
              <Label htmlFor="mbus-host">{t('mbus.config.host')}</Label>
              <Input id="mbus-host" value={str('host')} placeholder="192.168.1.30" onChange={(e) => set('host', e.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="mbus-port">{t('mbus.config.port')}</Label>
              <Input id="mbus-port" type="number" value={str('port')} placeholder="10001" onChange={(e) => num('port', e.target.value)} />
            </div>
          </>
        )}
        <div className="grid gap-2">
          <Label>{t('mbus.config.baud')}</Label>
          <Select value={str('baud') || '2400'} onValueChange={(v) => set('baud', Number(v))}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              {[300, 600, 1200, 2400, 4800, 9600, 19200, 38400].map((b) => <SelectItem key={b} value={String(b)}>{b}</SelectItem>)}
            </SelectContent>
          </Select>
        </div>
        <div className="grid gap-2">
          <Label htmlFor="mbus-timeout">{t('mbus.config.timeout_ms')}</Label>
          <Input id="mbus-timeout" type="number" value={str('timeout_ms')} placeholder="1000" onChange={(e) => num('timeout_ms', e.target.value)} />
        </div>
      </div>
      <p className="text-[11px] text-muted-foreground">{t('mbus.config.scan_rate_hint')}</p>
    </div>
  );
}
