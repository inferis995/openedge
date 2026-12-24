import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { bacnetApi, BacnetAlarm, BacnetDevice, BacnetObject, BacnetTrendLog } from '@/api/bacnet';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Badge } from '@/components/ui/badge';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Building2, CalendarDays, ChevronDown, ChevronRight, Download, LayoutTemplate, RefreshCw, Search } from '@/components/icons';
import { useTranslation } from 'react-i18next';
import { useAuthStore } from '@/stores/useAuthStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { EquipmentSynopticDialog } from './EquipmentSynopticDialog';
import { BacnetSchedulesDialog } from './BacnetSchedulesDialog';

interface Props {
  gatewayId: number;
  gatewayName: string;
  open: boolean;
  onClose: () => void;
}

// The BACnet network of a gateway: scan it, browse each device's points,
// make tags of them.
export function BacnetDiscoveryPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const { isAdmin } = useAuthStore();
  const [expanded, setExpanded] = useState<number | null>(null);
  const [message, setMessage] = useState<string | null>(null);

  const { data, isLoading, refetch } = useQuery({
    queryKey: ['bacnet-devices', gatewayId],
    queryFn: () => bacnetApi.devices(gatewayId),
    enabled: open,
    // Fast while a scan runs, slow otherwise.
    refetchInterval: (q) => {
      const s = q.state.data?.discovery?.status;
      return open ? (s === 'requested' || s === 'running' ? 2000 : 30000) : false;
    },
  });
  const discovery = data?.discovery;
  const devices = data?.devices ?? [];
  const scanning = discovery?.status === 'requested' || discovery?.status === 'running';

  const scan = useMutation({
    mutationFn: () => bacnetApi.discover(gatewayId),
    onSuccess: () => { setMessage(null); void refetch(); },
    onError: (e: unknown) => setMessage(errorText(e)),
  });

  const importDevice = useMutation({
    mutationFn: (device: number) => bacnetApi.importTags(gatewayId, { devices: [device] }),
    onSuccess: (r) => {
      setMessage(t('bacnet.panel.imported', { created: r.created, skipped: r.skipped }));
      void qc.invalidateQueries({ queryKey: ['bacnet-devices', gatewayId] });
      void qc.invalidateQueries({ queryKey: ['bacnet-objects', gatewayId] });
    },
    onError: (e: unknown) => setMessage(errorText(e)),
  });

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Building2 size={18} /> {t('bacnet.panel.title', { name: gatewayName })}
          </DialogTitle>
        </DialogHeader>

        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <div className="text-muted-foreground">
            {!discovery && t('bacnet.panel.never_scanned')}
            {discovery && scanning && (
              <span className="flex items-center gap-2"><RefreshCw size={16} className="animate-spin" /> {t('bacnet.panel.scanning')}</span>
            )}
            {discovery?.status === 'done' && t('bacnet.panel.scan_done', { devices: discovery.devices, objects: discovery.objects })}
            {discovery?.status === 'error' && (
              <span className="text-destructive">{t('bacnet.panel.scan_error', { error: discovery.error ?? '' })}</span>
            )}
          </div>
          <div className="flex gap-2">
            <Button variant="ghost" size="sm" onClick={() => void refetch()} disabled={isLoading}>
              <RefreshCw size={16} />
            </Button>
            {isAdmin() && (
              <Button size="sm" onClick={() => scan.mutate()} disabled={scan.isPending || scanning}>
                <Search size={16} /> {t('bacnet.panel.scan')}
              </Button>
            )}
          </div>
        </div>
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}

        {devices.length === 0 && !isLoading && (
          <p className="text-sm text-muted-foreground py-6 text-center">{t('bacnet.panel.no_devices')}</p>
        )}

        <AlarmsList gatewayId={gatewayId} open={open} />
        <TrendLogsList gatewayId={gatewayId} open={open} />

        <div className="divide-y rounded-md border">
          {devices.map((d) => (
            <DeviceRow
              key={d.device_instance}
              gatewayId={gatewayId}
              device={d}
              open={expanded === d.device_instance}
              onToggle={() => setExpanded(expanded === d.device_instance ? null : d.device_instance)}
              onImportAll={() => importDevice.mutate(d.device_instance)}
              importing={importDevice.isPending}
              canImport={isAdmin()}
              onMessage={setMessage}
            />
          ))}
        </div>
      </DialogContent>
    </Dialog>
  );
}

// The gateway's open BACnet alarms and where their acknowledgement stands in
// the device (acknowledging is done on the Alarms page, as for every alarm).
function AlarmsList({ gatewayId, open }: { gatewayId: number; open: boolean }) {
  const { t } = useTranslation();
  const { data: alarms = [] } = useQuery({
    queryKey: ['bacnet-alarms', gatewayId],
    queryFn: () => bacnetApi.alarms(gatewayId),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const ackText = (a: BacnetAlarm) => {
    if (!a.ack_required) return t('bacnet.panel.ack_not_required');
    if (a.acked_in_device) return t('bacnet.panel.ack_device');
    if (a.device_ack_error) return t('bacnet.panel.ack_error', { error: a.device_ack_error });
    return t('bacnet.panel.ack_pending');
  };
  return (
    <div className="rounded-md border p-3 space-y-2">
      <div className="text-sm font-medium">{t('bacnet.panel.alarms_title')}</div>
      {alarms.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t('bacnet.panel.no_alarms')}</p>
      ) : (
        <ul className="space-y-1 text-xs">
          {alarms.map((a) => (
            <li key={a.alarm_event_id} className="flex flex-wrap items-center gap-2">
              <Badge variant={a.severity === 'critical' ? 'destructive' : 'outline'}>{a.event_state}</Badge>
              <span className="font-mono">{a.code}</span>
              <span className="flex-1 min-w-0 truncate">{a.message}</span>
              <span className="text-muted-foreground">{ackText(a)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

// The controllers' trend logs, the tag each fills and the last recovery of
// a hole in the history.
function TrendLogsList({ gatewayId, open }: { gatewayId: number; open: boolean }) {
  const { t } = useTranslation();
  const { data: logs = [] } = useQuery({
    queryKey: ['bacnet-trendlogs', gatewayId],
    queryFn: () => bacnetApi.trendLogs(gatewayId),
    enabled: open,
    refetchInterval: open ? 30000 : false,
  });
  const when = (s: string | null) => (s ? new Date(s).toLocaleString() : '—');
  const recovery = (l: BacnetTrendLog) => {
    if (l.error) return <span className="text-destructive">{l.error}</span>;
    if (!l.recovered_at) return null;
    if (l.recovered === 0) return t('bacnet.panel.trend_none');
    return t('bacnet.panel.trend_recovered', { count: l.recovered, from: when(l.recovered_from), to: when(l.recovered_to) });
  };
  return (
    <div className="rounded-md border p-3 space-y-2">
      <div className="text-sm font-medium">{t('bacnet.panel.trend_title')}</div>
      <p className="text-xs text-muted-foreground">{t('bacnet.panel.trend_hint')}</p>
      {logs.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t('bacnet.panel.no_trends')}</p>
      ) : (
        <ul className="space-y-1 text-xs">
          {logs.map((l) => (
            <li key={`${l.device}-${l.instance}`} className="flex flex-wrap items-center gap-2">
              <span className="font-mono">{l.device}/TL:{l.instance}</span>
              <span>{l.name}</span>
              <span className="font-mono text-muted-foreground">{l.logged}</span>
              <Badge variant="outline">{l.tag_alias ? t('bacnet.panel.trend_tag', { tag: l.tag_alias }) : t('bacnet.panel.trend_no_tag')}</Badge>
              <span className="text-muted-foreground">{recovery(l)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}

function errorText(e: unknown): string {
  const r = (e as { response?: { data?: { error?: string } } })?.response?.data?.error;
  return r ?? String(e);
}

interface RowProps {
  gatewayId: number;
  device: BacnetDevice;
  open: boolean;
  onToggle: () => void;
  onImportAll: () => void;
  importing: boolean;
  canImport: boolean;
  onMessage: (m: string) => void;
}

function DeviceRow({ gatewayId, device, open, onToggle, onImportAll, importing, canImport, onMessage }: RowProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [filter, setFilter] = useState('');
  const [selected, setSelected] = useState<Record<string, boolean>>({});
  const [equipmentOpen, setEquipmentOpen] = useState(false);
  const [schedulesOpen, setSchedulesOpen] = useState(false);
  // Schedules and equipment templates are the Edifici/BMS pack's modules:
  // switched off for the organization, their buttons are not offered.
  const { user } = useAuthStore();
  const orgModules = useOrgModules(user?.org_id);
  const moduleOn = (key: string) => !orgModules || orgModules.has(key);

  const { data: objects = [], isLoading } = useQuery({
    queryKey: ['bacnet-objects', gatewayId, device.device_instance],
    queryFn: () => bacnetApi.objects(gatewayId, device.device_instance),
    enabled: open,
  });

  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return objects;
    return objects.filter((o) => `${o.name} ${o.description} ${o.code}`.toLowerCase().includes(q));
  }, [objects, filter]);

  const picked = objects.filter((o) => selected[o.code] && !o.imported);

  const importSelected = useMutation({
    mutationFn: (list: BacnetObject[]) => bacnetApi.importTags(gatewayId, {
      points: list.map((o) => ({ device: device.device_instance, type: o.type, instance: o.object_instance })),
    }),
    onSuccess: (r) => {
      setSelected({});
      onMessage(t('bacnet.panel.imported', { created: r.created, skipped: r.skipped }));
      void qc.invalidateQueries({ queryKey: ['bacnet-objects', gatewayId] });
      void qc.invalidateQueries({ queryKey: ['bacnet-devices', gatewayId] });
    },
    onError: (e: unknown) => onMessage(errorText(e)),
  });

  return (
    <div>
      <button type="button" className="w-full flex items-center gap-3 p-3 text-left hover:bg-muted/40" onClick={onToggle}>
        {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
        <div className="flex-1 min-w-0">
          <div className="font-medium truncate">
            {device.name || t('bacnet.panel.device', { instance: device.device_instance })}
            <span className="ml-2 text-xs text-muted-foreground font-mono">#{device.device_instance}</span>
          </div>
          <div className="text-xs text-muted-foreground truncate">
            {[device.vendor_name, device.model_name, device.address].filter(Boolean).join(' · ')}
          </div>
          {device.error && <div className="text-xs text-destructive">{device.error}</div>}
        </div>
        <Badge variant="muted">{t('bacnet.panel.points', { count: device.object_count })}</Badge>
        {device.imported > 0 && <Badge variant="outline">{t('bacnet.panel.as_tags', { count: device.imported })}</Badge>}
      </button>
      {open && (
        <div className="p-3 pt-0 space-y-2">
          <div className="flex flex-wrap gap-2 items-center">
            <Input className="h-8 max-w-xs" placeholder={t('bacnet.panel.filter')} value={filter} onChange={(e) => setFilter(e.target.value)} />
            {canImport && (
              <>
                <Button size="sm" variant="outline" disabled={picked.length === 0 || importSelected.isPending}
                  onClick={() => importSelected.mutate(picked)}>
                  <Download size={16} /> {t('bacnet.panel.import_selected', { count: picked.length })}
                </Button>
                <Button size="sm" variant="outline" disabled={importing || device.object_count === 0} onClick={onImportAll}>
                  <Download size={16} /> {t('bacnet.panel.import_all')}
                </Button>
                {moduleOn('schedules') && (
                  <Button size="sm" variant="outline" onClick={() => setSchedulesOpen(true)}>
                    <CalendarDays size={16} /> {t('bacnet.panel.schedules')}
                  </Button>
                )}
                {moduleOn('equipment') && (
                  <Button size="sm" variant="outline" disabled={device.imported === 0} title={device.imported === 0 ? t('bacnet.panel.synoptic_needs_tags') : undefined}
                    onClick={() => setEquipmentOpen(true)}>
                    <LayoutTemplate size={16} /> {t('bacnet.panel.create_synoptic')}
                  </Button>
                )}
              </>
            )}
          </div>
          {schedulesOpen && (
            <BacnetSchedulesDialog gatewayId={gatewayId} device={device.device_instance}
              deviceName={device.name || `Device ${device.device_instance}`} open onClose={() => setSchedulesOpen(false)} />
          )}
          {equipmentOpen && (
            <EquipmentSynopticDialog gatewayId={gatewayId} prefix={`${device.device_instance}/`}
              defaultName={device.name || `Device ${device.device_instance}`} open onClose={() => setEquipmentOpen(false)} />
          )}
          {isLoading ? (
            <p className="text-xs text-muted-foreground">{t('common.loading', { defaultValue: '…' })}</p>
          ) : (
            <div className="max-h-80 overflow-y-auto rounded border">
              <table className="w-full text-xs">
                <thead className="bg-muted/50 sticky top-0">
                  <tr className="text-left">
                    <th className="p-2 w-8"></th>
                    <th className="p-2">{t('bacnet.panel.col_point')}</th>
                    <th className="p-2">{t('bacnet.panel.col_name')}</th>
                    <th className="p-2">{t('bacnet.panel.col_description')}</th>
                    <th className="p-2">{t('bacnet.panel.col_unit')}</th>
                    <th className="p-2">{t('bacnet.panel.col_type')}</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((o) => (
                    <tr key={o.code} className="border-t">
                      <td className="p-2">
                        <input type="checkbox" aria-label={o.code} disabled={o.imported || !canImport}
                          checked={o.imported || !!selected[o.code]}
                          onChange={(e) => setSelected({ ...selected, [o.code]: e.target.checked })} />
                      </td>
                      <td className="p-2 font-mono whitespace-nowrap">{o.code}</td>
                      <td className="p-2">{o.name}</td>
                      <td className="p-2 text-muted-foreground">{o.description}</td>
                      <td className="p-2">{o.unit_symbol}</td>
                      <td className="p-2">{o.data_type}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
