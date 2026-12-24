import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronDown, ChevronRight, Download, KeyRound, Radio, RefreshCw } from '@/components/icons';

import { recordLabel } from '@/api/mbus';
import { wmbusApi, WmbusMeter } from '@/api/wmbus';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { normalizeWmbusKey } from '@/lib/wmbusConfig';
import { useAuthStore } from '@/stores/useAuthStore';

interface Props {
  gatewayId: number;
  gatewayName: string;
  open: boolean;
  onClose: () => void;
}

function errorText(e: unknown): string {
  const r = (e as { response?: { data?: { error?: string } } })?.response?.data?.error;
  return r ?? String(e);
}

// The meters a wireless M-Bus stick hears: their identity and signal,
// whether they are encrypted and decrypt, their keys, import of records.
export function WmbusPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const { isAdmin } = useAuthStore();
  const [message, setMessage] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<string | null>(null);

  const { data, refetch, isFetching } = useQuery({
    queryKey: ['wmbus-meters', gatewayId],
    queryFn: () => wmbusApi.meters(gatewayId),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const meters = data?.meters ?? [];
  const invalidate = () => void qc.invalidateQueries({ queryKey: ['wmbus-meters', gatewayId] });

  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof wmbusApi.importTags>[1]) => wmbusApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      setMessage(t('wmbus.panel.imported', { created: r.created, skipped: r.skipped }) + (r.errors?.length ? ` — ${r.errors.join('; ')}` : ''));
      invalidate();
    },
    onError: (e) => setMessage(errorText(e)),
  });
  const setKey = useMutation({
    mutationFn: ({ meter, key }: { meter: string; key: string | null }) =>
      key === null ? wmbusApi.deleteKey(gatewayId, meter) : wmbusApi.setKey(gatewayId, meter, key),
    onSuccess: (_r, v) => { setMessage(v.key === null ? t('wmbus.panel.key_deleted', { meter: v.meter }) : t('wmbus.panel.key_saved', { meter: v.meter })); invalidate(); },
    onError: (e) => setMessage(errorText(e)),
  });

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Radio size={18} /> {t('wmbus.panel.title', { name: gatewayName })}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <p className="text-xs text-muted-foreground">{t('wmbus.panel.hint')}</p>
          <Button variant="ghost" size="sm" onClick={() => void refetch()} disabled={isFetching}><RefreshCw size={16} /></Button>
        </div>
        {data && !data.keys_storable && <div className="text-xs rounded-md border border-amber-300 p-2 text-amber-700">{t('wmbus.panel.no_encryption_key')}</div>}
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}
        {meters.length === 0 ? (
          <p className="text-sm text-muted-foreground py-6 text-center">{t('wmbus.panel.no_meters')}</p>
        ) : (
          <div className="divide-y rounded-md border">
            {meters.map((m) => (
              <MeterRow key={m.id} meter={m} open={expanded === m.id}
                onToggle={() => setExpanded(expanded === m.id ? null : m.id)}
                canEdit={isAdmin()} keysStorable={data?.keys_storable ?? false} busy={importTags.isPending || setKey.isPending}
                onImportMeter={() => importTags.mutate({ meters: [m.id] })}
                onImportRecord={(record) => importTags.mutate({ points: [{ meter: m.id, record }] })}
                onKey={(key) => setKey.mutate({ meter: m.id, key })} />
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

interface RowProps {
  meter: WmbusMeter;
  open: boolean;
  onToggle: () => void;
  canEdit: boolean;
  keysStorable: boolean;
  busy: boolean;
  onImportMeter: () => void;
  onImportRecord: (record: number) => void;
  onKey: (key: string | null) => void;
}

function MeterRow({ meter: m, open, onToggle, canEdit, keysStorable, busy, onImportMeter, onImportRecord, onKey }: RowProps) {
  const { t } = useTranslation();
  const [keyInput, setKeyInput] = useState('');
  const records = m.records ?? [];
  const imported = new Set(m.imported);
  const key = normalizeWmbusKey(keyInput);
  const state = !m.encrypted ? t('wmbus.panel.plain') : m.decrypted ? t('wmbus.panel.decrypted') : m.has_key ? t('wmbus.panel.wrong_key') : t('wmbus.panel.no_key');
  return (
    <div className="p-2">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <button type="button" onClick={onToggle} className="flex items-center gap-1 font-medium font-mono">
          {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
          {m.id}
        </button>
        <span className="text-muted-foreground">{m.manufacturer} · {m.medium_name}</span>
        <Badge variant={m.encrypted && !m.decrypted ? 'destructive' : 'outline'}>{state}</Badge>
        {m.rssi_dbm !== null && <span className="text-xs text-muted-foreground">{m.rssi_dbm} dBm</span>}
        <span className="text-xs text-muted-foreground">{t('wmbus.panel.seen', { n: m.telegrams, at: new Date(m.last_seen).toLocaleTimeString() })}</span>
        <div className="flex-1" />
        {canEdit && records.length > 0 && (
          <Button size="sm" variant="outline" className="h-7" onClick={onImportMeter} disabled={busy}>
            <Download size={16} /> {t('wmbus.panel.import_meter')}
          </Button>
        )}
      </div>
      {open && (
        <div className="mt-2 space-y-2">
          {m.error && <p className="text-xs text-destructive">{m.error}</p>}
          {canEdit && m.encrypted && (
            <div className="flex flex-wrap items-center gap-2">
              <KeyRound size={16} className="text-muted-foreground" />
              <Input value={keyInput} onChange={(e) => setKeyInput(e.target.value)} placeholder={t('wmbus.panel.key_placeholder')}
                className="h-7 max-w-md font-mono text-xs" autoComplete="off" disabled={!keysStorable} />
              <Button size="sm" className="h-7" disabled={!key || busy || !keysStorable} onClick={() => { onKey(key); setKeyInput(''); }}>
                {t('wmbus.panel.save_key')}
              </Button>
              {m.has_key && (
                <Button size="sm" variant="ghost" className="h-7" disabled={busy} onClick={() => onKey(null)}>{t('wmbus.panel.delete_key')}</Button>
              )}
            </div>
          )}
          <table className="w-full text-xs">
            <tbody>
              {records.map((r) => (
                <tr key={r.index} className="border-t">
                  <td className="p-1 font-mono">{m.id}/{r.index}</td>
                  <td className="p-1">{recordLabel(r)}</td>
                  <td className="p-1 font-mono">{r.value === null ? '—' : String(r.value)} {r.unit}</td>
                  <td className="p-1 text-right">
                    {imported.has(r.index) ? <Badge variant="outline">{t('wmbus.panel.is_tag')}</Badge> : canEdit && (
                      <Button size="sm" variant="ghost" className="h-6" onClick={() => onImportRecord(r.index)} disabled={busy}>
                        {t('wmbus.panel.make_tag')}
                      </Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
