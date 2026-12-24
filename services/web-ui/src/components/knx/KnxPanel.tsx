import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileUp, Network, RefreshCw } from '@/components/icons';

import { knxApi, KNX_DPTS, fileToBase64, guessDpt, KnxImportResult, KnxSeen } from '@/api/knx';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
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

// A KNX gateway's group addresses: from the ETS project export, or picked
// from what the bus monitor saw, made into tags.
export function KnxPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const { isAdmin } = useAuthStore();
  const [message, setMessage] = useState<string | null>(null);

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <Network size={18} /> {t('knx.panel.title', { name: gatewayName })}
          </DialogTitle>
        </DialogHeader>
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}
        {isAdmin() && <EtsImport gatewayId={gatewayId} onMessage={setMessage} />}
        <BusMonitor gatewayId={gatewayId} open={open} canImport={isAdmin()} onMessage={setMessage} />
      </DialogContent>
    </Dialog>
  );
}

function EtsImport({ gatewayId, onMessage }: { gatewayId: number; onMessage: (m: string) => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [file, setFile] = useState<string | null>(null);
  const [preview, setPreview] = useState<KnxImportResult | null>(null);

  const load = useMutation({
    mutationFn: async (f: File) => {
      const b64 = await fileToBase64(f);
      setFile(b64);
      return knxApi.importETS(gatewayId, b64, true);
    },
    onSuccess: (r) => setPreview(r),
    onError: (e) => { setPreview(null); onMessage(errorText(e)); },
  });
  const commit = useMutation({
    mutationFn: () => knxApi.importETS(gatewayId, file ?? '', false),
    onSuccess: (r) => {
      onMessage(t('knx.panel.imported', { created: r.created, skipped: r.skipped }));
      setPreview(null);
      setFile(null);
      void qc.invalidateQueries({ queryKey: ['knx-seen', gatewayId] });
      void qc.invalidateQueries({ queryKey: ['tags'] });
    },
    onError: (e) => onMessage(errorText(e)),
  });
  const addresses = preview?.addresses ?? [];
  const existing = preview?.existing ?? {};
  const fresh = addresses.filter((a) => !existing[a.address]).length;

  return (
    <div className="rounded-md border p-3 space-y-2">
      <div className="text-sm font-medium">{t('knx.panel.ets_title')}</div>
      <p className="text-xs text-muted-foreground">{t('knx.panel.ets_hint')}</p>
      <label className="inline-flex items-center gap-2 text-sm cursor-pointer">
        <FileUp size={16} />
        <span className="underline">{t('knx.panel.ets_pick')}</span>
        <input type="file" accept=".csv,.xml,.txt" className="hidden"
          onChange={(e) => { const f = e.target.files?.[0]; if (f) load.mutate(f); e.target.value = ''; }} />
      </label>
      {load.isPending && <RefreshCw size={16} className="animate-spin" />}
      {preview && (
        <div className="space-y-2">
          <div className="text-xs">
            {t('knx.panel.ets_found', { total: addresses.length, fresh, unsupported: preview.unsupported?.length ?? 0 })}
          </div>
          <div className="max-h-64 overflow-y-auto rounded border">
            <table className="w-full text-xs">
              <thead className="bg-muted/50 text-left">
                <tr>
                  <th className="p-1">{t('knx.panel.col_address')}</th>
                  <th className="p-1">{t('knx.panel.col_name')}</th>
                  <th className="p-1">{t('knx.panel.col_dpt')}</th>
                  <th className="p-1">{t('knx.panel.col_path')}</th>
                  <th className="p-1" />
                </tr>
              </thead>
              <tbody>
                {addresses.map((a) => (
                  <tr key={a.address} className="border-t">
                    <td className="p-1 font-mono">{a.address}</td>
                    <td className="p-1">{a.name}</td>
                    <td className="p-1 font-mono">{a.dpt} {a.unit}</td>
                    <td className="p-1 text-muted-foreground">{a.path}</td>
                    <td className="p-1">{existing[a.address] && <Badge variant="outline">{t('knx.panel.already', { tag: existing[a.address] })}</Badge>}</td>
                  </tr>
                ))}
                {(preview.unsupported ?? []).map((a) => (
                  <tr key={a.address} className="border-t text-muted-foreground">
                    <td className="p-1 font-mono">{a.address}</td>
                    <td className="p-1">{a.name}</td>
                    <td className="p-1" colSpan={3}>{t('knx.panel.no_dpt', { dpt: a.raw_dpt || '—' })}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <Button size="sm" onClick={() => commit.mutate()} disabled={commit.isPending || fresh === 0}>
            {t('knx.panel.ets_import', { count: fresh })}
          </Button>
        </div>
      )}
    </div>
  );
}

function BusMonitor({ gatewayId, open, canImport, onMessage }: { gatewayId: number; open: boolean; canImport: boolean; onMessage: (m: string) => void }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [filter, setFilter] = useState('');
  const [dpts, setDpts] = useState<Record<string, string>>({});
  const { data: seen = [], refetch, isFetching } = useQuery({
    queryKey: ['knx-seen', gatewayId],
    queryFn: () => knxApi.seen(gatewayId),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const add = useMutation({
    mutationFn: (s: KnxSeen) => knxApi.importPoints(gatewayId, [{ address: s.address, dpt: dpts[s.address] ?? guessDpt(s) }]),
    onSuccess: (r) => {
      onMessage(r.errors?.length ? r.errors.join('; ') : t('knx.panel.imported', { created: r.created, skipped: r.skipped }));
      void qc.invalidateQueries({ queryKey: ['knx-seen', gatewayId] });
    },
    onError: (e) => onMessage(errorText(e)),
  });
  const shown = seen.filter((s) => !filter || s.address.includes(filter) || (s.tag_alias ?? '').toLowerCase().includes(filter.toLowerCase()));

  return (
    <div className="rounded-md border p-3 space-y-2">
      <div className="flex items-center justify-between gap-2">
        <div className="text-sm font-medium">{t('knx.panel.monitor_title')}</div>
        <div className="flex gap-2">
          <Input className="h-8 w-40" value={filter} placeholder="1/2/" onChange={(e) => setFilter(e.target.value)} />
          <Button variant="ghost" size="sm" onClick={() => void refetch()} disabled={isFetching}><RefreshCw size={16} /></Button>
        </div>
      </div>
      <p className="text-xs text-muted-foreground">{t('knx.panel.monitor_hint')}</p>
      {shown.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t('knx.panel.monitor_empty')}</p>
      ) : (
        <div className="max-h-80 overflow-y-auto rounded border">
          <table className="w-full text-xs">
            <thead className="bg-muted/50 text-left">
              <tr>
                <th className="p-1">{t('knx.panel.col_address')}</th>
                <th className="p-1">{t('knx.panel.col_last')}</th>
                <th className="p-1">{t('knx.panel.col_source')}</th>
                <th className="p-1">{t('knx.panel.col_count')}</th>
                <th className="p-1">{t('knx.panel.col_tag')}</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((s) => (
                <tr key={s.address} className="border-t">
                  <td className="p-1 font-mono">{s.address}</td>
                  <td className="p-1 font-mono">{s.last_service} {s.last_raw ?? ''}{s.small ? ' (bit)' : ''}</td>
                  <td className="p-1 font-mono">{s.last_source}</td>
                  <td className="p-1">{s.telegrams}</td>
                  <td className="p-1">
                    {s.tag_alias ? <Badge variant="outline">{s.tag_alias}</Badge> : canImport && (
                      <div className="flex items-center gap-1">
                        <Select value={dpts[s.address] ?? guessDpt(s)} onValueChange={(v) => setDpts((d) => ({ ...d, [s.address]: v }))}>
                          <SelectTrigger className="h-7 w-44 text-xs"><SelectValue /></SelectTrigger>
                          <SelectContent>
                            {KNX_DPTS.map((d) => <SelectItem key={d.value} value={d.value}>{d.label}</SelectItem>)}
                          </SelectContent>
                        </Select>
                        <Button size="sm" variant="outline" className="h-7" onClick={() => add.mutate(s)} disabled={add.isPending}>
                          {t('knx.panel.make_tag')}
                        </Button>
                      </div>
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
