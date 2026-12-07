import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useTranslation } from 'react-i18next';

import type { WmbusConfig } from '@/lib/wmbusConfig';

interface Props {
  value: WmbusConfig;
  onChange: (c: WmbusConfig) => void;
}

export function WmbusConfigSection({ value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));
  const tcp = str('transport') === 'tcp';

  return (
    <div className="space-y-4">
      <div className="p-3 bg-teal-50 dark:bg-teal-950/30 rounded-md border border-teal-200 dark:border-teal-800 text-xs text-teal-800 dark:text-teal-300">
        <p className="font-semibold mb-1">{t('wmbus.config.title')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t('wmbus.config.hint_stick')}</li>
          <li>{t('wmbus.config.hint_code')} <code>12345678/0</code></li>
          <li>{t('wmbus.config.hint_keys')}</li>
        </ul>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div className="grid gap-2">
          <Label>{t('wmbus.config.transport')}</Label>
          <Select value={str('transport') || 'serial'} onValueChange={(v) => set('transport', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="serial">{t('wmbus.config.transport_serial')}</SelectItem>
              <SelectItem value="tcp">{t('wmbus.config.transport_tcp')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        {tcp ? (
          <>
            <div className="grid gap-2">
              <Label htmlFor="wmbus-host">{t('wmbus.config.host')}</Label>
              <Input id="wmbus-host" value={str('host')} placeholder="192.168.1.60" onChange={(e) => set('host', e.target.value)} />
            </div>
            <div className="grid gap-2">
              <Label htmlFor="wmbus-port">{t('wmbus.config.port')}</Label>
              <Input id="wmbus-port" type="number" value={str('port')} placeholder="4001" onChange={(e) => num('port', e.target.value)} />
            </div>
          </>
        ) : (
          <div className="grid gap-2">
            <Label htmlFor="wmbus-dev">{t('wmbus.config.device')}</Label>
            <Input id="wmbus-dev" value={str('device')} placeholder="/dev/ttyUSB0" onChange={(e) => set('device', e.target.value)} />
          </div>
        )}
        <div className="grid gap-2">
          <Label>{t('wmbus.config.stick')}</Label>
          <Select value={str('stick') || 'im871a'} onValueChange={(v) => set('stick', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="im871a">IMST iM871A (HCI)</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="grid gap-2">
          <Label>{t('wmbus.config.mode')}</Label>
          <Select value={str('mode') || 'T1'} onValueChange={(v) => set('mode', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="T1">T1</SelectItem>
              <SelectItem value="C1">C1</SelectItem>
              <SelectItem value="S1">S1</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="grid gap-2">
          <Label htmlFor="wmbus-stale">{t('wmbus.config.stale_s')}</Label>
          <Input id="wmbus-stale" type="number" value={str('stale_s')} placeholder="900" onChange={(e) => num('stale_s', e.target.value)} />
        </div>
      </div>
      <p className="text-[11px] text-muted-foreground">{t('wmbus.config.mode_hint')}</p>
    </div>
  );
}
