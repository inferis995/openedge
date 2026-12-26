import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { lorawanApi, type ImportField, type LoRaWANDevice } from '@/api/lorawan';
import { DiscoveryDialog, PointTable, Reading, ScanPanel, SelectionBar, SourceList, SourceNote, SourceRow, TagCell } from '@/components/gateways/discovery';
import { numeric, useNotice, withTags, type PanelProps } from '@/components/gateways/discoveryState';
import { RadioTower } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { TableCell, TableRow } from '@/components/ui/table';
import { timeAgo } from '@/lib/relativeTime';
import { errorMessage } from '@/lib/waterForm';
import { TAG_DATA_TYPES } from '@/types';

type FieldChoice = Omit<ImportField, 'name'> & { selected: boolean };

/** The name of a field about the radio, which every device has whatever it measures. */
const radioField = (field: string) => (field.startsWith('@') ? field.slice(1) : null);
/** What the device measures first. */
const fieldsOf = (dev: LoRaWANDevice) => Object.keys(dev.available_fields).sort((a, b) => Number(a.startsWith('@')) - Number(b.startsWith('@')) || a.localeCompare(b));

const isTag = (dev: LoRaWANDevice, field: string) => dev.existing_tags.includes(`${dev.device_id}/${field}`);

// The devices a LoRaWAN network server passed on: the fields of their last
// uplink, those to make tags of, a downlink to one.
export function LoRaWANDevicesPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const state = useNotice();
  // Only what the person changed: the rest is proposed from the device, so a
  // field that shows up in a later uplink is proposed too.
  const [changed, setChanged] = useState<Record<string, Record<string, Partial<FieldChoice>>>>({});
  const [downlinkTo, setDownlinkTo] = useState<LoRaWANDevice | null>(null);

  const query = useQuery({
    queryKey: ['lorawan-devices', gatewayId],
    queryFn: () => lorawanApi.listDevices(gatewayId),
    enabled: open,
    refetchInterval: open ? 15000 : false,
  });
  const devices = query.data ?? [];

  const choice = (dev: LoRaWANDevice, field: string): FieldChoice => {
    const c = {
      selected: !radioField(field), alias: `${dev.device_id} ${radioField(field) ?? field}`, data_type: dev.field_types[field] ?? 'REAL', historize: true,
      ...changed[dev.device_id]?.[field],
    };
    return isTag(dev, field) ? { ...c, selected: false } : c;
  };
  const change = (dev: LoRaWANDevice, field: string, patch: Partial<FieldChoice>) =>
    setChanged((s) => ({ ...s, [dev.device_id]: { ...s[dev.device_id], [field]: { ...s[dev.device_id]?.[field], ...patch } } }));
  const picked = devices.map((dev) => ({
    device_id: dev.device_id,
    fields: fieldsOf(dev).map((name) => ({ name, ...choice(dev, name) })).filter((f) => f.selected)
      .map(({ name, alias, data_type, historize }): ImportField => ({ name, alias, data_type, historize })),
  })).filter((d) => d.fields.length > 0);
  const total = picked.reduce((n, d) => n + d.fields.length, 0);

  const importTags = useMutation({
    mutationFn: () => lorawanApi.importTags(gatewayId, picked),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['tags'] });
      void qc.invalidateQueries({ queryKey: ['lorawan-devices', gatewayId] });
    },
    onError: state.fail,
  });

  return (
    <DiscoveryDialog title={t('lorawan.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}
      footer={devices.length > 0 && (
        <SelectionBar label={total > 0 ? t('lorawan.selected_count', { count: total }) : t('lorawan.none_selected')}>
          <Button onClick={() => { state.clear(); importTags.mutate(); }} disabled={total === 0 || importTags.isPending}>
            {total > 0 ? t('lorawan.import_n', { count: total }) : t('lorawan.import_selected')}
          </Button>
        </SelectionBar>
      )}>
      <ScanPanel query={query} count={devices.length} icon={RadioTower}
        text={{ summary: t('lorawan.devices', { count: devices.length }), note: t('lorawan.subtitle'), never: t('lorawan.empty_title'), hint: t('lorawan.empty_desc') }}>
        <SourceList items={devices} idOf={(d) => d.device_id} textOf={(d) => `${d.device_id} ${d.dev_eui}`} search={t('lorawan.search')} initiallyOpen>
          {(dev, row) => {
            const fields = fieldsOf(dev);
            return (
              <SourceRow {...row} name={dev.device_id} code
                detail={[dev.dev_eui && `DevEUI ${dev.dev_eui}`, t('lorawan.uplinks', { count: dev.uplink_count }),
                  t('lorawan.last_seen', { time: timeAgo(new Date(dev.last_seen).getTime(), i18n.language) })].filter(Boolean).join(', ')}
                state={<Signal rssi={dev.last_rssi} snr={dev.last_snr} />}
                count={withTags(t('lorawan.fields_count', { count: fields.length }), dev.existing_tags.length, t)}
                actions={<Button variant="outline" size="sm" onClick={() => setDownlinkTo(dev)}>{t('lorawan.send_downlink')}</Button>}>
                {fields.length === 0 ? <SourceNote>{t('lorawan.no_fields')}</SourceNote> : (
                  <PointTable nested heads={[
                    { label: t('lorawan.col_field') }, { label: t('lorawan.col_last_value'), right: true }, { label: t('lorawan.col_alias') },
                    { label: t('lorawan.col_type') }, { label: t('lorawan.col_historize') },
                  ]}>
                    {fields.map((field) => {
                      const c = choice(dev, field);
                      const done = isTag(dev, field);
                      const at = `${dev.device_id}/${field}`;
                      return (
                        <TableRow key={field}>
                          <TableCell>
                            <label className="inline-flex items-center gap-3 font-mono max-sm:min-h-9">
                              <Checkbox checked={c.selected || done} disabled={done} onCheckedChange={(v) => change(dev, field, { selected: v })} />
                              <span>
                                {field}
                                {radioField(field) && <span className="block font-sans text-xs text-muted-foreground">{t(`lorawan.radio.${radioField(field)}`)}</span>}
                              </span>
                            </label>
                          </TableCell>
                          <TableCell className="text-right"><Reading value={numeric(dev.available_fields[field])} /></TableCell>
                          {done ? (
                            <TableCell colSpan={3} className="max-sm:justify-end!"><TagCell imported can={false} busy={false} onMake={() => {}} name={at} /></TableCell>
                          ) : (
                            <>
                              <TableCell>
                                <Input value={c.alias} onChange={(e) => change(dev, field, { alias: e.target.value })} disabled={!c.selected}
                                  aria-label={t('lorawan.alias_of', { field: at })} className="-my-1 min-w-52 max-sm:min-w-0" />
                              </TableCell>
                              <TableCell>
                                <NativeSelect value={c.data_type} onChange={(e) => change(dev, field, { data_type: e.target.value as ImportField['data_type'] })}
                                  disabled={!c.selected} aria-label={t('lorawan.type_of', { field: at })} className="-my-1 w-28">
                                  {TAG_DATA_TYPES.map((x) => <option key={x} value={x}>{x}</option>)}
                                </NativeSelect>
                              </TableCell>
                              <TableCell>
                                <Switch checked={c.historize} onCheckedChange={(v) => change(dev, field, { historize: v })} disabled={!c.selected}
                                  aria-label={t('lorawan.historize_of', { field: at })} />
                              </TableCell>
                            </>
                          )}
                        </TableRow>
                      );
                    })}
                  </PointTable>
                )}
              </SourceRow>
            );
          }}
        </SourceList>
      </ScanPanel>
      {downlinkTo && (
        <DownlinkDialog gatewayId={gatewayId} device={downlinkTo} onClose={() => setDownlinkTo(null)}
          onSent={() => { state.say(t('lorawan.downlink_queued', { device: downlinkTo.device_id })); setDownlinkTo(null); }} />
      )}
    </DiscoveryDialog>
  );
}

// A signal a device can be heard with is normal; a weak one is worth a look.
function Signal({ rssi, snr }: { rssi: number | null; snr: number | null }) {
  const { t, i18n } = useTranslation();
  if (rssi === null) return null;
  const text = `${rssi} dBm${snr !== null ? `, SNR ${snr.toLocaleString(i18n.language, { maximumFractionDigits: 1 })} dB` : ''}`;
  return (
    <span className="text-sm text-muted-foreground max-sm:text-xs" title={text}>
      {rssi > -100 ? text : <StatusBadge tone="warning">{t('lorawan.weak_signal', { rssi })}</StatusBadge>}
    </span>
  );
}

function DownlinkDialog({ gatewayId, device, onClose, onSent }: { gatewayId: number; device: LoRaWANDevice; onClose: () => void; onSent: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  const [payload, setPayload] = useState('');
  const [fPort, setFPort] = useState(1);
  const [confirmed, setConfirmed] = useState(false);
  const send = useMutation({
    mutationFn: () => lorawanApi.sendDownlink(gatewayId, {
      device_id: device.device_id, dev_eui: device.dev_eui, f_port: fPort, payload_hex: payload, confirmed,
    }),
    onSuccess: onSent,
  });
  return (
    <Dialog open onOpenChange={(v) => !v && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('lorawan.downlink_title', { device: device.device_id })}</DialogTitle>
          <DialogDescription>{t('lorawan.downlink_note')}</DialogDescription>
        </DialogHeader>
        <div className="grid grid-cols-[minmax(0,1fr)_7rem] gap-4">
          <Field label={t('lorawan.payload')} htmlFor={`${id}p`} hint={t('lorawan.payload_help')}>
            <Input id={`${id}p`} value={payload} onChange={(e) => setPayload(e.target.value.replace(/[^0-9a-fA-F\s]/g, ''))} placeholder="01 02 FF" className="font-mono" />
          </Field>
          <Field label="FPort" htmlFor={`${id}f`} hint={device.last_f_port !== null ? t('lorawan.last_fport', { port: device.last_f_port }) : undefined}>
            <Input id={`${id}f`} type="number" min={1} max={223} value={fPort} onChange={(e) => setFPort(parseInt(e.target.value) || 1)} />
          </Field>
          <div className="col-span-2 flex items-center justify-between gap-4 border-t pt-4">
            <div>
              <Label htmlFor={`${id}c`}>{t('lorawan.confirmed')}</Label>
              <p className="text-xs text-muted-foreground">{t('lorawan.confirmed_hint')}</p>
            </div>
            <Switch id={`${id}c`} checked={confirmed} onCheckedChange={setConfirmed} />
          </div>
        </div>
        {send.error && <FormError>{errorMessage(send.error)}</FormError>}
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
          <Button disabled={!payload.trim() || send.isPending} onClick={() => send.mutate()}>{t('lorawan.send')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
