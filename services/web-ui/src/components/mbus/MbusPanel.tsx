import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronDown, ChevronRight, Download, Gauge, RefreshCw, Search } from '@/components/icons';

import { mbusApi, recordLabel, MbusMeter } from '@/api/mbus';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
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

// The meters of an M-Bus segment: scan the bus, see each meter's records as
// it last answered, make tags of them.
export function MbusPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const { isAdmin } = useAuthStore();
  const [message, setMessage] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<string | null>(null);

  const { data, refetch, isFetching } = useQuery({
    queryKey: ['mbus-meters', gatewayId],
    queryFn: () => mbusApi.meters(gatewayId),
    enabled: open,
    refetchInterval: (q) => {
      const s = q.state.data?.discovery?.status;
      return open ? (s === 'requested' || s === 'running' ? 2000 : 30000) : false;
    },
  });
  const discovery = data?.discovery;
  const meters = data?.meters ?? [];
  const scanning = discovery?.status === 'requested' || discovery?.status === 'running';

  const scan = useMutation({
    mutationFn: () => mbusApi.discover(gatewayId, { mode: 'both' }),
    onSuccess: () => { setMessage(null); void refetch(); },
    onError: (e) => setMessage(errorText(e)),
  });
  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof mbusApi.importTags>[1]) => mbusApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      setMessage(t('mbus.panel.imported', { created: r.created, skipped: r.skipped }) + (r.errors?.length ? ` — ${r.errors.join('; ')}` : ''));
      void qc.invalidateQueries({ queryKey: ['mbus-meters', gatewayId] });
    },
    onError: (e) => setMessage(errorText(e)),
  });

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Gauge size={18} /> {t('mbus.panel.title', { name: gatewayName })}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <div className="text-muted-foreground">
            {!discovery && t('mbus.panel.never_scanned')}
            {scanning && <span className="flex items-center gap-2"><RefreshCw size={16} className="animate-spin" /> {t('mbus.panel.scanning')}</span>}
            {discovery?.status === 'done' && t('mbus.panel.scan_done', { meters: discovery.meters })}
            {discovery?.status === 'error' && <span className="text-destructive">{t('mbus.panel.scan_error', { error: discovery.error ?? '' })}</span>}
          </div>
          <div className="flex gap-2">
            <Button variant="ghost" size="sm" onClick={() => void refetch()} disabled={isFetching}><RefreshCw size={16} /></Button>
            {isAdmin() && (
              <Button size="sm" onClick={() => scan.mutate()} disabled={scan.isPending || scanning}>
                <Search size={16} /> {t('mbus.panel.scan')}
              </Button>
            )}
          </div>
        </div>
        <p className="text-xs text-muted-foreground">{t('mbus.panel.scan_hint')}</p>
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}
        {meters.length === 0 ? (
          <p className="text-sm text-muted-foreground py-6 text-center">{t('mbus.panel.no_meters')}</p>
        ) : (
          <div className="divide-y rounded-md border">
            {meters.map((m) => (
              <MeterRow key={m.address} meter={m} open={expanded === m.address}
                onToggle={() => setExpanded(expanded === m.address ? null : m.address)}
                canImport={isAdmin()} importing={importTags.isPending}
                onImportMeter={() => importTags.mutate({ meters: [m.address] })}
                onImportRecord={(record) => importTags.mutate({ points: [{ address: m.address, record }] })} />
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

interface RowProps {
  meter: MbusMeter;
  open: boolean;
  onToggle: () => void;
  canImport: boolean;
  importing: boolean;
  onImportMeter: () => void;
  onImportRecord: (record: number) => void;
}

function MeterRow({ meter: m, open, onToggle, canImport, importing, onImportMeter, onImportRecord }: RowProps) {
  const { t } = useTranslation();
  const records = m.records ?? [];
  const imported = new Set(m.imported);
  return (
    <div className="p-2">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <button type="button" onClick={onToggle} className="flex items-center gap-1 font-medium">
          {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
          {m.secondary || m.address}
        </button>
        <span className="text-muted-foreground">{m.manufacturer} · {m.medium_name}</span>
        <Badge variant="outline">{m.primary != null && m.primary > 0 ? t('mbus.panel.primary', { p: m.primary }) : t('mbus.panel.secondary_only')}</Badge>
        <span className="text-xs text-muted-foreground">{t('mbus.panel.records', { n: records.length, tags: m.imported.length })}</span>
        {m.error && <span className="text-xs text-destructive">{m.error}</span>}
        <div className="flex-1" />
        {canImport && (
          <Button size="sm" variant="outline" className="h-7" onClick={onImportMeter} disabled={importing}>
            <Download size={16} /> {t('mbus.panel.import_meter')}
          </Button>
        )}
      </div>
      {open && (
        <table className="w-full text-xs mt-2">
          <thead className="bg-muted/50 text-left">
            <tr>
              <th className="p-1">{t('mbus.panel.col_code')}</th>
              <th className="p-1">{t('mbus.panel.col_record')}</th>
              <th className="p-1">{t('mbus.panel.col_value')}</th>
              <th className="p-1" />
            </tr>
          </thead>
          <tbody>
            {records.map((r) => (
              <tr key={r.index} className="border-t">
                <td className="p-1 font-mono">{m.address}/{r.index}</td>
                <td className="p-1">{recordLabel(r)}</td>
                <td className="p-1 font-mono">{r.value === null ? '—' : String(r.value)} {r.unit}</td>
                <td className="p-1 text-right">
                  {imported.has(r.index) ? <Badge variant="outline">{t('mbus.panel.is_tag')}</Badge> : canImport && (
                    <Button size="sm" variant="ghost" className="h-6" onClick={() => onImportRecord(r.index)} disabled={importing}>
                      {t('mbus.panel.make_tag')}
                    </Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
