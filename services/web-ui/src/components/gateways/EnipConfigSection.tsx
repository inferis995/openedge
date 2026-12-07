import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { useTranslation } from 'react-i18next';

import type { EnipConfig } from '@/lib/enipConfig';

interface Props {
  value: EnipConfig;
  onChange: (c: EnipConfig) => void;
}

export function EnipConfigSection({ value, onChange }: Props) {
  const { t } = useTranslation();
  const set = (k: string, v: unknown) => onChange({ ...value, [k]: v });
  const str = (k: string) => (value[k] === undefined || value[k] === null ? '' : String(value[k]));
  const num = (k: string, v: string) => set(k, v === '' ? '' : Number(v));

  return (
    <div className="space-y-4">
      <div className="p-3 bg-orange-50 dark:bg-orange-950/30 rounded-md border border-orange-200 dark:border-orange-800 text-xs text-orange-800 dark:text-orange-300">
        <p className="font-semibold mb-1">{t('enip.config.title')}</p>
        <ul className="list-disc list-inside space-y-0.5">
          <li>{t('enip.config.hint_path')}</li>
          <li>{t('enip.config.hint_code')} <code>Motor_Speed</code>, <code>Program:Main.Recipe.Steps[3].Temp</code>, <code>Status.5</code>, <code>@1/1/7</code></li>
          <li>{t('enip.config.hint_upload')}</li>
        </ul>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div className="grid gap-2">
          <Label htmlFor="enip-host">{t('enip.config.host')}</Label>
          <Input id="enip-host" value={str('host')} placeholder="192.168.1.50" onChange={(e) => set('host', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="enip-port">{t('enip.config.port')}</Label>
          <Input id="enip-port" type="number" value={str('port')} placeholder="44818" onChange={(e) => num('port', e.target.value)} />
        </div>
        <div className="grid gap-2">
          <Label htmlFor="enip-path">{t('enip.config.path')}</Label>
          <Input id="enip-path" value={str('path')} placeholder="1,0" onChange={(e) => set('path', e.target.value)} />
          <p className="text-[11px] text-muted-foreground">{t('enip.config.path_hint')}</p>
        </div>
        <div className="grid gap-2">
          <Label htmlFor="enip-timeout">{t('enip.config.timeout_ms')}</Label>
          <Input id="enip-timeout" type="number" value={str('timeout_ms')} placeholder="3000" onChange={(e) => num('timeout_ms', e.target.value)} />
        </div>
      </div>
      <div className="flex items-center justify-between rounded-md border p-3">
        <div>
          <Label>{t('enip.config.writes')}</Label>
          <p className="text-[11px] text-muted-foreground">{t('enip.config.writes_hint')}</p>
        </div>
        <Switch checked={value.writes_enabled === true} onCheckedChange={(v) => set('writes_enabled', v)} />
      </div>
    </div>
  );
}
