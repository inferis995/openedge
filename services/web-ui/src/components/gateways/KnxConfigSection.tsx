import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useTranslation } from 'react-i18next';

import type { KnxConfig } from '@/lib/knxConfig';

interface Props {
  value: KnxConfig;
  onChange: (c: KnxConfig) => void;
}

export function KnxConfigSection({ value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));
  const routing = str('mode') === 'routing';

  return (
    <div className="space-y-4">
      <div className="p-3 bg-emerald-50 dark:bg-emerald-950/30 rounded-md border border-emerald-200 dark:border-emerald-800 text-xs text-emerald-800 dark:text-emerald-300">
        <p className="font-semibold mb-1">{t('knx.config.title')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t('knx.config.hint_bus')}</li>
          <li>{t('knx.config.hint_code')} <code>1/1/1:9.001</code>, <code>1/2/1:1.001&gt;1/2/0</code></li>
          <li>{t('knx.config.hint_ets')}</li>
        </ul>
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div className="grid gap-2">
          <Label>{t('knx.config.mode')}</Label>
          <Select value={str('mode') || 'tunnel'} onValueChange={(v) => set('mode', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="tunnel">{t('knx.config.mode_tunnel')}</SelectItem>
              <SelectItem value="routing">{t('knx.config.mode_routing')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        {!routing && (
          <div className="grid gap-2">
            <Label htmlFor="knx-ip">{t('knx.config.gateway_ip')}</Label>
            <Input id="knx-ip" value={str('gateway_ip')} placeholder="192.168.1.10"
              onChange={(e) => set('gateway_ip', e.target.value)} />
          </div>
        )}
        {!routing && (
          <div className="grid gap-2">
            <Label htmlFor="knx-port">{t('knx.config.gateway_port')}</Label>
            <Input id="knx-port" type="number" value={str('gateway_port')} placeholder="3671"
              onChange={(e) => num('gateway_port', e.target.value)} />
          </div>
        )}
        {routing && (
          <div className="grid gap-2">
            <Label htmlFor="knx-ia">{t('knx.config.individual_address')}</Label>
            <Input id="knx-ia" value={str('individual_address')} placeholder="15.15.250"
              onChange={(e) => set('individual_address', e.target.value)} />
          </div>
        )}
        <div className="grid gap-2">
          <Label htmlFor="knx-local">{t('knx.config.local_ip')}</Label>
          <Input id="knx-local" value={str('local_ip')} placeholder={t('knx.config.optional')}
            onChange={(e) => set('local_ip', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="knx-rate">{t('knx.config.telegrams_per_s')}</Label>
          <Input id="knx-rate" type="number" value={str('telegrams_per_s')} placeholder="20"
            onChange={(e) => num('telegrams_per_s', e.target.value)} />
        </div>
      </div>

      {!routing && (
        <div className="flex items-center justify-between rounded-md border p-3">
          <div>
            <Label>{t('knx.config.route_back')}</Label>
            <p className="text-[11px] text-muted-foreground">{t('knx.config.route_back_hint')}</p>
          </div>
          <Switch checked={value.route_back === true} onCheckedChange={(v) => set('route_back', v)} />
        </div>
      )}
      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label>{t('knx.config.read_on_start')}</Label>
          <p className="text-[11px] text-muted-foreground">{t('knx.config.read_on_start_hint')}</p>
        </div>
        <Switch checked={value.read_on_start !== false} onCheckedChange={(v) => set('read_on_start', v)} />
      </div>
      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label>{t('knx.config.monitor')}</Label>
          <p className="text-[11px] text-muted-foreground">{t('knx.config.monitor_hint')}</p>
        </div>
        <Switch checked={value.monitor !== false} onCheckedChange={(v) => set('monitor', v)} />
      </div>
      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label>{t('knx.config.writes')}</Label>
          <p className="text-[11px] text-muted-foreground">{t('knx.config.writes_hint')}</p>
        </div>
        <Switch checked={value.writes_enabled === true} onCheckedChange={(v) => set('writes_enabled', v)} />
      </div>
    </div>
  );
}
