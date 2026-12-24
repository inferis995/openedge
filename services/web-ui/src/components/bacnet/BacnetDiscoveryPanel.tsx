import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { bacnetApi, type BacnetAlarm, type BacnetDevice, type BacnetObject, type BacnetTrendLog } from '@/api/bacnet';
import { DiscoveryDialog, PointTable, ScanPanel, SelectionBar, SourceList, SourceNote, SourceRow, TagCell } from '@/components/gateways/discovery';
import { scanRunning, shortTime, useNotice, withTags, type NoticeState, type PanelProps } from '@/components/gateways/discoveryState';
import { BellRing, Building2, Check, History } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { DataTablePagination } from '@/components/ui/data-table';
import { SearchInput } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { ErrorState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { TableCell, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { usePagination } from '@/hooks/useDataTable';
import { useOrgModules } from '@/hooks/useOrgModules';
import { useAuthStore } from '@/stores/useAuthStore';
import { BacnetSchedulesDialog } from './BacnetSchedulesDialog';
import { EquipmentSynopticDialog } from './EquipmentSynopticDialog';

// The BACnet network of a gateway: scan it, browse each device's points,
// make tags of them; the alarms its devices raised and their trend logs.
export function BacnetDiscoveryPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();

  const query = useQuery({
    queryKey: ['bacnet-devices', gatewayId],
    queryFn: () => bacnetApi.devices(gatewayId),
    enabled: open,
    // Fast while a scan runs, slow otherwise.
    refetchInterval: (q) => (open ? (scanRunning(q.state.data?.discovery?.status) ? 2000 : 30000) : false),
  });
  const alarms = useQuery({
    queryKey: ['bacnet-alarms', gatewayId],
    queryFn: () => bacnetApi.alarms(gatewayId),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const logs = useQuery({
    queryKey: ['bacnet-trendlogs', gatewayId],
    queryFn: () => bacnetApi.trendLogs(gatewayId),
    enabled: open,
    refetchInterval: open ? 30000 : false,
  });
  const devices = query.data?.devices ?? [];

  const scan = useMutation({
    mutationFn: () => bacnetApi.discover(gatewayId),
    onSuccess: () => { state.clear(); void query.refetch(); },
    onError: state.fail,
  });
  const importDevice = useMutation({
    mutationFn: (device: number) => bacnetApi.importTags(gatewayId, { devices: [device] }),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['bacnet-devices', gatewayId] });
      void qc.invalidateQueries({ queryKey: ['bacnet-objects', gatewayId] });
    },
    onError: state.fail,
  });

  return (
    <DiscoveryDialog title={t('bacnet.panel.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <Tabs defaultValue="devices">
        <TabsList>
          <TabsTrigger value="devices">{t('bacnet.panel.tab_devices')}</TabsTrigger>
          <TabsTrigger value="alarms">
            {t('bacnet.panel.tab_alarms')} {!!alarms.data?.length && <span className="font-normal text-muted-foreground">{alarms.data.length}</span>}
          </TabsTrigger>
          <TabsTrigger value="logs">{t('bacnet.panel.tab_logs')}</TabsTrigger>
        </TabsList>
        <TabsContent value="devices">
          <ScanPanel query={query} scan={query.data?.discovery} count={devices.length} icon={Building2}
            action={isAdmin && { label: t('bacnet.panel.scan'), run: () => scan.mutate(), pending: scan.isPending }}
            text={{
              summary: t('bacnet.panel.found', { count: devices.length, points: devices.reduce((n, d) => n + d.object_count, 0) }),
              never: t('bacnet.panel.never_scanned'), none: t('bacnet.panel.no_devices'), hint: t('bacnet.panel.scan_hint'),
              running: t('bacnet.panel.scanning'), failed: t('bacnet.panel.scan_error'),
            }}>
            <SourceList items={devices} idOf={(d) => String(d.device_instance)} search={t('bacnet.panel.search')}
              textOf={(d) => `${d.name} ${d.device_instance} ${d.vendor_name} ${d.model_name} ${d.address}`}>
              {(d, row) => (
                <DeviceRow gatewayId={gatewayId} device={d} {...row} state={state} canImport={isAdmin}
                  onImportAll={() => importDevice.mutate(d.device_instance)} importing={importDevice.isPending} />
              )}
            </SourceList>
          </ScanPanel>
        </TabsContent>
        <TabsContent value="alarms">
          <ScanPanel query={alarms} count={alarms.data?.length ?? 0} icon={BellRing}
            text={{ summary: t('bacnet.panel.alarms_open', { count: alarms.data?.length ?? 0 }), note: t('bacnet.panel.alarms_hint'), never: t('bacnet.panel.no_alarms'), hint: t('bacnet.panel.no_alarms_hint') }}>
            <AlarmTable alarms={alarms.data ?? []} />
          </ScanPanel>
        </TabsContent>
        <TabsContent value="logs">
          <ScanPanel query={logs} count={logs.data?.length ?? 0} icon={History}
            text={{ summary: t('bacnet.panel.logs', { count: logs.data?.length ?? 0 }), note: t('bacnet.panel.trend_hint'), never: t('bacnet.panel.no_trends'), hint: t('bacnet.panel.no_trends_hint') }}>
            <TrendLogTable logs={logs.data ?? []} />
          </ScanPanel>
        </TabsContent>
      </Tabs>
    </DiscoveryDialog>
  );
}

// The gateway's open BACnet alarms and where their acknowledgement stands in
// the device (acknowledging is done on the Alarms page, as for every alarm).
function AlarmTable({ alarms }: { alarms: BacnetAlarm[] }) {
  const { t, i18n } = useTranslation();
  const pager = usePagination(alarms);
  const ack = (a: BacnetAlarm) => {
    if (!a.ack_required) return <span className="text-muted-foreground">{t('bacnet.panel.ack_not_required')}</span>;
    if (a.acked_in_device) return t('bacnet.panel.ack_device');
    if (a.device_ack_error) return <span className="text-status-critical">{t('bacnet.panel.ack_error', { error: a.device_ack_error })}</span>;
    return t('bacnet.panel.ack_pending');
  };
  return (
    <div>
      <PointTable heads={[
        { label: t('bacnet.panel.col_state') }, { label: t('bacnet.panel.col_alarm') }, { label: t('bacnet.panel.col_since') }, { label: t('bacnet.panel.col_ack') },
      ]}>
        {pager.visible.map((a) => (
          <TableRow key={a.alarm_event_id}>
            <TableCell>
              <StatusBadge tone={a.severity === 'critical' ? 'critical' : 'warning'}>
                {t(`bacnet.event.${a.event_state.replace(/-/g, '_')}`, { defaultValue: a.event_state })}
              </StatusBadge>
            </TableCell>
            <TableCell>
              <div>
                <span className="font-medium">{a.message}</span>
                <span className="block font-mono text-xs text-muted-foreground">{a.code}</span>
              </div>
            </TableCell>
            <TableCell className="whitespace-nowrap">{shortTime(a.trigger_time, i18n.language)}</TableCell>
            <TableCell>{ack(a)}</TableCell>
          </TableRow>
        ))}
      </PointTable>
      <DataTablePagination {...pager} />
    </div>
  );
}

// The controllers' trend logs, the tag each fills and the last recovery of
// a hole in the history.
function TrendLogTable({ logs }: { logs: BacnetTrendLog[] }) {
  const { t, i18n } = useTranslation();
  const pager = usePagination(logs);
  const when = (s: string | null) => shortTime(s, i18n.language);
  const recovery = (l: BacnetTrendLog) => {
    if (l.error) return <span className="text-status-critical">{l.error}</span>;
    if (!l.recovered_at) return <span className="text-muted-foreground">—</span>;
    if (l.recovered === 0) return t('bacnet.panel.trend_none');
    return (
      <div>
        {t('bacnet.panel.trend_recovered', { count: l.recovered })}
        <span className="block text-xs text-muted-foreground">{t('bacnet.panel.trend_span', { from: when(l.recovered_from), to: when(l.recovered_to) })}</span>
      </div>
    );
  };
  return (
    <div>
      <PointTable heads={[
        { label: t('bacnet.panel.col_log') }, { label: t('bacnet.panel.col_logged') }, { label: t('bacnet.panel.col_fills') }, { label: t('bacnet.panel.col_recovery') },
      ]}>
        {pager.visible.map((l) => (
          <TableRow key={`${l.device}-${l.instance}`}>
            <TableCell>
              <div>
                <span className="font-medium">{l.name}</span>
                <span className="block font-mono text-xs text-muted-foreground">{l.device}/TL:{l.instance}</span>
              </div>
            </TableCell>
            <TableCell className="font-mono text-muted-foreground">{l.logged}</TableCell>
            <TableCell>{l.tag_alias ?? <span className="text-muted-foreground">{t('bacnet.panel.trend_no_tag')}</span>}</TableCell>
            <TableCell>{recovery(l)}</TableCell>
          </TableRow>
        ))}
      </PointTable>
      <DataTablePagination {...pager} />
    </div>
  );
}

interface RowProps {
  gatewayId: number;
  device: BacnetDevice;
  open: boolean;
  onToggle: () => void;
  onImportAll: () => void;
  importing: boolean;
  canImport: boolean;
  state: NoticeState;
}

function DeviceRow({ gatewayId, device, open, onToggle, onImportAll, importing, canImport, state }: RowProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [filter, setFilter] = useState('');
  const [selected, setSelected] = useState<Record<string, boolean>>({});
  const [dialog, setDialog] = useState<'schedules' | 'equipment' | null>(null);
  // Schedules and equipment templates are the Edifici/BMS pack's modules:
  // switched off for the organization, their buttons are not offered.
  const { user } = useAuthStore();
  const orgModules = useOrgModules(user?.org_id);
  const moduleOn = (key: string) => !orgModules || orgModules.has(key);
  const name = device.name || t('bacnet.panel.device', { instance: device.device_instance });

  const query = useQuery({
    queryKey: ['bacnet-objects', gatewayId, device.device_instance],
    queryFn: () => bacnetApi.objects(gatewayId, device.device_instance),
    enabled: open,
  });
  const objects = useMemo(() => query.data ?? [], [query.data]);
  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return objects;
    return objects.filter((o) => `${o.name} ${o.description} ${o.code}`.toLowerCase().includes(q));
  }, [objects, filter]);
  const pager = usePagination(shown);
  const picked = objects.filter((o) => selected[o.code] && !o.imported);
  const free = shown.filter((o) => !o.imported);
  const allPicked = free.length > 0 && free.every((o) => selected[o.code]);

  const importSelected = useMutation({
    mutationFn: (list: BacnetObject[]) => bacnetApi.importTags(gatewayId, {
      points: list.map((o) => ({ device: device.device_instance, type: o.type, instance: o.object_instance })),
    }),
    onSuccess: (r) => {
      setSelected({});
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['bacnet-objects', gatewayId] });
      void qc.invalidateQueries({ queryKey: ['bacnet-devices', gatewayId] });
    },
    onError: state.fail,
  });

  return (
    <>
      <SourceRow name={name} open={open} onToggle={onToggle} error={device.error}
        detail={[`#${device.device_instance}`, device.vendor_name, device.model_name, device.address].filter(Boolean).join(', ')}
        count={withTags(t('bacnet.panel.points', { count: device.object_count }), device.imported, t)}
        actions={canImport && (
          <>
            <Button size="sm" variant="outline" disabled={importing || device.object_count === 0} onClick={onImportAll}>{t('bacnet.panel.import_all')}</Button>
            <MoreActions label={t('coreTables.more_actions', { name })} actions={[
              moduleOn('schedules') && { id: 'schedules', label: t('bacnet.panel.schedules'), onSelect: () => setDialog('schedules') },
              moduleOn('equipment') && {
                id: 'equipment', label: device.imported === 0 ? t('bacnet.panel.synoptic_needs_tags') : t('bacnet.panel.create_synoptic'),
                disabled: device.imported === 0, onSelect: () => setDialog('equipment'),
              },
            ]} />
          </>
        )}>
        {query.isLoading ? <SourceNote>{t('bacnet.panel.reading_points')}</SourceNote>
          : query.error ? <div className="p-4"><ErrorState error={query.error} onRetry={() => void query.refetch()} /></div>
            : objects.length === 0 ? <SourceNote>{t('bacnet.panel.no_points')}</SourceNote> : (
              <>
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2 py-3 pl-11 pr-4 max-sm:pl-4">
                  <SearchInput value={filter} onValueChange={(v) => { setFilter(v); pager.setPage(0); }} placeholder={t('bacnet.panel.filter')} className="sm:w-80" />
                  {canImport && free.length > 0 && (
                    <label className="inline-flex items-center gap-2 text-sm max-sm:min-h-9">
                      <Checkbox checked={allPicked} onCheckedChange={(v) => setSelected((s) => ({ ...s, ...Object.fromEntries(free.map((o) => [o.code, v])) }))} />
                      {t('bacnet.panel.select_all', { count: free.length })}
                    </label>
                  )}
                </div>
                {shown.length === 0 ? <SourceNote>{t('empty.no_match')}</SourceNote> : (
                  <PointTable nested heads={[
                    { label: t('bacnet.panel.col_name') }, { label: t('bacnet.panel.col_description') }, { label: t('bacnet.panel.col_point') },
                    { label: t('bacnet.panel.col_unit') }, { label: t('bacnet.panel.col_type') }, { label: t('gatewaysPage.scan.is_tag'), silent: true },
                  ]}>
                    {pager.visible.map((o) => (
                      <TableRow key={o.code} data-state={selected[o.code] && !o.imported ? 'selected' : undefined}>
                        <TableCell>
                          <label className="inline-flex items-center gap-3 font-medium max-sm:min-h-9">
                            <Checkbox aria-label={o.code} disabled={o.imported || !canImport} checked={o.imported || !!selected[o.code]}
                              onCheckedChange={(v) => setSelected((s) => ({ ...s, [o.code]: v }))} />
                            <span className="break-all">{o.name}</span>
                          </label>
                        </TableCell>
                        <TableCell className="text-muted-foreground">{o.description}</TableCell>
                        <TableCell className="whitespace-nowrap font-mono text-muted-foreground">{o.code}</TableCell>
                        <TableCell className="max-sm:hidden!">{o.unit_symbol}</TableCell>
                        <TableCell className="text-muted-foreground max-sm:hidden!">{o.data_type}</TableCell>
                        <TableCell className="text-right max-sm:empty:hidden!">
                          {o.imported && <TagCell imported can={false} busy={false} onMake={() => {}} name={o.name} />}
                        </TableCell>
                      </TableRow>
                    ))}
                  </PointTable>
                )}
                <div className="px-3"><DataTablePagination {...pager} /></div>
                {canImport && picked.length > 0 && (
                  <SelectionBar className="sticky -bottom-5 z-10 pl-11! pr-4! max-sm:-bottom-4 max-sm:pl-4!"
                    label={<span className="inline-flex items-center gap-1.5"><Check size={16} aria-hidden /> {t('bacnet.panel.selected', { count: picked.length })}</span>}>
                    <Button size="sm" variant="ghost" onClick={() => setSelected({})}>{t('bacnet.panel.clear_selection')}</Button>
                    <Button size="sm" disabled={importSelected.isPending} onClick={() => importSelected.mutate(picked)}>{t('bacnet.panel.import_selected', { count: picked.length })}</Button>
                  </SelectionBar>
                )}
              </>
            )}
      </SourceRow>
      {dialog === 'schedules' && (
        <BacnetSchedulesDialog gatewayId={gatewayId} device={device.device_instance} deviceName={name} open onClose={() => setDialog(null)} />
      )}
      {dialog === 'equipment' && (
        <EquipmentSynopticDialog gatewayId={gatewayId} prefix={`${device.device_instance}/`} defaultName={name} open onClose={() => setDialog(null)} />
      )}
    </>
  );
}
