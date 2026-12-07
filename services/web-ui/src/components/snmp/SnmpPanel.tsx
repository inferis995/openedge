import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BellRing, Download, Network, RefreshCw, Search } from 'lucide-react';

import { snmpApi, snmpTrapLabel, SNMP_PRESETS, SnmpObject } from '@/api/snmp';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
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

// An SNMP agent: walk it, see what it has with the tag each object makes,
// import a preset or single objects; the traps it sent.
export function SnmpPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const { isAdmin } = useAuthStore();
  const [message, setMessage] = useState<string | null>(null);

  const { data, refetch, isFetching } = useQuery({
    queryKey: ['snmp-objects', gatewayId],
    queryFn: () => snmpApi.objects(gatewayId),
    enabled: open,
    refetchInterval: (q) => {
      const s = q.state.data?.discovery?.status;
      return open ? (s === 'requested' || s === 'running' ? 2000 : 30000) : false;
    },
  });
  const traps = useQuery({
    queryKey: ['snmp-traps', gatewayId],
    queryFn: () => snmpApi.traps(gatewayId, 200),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const discovery = data?.discovery;
  const objects = useMemo(() => data?.objects ?? [], [data]);
  const scanning = discovery?.status === 'requested' || discovery?.status === 'running';
  const byPreset = useMemo(() => {
    const m = new Map<string, SnmpObject[]>();
    for (const o of objects) m.set(o.preset, [...(m.get(o.preset) ?? []), o]);
    return m;
  }, [objects]);

  const walk = useMutation({
    mutationFn: () => snmpApi.discover(gatewayId, {}),
    onSuccess: () => { setMessage(null); void refetch(); },
    onError: (e) => setMessage(errorText(e)),
  });
  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof snmpApi.importTags>[1]) => snmpApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      setMessage(t('snmp.panel.imported', { created: r.created, skipped: r.skipped }) + (r.errors?.length ? ` — ${r.errors.join('; ')}` : ''));
      void qc.invalidateQueries({ queryKey: ['snmp-objects', gatewayId] });
    },
    onError: (e) => setMessage(errorText(e)),
  });

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Network size={18} /> {t('snmp.panel.title', { name: gatewayName })}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <div className="text-muted-foreground min-w-0">
            {!discovery && t('snmp.panel.never_walked')}
            {scanning && <span className="flex items-center gap-2"><RefreshCw size={14} className="animate-spin" /> {t('snmp.panel.walking')}</span>}
            {discovery?.status === 'done' && t('snmp.panel.walk_done', { objects: discovery.objects })}
            {discovery?.status === 'error' && <span className="text-destructive">{t('snmp.panel.walk_error', { error: discovery.error ?? '' })}</span>}
            {discovery?.sys_descr && <div className="text-xs truncate">{discovery.sys_name ? `${discovery.sys_name} — ` : ''}{discovery.sys_descr}</div>}
          </div>
          <div className="flex gap-2">
            <Button variant="ghost" size="sm" onClick={() => { void refetch(); void traps.refetch(); }} disabled={isFetching}><RefreshCw size={14} /></Button>
            {isAdmin() && (
              <Button size="sm" onClick={() => walk.mutate()} disabled={walk.isPending || scanning}>
                <Search size={14} /> {t('snmp.panel.walk')}
              </Button>
            )}
          </div>
        </div>
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}
        <Tabs defaultValue="objects">
          <TabsList>
            <TabsTrigger value="objects">{t('snmp.panel.tab_objects')}</TabsTrigger>
            <TabsTrigger value="traps"><BellRing size={12} className="mr-1" /> {t('snmp.panel.tab_traps', { n: traps.data?.length ?? 0 })}</TabsTrigger>
          </TabsList>
          <TabsContent value="objects" className="space-y-3">
            {objects.length === 0 && <p className="text-sm text-muted-foreground py-6 text-center">{t('snmp.panel.no_objects')}</p>}
            {([...SNMP_PRESETS, 'custom'] as string[]).filter((p) => byPreset.has(p)).map((p) => (
              <div key={p} className="rounded-md border">
                <div className="flex items-center justify-between p-2 bg-muted/40 text-sm font-medium">
                  <span>{t(`snmp.preset.${p}`)}</span>
                  {isAdmin() && p !== 'custom' && (
                    <Button size="sm" variant="outline" className="h-7" disabled={importTags.isPending}
                      onClick={() => importTags.mutate({ presets: [p] })}>
                      <Download size={12} /> {t('snmp.panel.import_preset')}
                    </Button>
                  )}
                </div>
                <table className="w-full text-xs">
                  <thead className="text-left text-muted-foreground">
                    <tr>
                      <th className="p-1">{t('snmp.panel.col_name')}</th>
                      <th className="p-1">{t('snmp.panel.col_value')}</th>
                      <th className="p-1">{t('snmp.panel.col_code')}</th>
                      <th className="p-1" />
                    </tr>
                  </thead>
                  <tbody>
                    {(byPreset.get(p) ?? []).map((o) => (
                      <tr key={o.oid} className="border-t">
                        <td className="p-1">{o.alias}{o.suggested && <Badge variant="outline" className="ml-1 text-[9px]">{t('snmp.panel.suggested')}</Badge>}</td>
                        <td className="p-1 font-mono break-all">{o.value} {o.unit && o.data_type !== 'STRING' ? <span className="text-muted-foreground">({o.unit})</span> : null}</td>
                        <td className="p-1 font-mono text-muted-foreground break-all">{o.code}</td>
                        <td className="p-1 text-right whitespace-nowrap">
                          {o.imported ? <Badge variant="outline">{t('snmp.panel.is_tag')}</Badge> : isAdmin() && (
                            <Button size="sm" variant="ghost" className="h-6" disabled={importTags.isPending}
                              onClick={() => importTags.mutate({ points: [{ oid: o.oid }] })}>
                              {t('snmp.panel.make_tag')}
                            </Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ))}
          </TabsContent>
          <TabsContent value="traps">
            <p className="text-xs text-muted-foreground mb-2">{t('snmp.panel.traps_hint')}</p>
            {(traps.data ?? []).length === 0 ? (
              <p className="text-sm text-muted-foreground py-6 text-center">{t('snmp.panel.no_traps')}</p>
            ) : (
              <table className="w-full text-xs">
                <thead className="text-left text-muted-foreground">
                  <tr>
                    <th className="p-1">{t('snmp.panel.col_time')}</th>
                    <th className="p-1">{t('snmp.panel.col_trap')}</th>
                    <th className="p-1">{t('snmp.panel.col_source')}</th>
                    <th className="p-1">{t('snmp.panel.col_alarm')}</th>
                  </tr>
                </thead>
                <tbody>
                  {(traps.data ?? []).map((tr) => (
                    <tr key={tr.id} className="border-t align-top">
                      <td className="p-1 whitespace-nowrap">{new Date(tr.received_at).toLocaleString()}</td>
                      <td className="p-1">
                        <span className="font-medium">{snmpTrapLabel(tr)}</span>
                        {tr.inform && <Badge variant="outline" className="ml-1 text-[9px]">inform</Badge>}
                        <div className="text-muted-foreground font-mono break-all">
                          {tr.varbinds.map((v) => `${v.name || v.oid}=${v.value}`).join(' · ')}
                        </div>
                      </td>
                      <td className="p-1 font-mono">{tr.source} v{tr.version}</td>
                      <td className="p-1">{tr.alarm_key ? `${t(`snmp.action.${tr.action ?? 'event'}`)} ${tr.alarm_key}` : '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
