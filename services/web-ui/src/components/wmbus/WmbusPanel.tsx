import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { wmbusApi, type WmbusMeter } from '@/api/wmbus';
import { DiscoveryDialog, ScanPanel, SourceList, SourceRow } from '@/components/gateways/discovery';
import { useNotice, withTags, type PanelProps } from '@/components/gateways/discoveryState';
import { AlertTriangle, RadioTower } from '@/components/icons';
import { MeterRecords } from '@/components/mbus/MeterRecords';
import { mediumName } from '@/components/mbus/meterNames';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import { confirmAction } from '@/lib/confirm';
import { timeAgo } from '@/lib/relativeTime';
import { normalizeWmbusKey } from '@/lib/wmbusConfig';
import { useAuthStore } from '@/stores/useAuthStore';

// The meters a wireless M-Bus stick hears: their identity and signal,
// whether they are encrypted and decrypt, their keys, import of records.
export function WmbusPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();

  const query = useQuery({
    queryKey: ['wmbus-meters', gatewayId],
    queryFn: () => wmbusApi.meters(gatewayId),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const meters = query.data?.meters ?? [];
  const keysStorable = query.data?.keys_storable ?? false;
  const invalidate = () => void qc.invalidateQueries({ queryKey: ['wmbus-meters', gatewayId] });

  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof wmbusApi.importTags>[1]) => wmbusApi.importTags(gatewayId, body),
    onSuccess: (r) => { state.imported(r); invalidate(); },
    onError: state.fail,
  });
  const setKey = useMutation({
    mutationFn: ({ meter, key }: { meter: string; key: string | null }) =>
      key === null ? wmbusApi.deleteKey(gatewayId, meter) : wmbusApi.setKey(gatewayId, meter, key),
    onSuccess: (_r, v) => {
      state.say(v.key === null ? t('wmbus.panel.key_deleted', { meter: v.meter }) : t('wmbus.panel.key_saved', { meter: v.meter }));
      invalidate();
    },
    onError: state.fail,
  });
  const busy = importTags.isPending || setKey.isPending;

  return (
    <DiscoveryDialog title={t('wmbus.panel.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <div className="space-y-4">
        {query.data && !keysStorable && (
          <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{t('wmbus.panel.no_encryption_key')}</AlertDescription></Alert>
        )}
        <ScanPanel query={query} count={meters.length} icon={RadioTower}
          text={{ summary: t('wmbus.panel.meters', { count: meters.length }), note: t('wmbus.panel.hint'), never: t('wmbus.panel.no_meters'), hint: t('wmbus.panel.empty_hint') }}>
          <SourceList items={meters} idOf={(m) => m.id} search={t('mbus.panel.search')}
            textOf={(m) => `${m.id} ${m.manufacturer} ${mediumName(m.medium_name, t)}`}>
            {(m, row) => {
              const records = m.records ?? [];
              return (
                <SourceRow {...row} name={m.id} code error={m.error}
                  detail={[mediumName(m.medium_name, t), m.manufacturer, m.rssi_dbm !== null && `${m.rssi_dbm} dBm`,
                    t('wmbus.panel.seen', { count: m.telegrams, at: timeAgo(new Date(m.last_seen).getTime(), i18n.language) })].filter(Boolean).join(', ')}
                  state={<KeyState meter={m} />}
                  count={records.length > 0 && withTags(t('mbus.panel.values', { count: records.length }), m.imported.length, t)}
                  actions={isAdmin && records.length > 0 && (
                    <Button size="sm" variant="outline" onClick={() => importTags.mutate({ meters: [m.id] })} disabled={busy}>{t('mbus.panel.import_meter')}</Button>
                  )}>
                  {isAdmin && m.encrypted && (
                    <KeyForm meter={m} storable={keysStorable} busy={busy} onKey={(key) => setKey.mutate({ meter: m.id, key })} />
                  )}
                  {(records.length > 0 || !m.encrypted || !isAdmin) && (
                    <MeterRecords address={m.id} records={records} imported={m.imported} can={isAdmin} busy={busy}
                      onMake={(record) => importTags.mutate({ points: [{ meter: m.id, record }] })} />
                  )}
                </SourceRow>
              );
            }}
          </SourceList>
        </ScanPanel>
      </div>
    </DiscoveryDialog>
  );
}

// Readable is the normal state: only what wants a key gets a colour.
function KeyState({ meter: m }: { meter: WmbusMeter }) {
  const { t } = useTranslation();
  if (!m.encrypted) return <StatusBadge tone="neutral" dot={false}>{t('wmbus.panel.plain')}</StatusBadge>;
  if (m.decrypted) return <StatusBadge tone="good">{t('wmbus.panel.decrypted')}</StatusBadge>;
  return <StatusBadge tone={m.has_key ? 'critical' : 'warning'}>{t(m.has_key ? 'wmbus.panel.wrong_key' : 'wmbus.panel.no_key')}</StatusBadge>;
}

function KeyForm({ meter: m, storable, busy, onKey }: { meter: WmbusMeter; storable: boolean; busy: boolean; onKey: (key: string | null) => void }) {
  const { t } = useTranslation();
  const id = useId();
  const [input, setInput] = useState('');
  const key = normalizeWmbusKey(input);
  const remove = async () => {
    if (await confirmAction({ title: t('wmbus.panel.delete_key_ask', { meter: m.id }), description: t('wmbus.panel.delete_key_why'), confirmLabel: t('wmbus.panel.delete_key'), destructive: true })) onKey(null);
  };
  return (
    <form className="flex flex-wrap items-end gap-2 py-3 pl-11 pr-4 max-sm:pl-4"
      onSubmit={(e) => { e.preventDefault(); if (key && !busy && storable) { onKey(key); setInput(''); } }}>
      <Field label={t(m.has_key ? 'wmbus.panel.key_replace' : 'wmbus.panel.key')} htmlFor={id} className="w-full sm:w-96">
        <Input id={id} value={input} onChange={(e) => setInput(e.target.value)} placeholder={t('wmbus.panel.key_placeholder')}
          className="font-mono" autoComplete="off" disabled={!storable} />
      </Field>
      <Button type="submit" variant="outline" disabled={!key || busy || !storable}>{t('wmbus.panel.save_key')}</Button>
      {m.has_key && <Button variant="ghost" type="button" disabled={busy} onClick={() => void remove()}>{t('wmbus.panel.delete_key')}</Button>}
    </form>
  );
}
