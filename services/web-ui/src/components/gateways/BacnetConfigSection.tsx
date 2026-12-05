import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useTranslation } from 'react-i18next';

import type { BacnetConfig } from '@/lib/bacnetConfig';

interface Props {
  value: BacnetConfig;
  onChange: (c: BacnetConfig) => void;
}

export function BacnetConfigSection({ value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));

  return (
    <div className="space-y-4">
      <div className="p-3 bg-sky-50 dark:bg-sky-950/30 rounded-md border border-sky-200 dark:border-sky-800 text-xs text-sky-800 dark:text-sky-300">
        <p className="font-semibold mb-1">{t('bacnet.config.title')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t('bacnet.config.hint_network')}</li>
          <li>{t('bacnet.config.hint_code')} <code>1001/AI:3</code>, <code>1001/BV:7</code></li>
          <li>{t('bacnet.config.hint_commands')}</li>
        </ul>
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div className="grid gap-2">
          <Label>{t('bacnet.config.network_mode')}</Label>
          <Select value={str('network_mode') || 'host'} onValueChange={(v) => set('network_mode', v)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="host">{t('bacnet.config.mode_host')}</SelectItem>
              <SelectItem value="bridge">{t('bacnet.config.mode_bridge')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div className="grid gap-2">
          <Label htmlFor="bacnet-port">{t('bacnet.config.local_port')}</Label>
          <Input id="bacnet-port" type="number" value={str('local_port')} placeholder="47808"
            onChange={(e) => num('local_port', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="bacnet-bcast">{t('bacnet.config.broadcast')}</Label>
          <Input id="bacnet-bcast" value={str('broadcast_address')} placeholder={t('bacnet.config.broadcast_placeholder')}
            onChange={(e) => set('broadcast_address', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="bacnet-bbmd">{t('bacnet.config.bbmd')}</Label>
          <Input id="bacnet-bbmd" value={str('bbmd_address')} placeholder="10.10.0.1"
            onChange={(e) => set('bbmd_address', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="bacnet-dev">{t('bacnet.config.default_device')}</Label>
          <Input id="bacnet-dev" type="number" value={str('device_instance')} placeholder={t('bacnet.config.optional')}
            onChange={(e) => num('device_instance', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="bacnet-timeout">{t('bacnet.config.timeout_ms')}</Label>
          <Input id="bacnet-timeout" type="number" value={str('timeout_ms')} placeholder="3000"
            onChange={(e) => num('timeout_ms', e.target.value)} />
        </div>
      </div>

      <div className="grid gap-2">
        <Label htmlFor="bacnet-targets">{t('bacnet.config.targets')}</Label>
        <textarea id="bacnet-targets" rows={2}
          className="w-full rounded-md border bg-background px-3 py-2 text-sm font-mono"
          value={str('discovery_targets')} placeholder={'10.20.0.15\n10.20.1.0:47808'}
          onChange={(e) => set('discovery_targets', e.target.value)} />
        <p className="text-[11px] text-muted-foreground">{t('bacnet.config.targets_hint')}</p>
      </div>
      <div className="grid gap-2">
        <Label htmlFor="bacnet-static">{t('bacnet.config.static')}</Label>
        <textarea id="bacnet-static" rows={2}
          className="w-full rounded-md border bg-background px-3 py-2 text-sm font-mono"
          value={str('device_addresses')} placeholder={'1001=10.20.0.15\n2002=10.20.0.1@5:0a'}
          onChange={(e) => set('device_addresses', e.target.value)} />
        <p className="text-[11px] text-muted-foreground">{t('bacnet.config.static_hint')}</p>
      </div>
      <div className="rounded-md border p-3 space-y-3">
        <div className="flex items-center justify-between">
          <div>
            <Label>{t('bacnet.config.alarms')}</Label>
            <p className="text-[11px] text-muted-foreground">{t('bacnet.config.alarms_hint')}</p>
          </div>
          <Switch checked={value.alarms_enabled !== false} onCheckedChange={(v) => set('alarms_enabled', v)} />
        </div>
        {value.alarms_enabled !== false && (
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div className="grid gap-2">
              <Label htmlFor="bacnet-alarm-poll">{t('bacnet.config.alarm_poll')}</Label>
              <Input id="bacnet-alarm-poll" type="number" value={str('alarm_poll_s')} placeholder="30"
                onChange={(e) => num('alarm_poll_s', e.target.value)} />
            </div>
            <div className="flex items-center justify-between gap-2">
              <Label>{t('bacnet.config.alarm_auto_tags')}</Label>
              <Switch checked={value.alarm_auto_tags !== false} onCheckedChange={(v) => set('alarm_auto_tags', v)} />
            </div>
          </div>
        )}
      </div>
      <div className="rounded-md border p-3 space-y-3">
        <div className="flex items-center justify-between">
          <div>
            <Label>{t('bacnet.config.writes')}</Label>
            <p className="text-[11px] text-muted-foreground">{t('bacnet.config.writes_hint')}</p>
          </div>
          <Switch checked={value.writes_enabled === true} onCheckedChange={(v) => set('writes_enabled', v)} />
        </div>
        {value.writes_enabled === true && (
          <div className="grid gap-2 sm:max-w-xs">
            <Label>{t('bacnet.config.write_priority')}</Label>
            <Select value={str('write_priority') || '10'} onValueChange={(v) => set('write_priority', Number(v))}>
              <SelectTrigger><SelectValue /></SelectTrigger>
              <SelectContent>
                {[8, 9, 10, 11, 12, 13, 14, 15, 16].map((p) => (
                  <SelectItem key={p} value={String(p)}>{t(`bacnet.config.priority_${p === 8 ? 'manual' : p === 16 ? 'lowest' : 'n'}`, { p })}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}
      </div>
      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label>{t('bacnet.config.cov')}</Label>
          <p className="text-[11px] text-muted-foreground">{t('bacnet.config.cov_hint')}</p>
        </div>
        <Switch checked={value.cov_enabled === true} onCheckedChange={(v) => set('cov_enabled', v)} />
      </div>
    </div>
  );
}
