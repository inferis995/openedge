import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, RefreshCw, Search } from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { useAuthStore } from '@/stores/useAuthStore';
import { formatBytes, formatLag, telecontrolApi } from '@/api/utility';
import { errorMessage } from '@/lib/waterForm';

interface Props {
  gatewayId: number;
  gatewayName: string;
  open: boolean;
  onClose: () => void;
}

const QUALITY = ['good', 'uncertain', 'bad'];

// An IEC 104 or DNP3 station: the link, an interrogation, the points it
// reported, import.
export function TelecontrolPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const [filter, setFilter] = useState('');
  const [message, setMessage] = useState<string | null>(null);
  const { data, refetch, isFetching } = useQuery({
    queryKey: ['telecontrol-points', gatewayId],
    queryFn: () => telecontrolApi.points(gatewayId),
    enabled: open,
    refetchInterval: (q) => {
      const s = q.state.data?.link?.discovery_status;
      return open ? (s === 'requested' || s === 'running' ? 2000 : 10_000) : false;
    },
  });
  const discover = useMutation({
    mutationFn: () => telecontrolApi.discover(gatewayId),
    onSuccess: () => { setMessage(t('telecontrol.panel.requested')); refetch(); },
    onError: (e) => setMessage(errorMessage(e)),
  });
  const importAll = useMutation({
    mutationFn: (addresses: string[] | null) =>
      telecontrolApi.import(gatewayId, addresses ? { points: addresses.map((address) => ({ address })) } : { all: true }),
    onSuccess: (r) => {
      setMessage(t('telecontrol.panel.imported', { created: r.created, skipped: r.skipped }));
      qc.invalidateQueries({ queryKey: ['telecontrol-points', gatewayId] });
    },
    onError: (e) => setMessage(errorMessage(e)),
  });
  const points = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return (data?.points ?? []).filter((p) => !f || `${p.address} ${p.kind} ${p.type}`.toLowerCase().includes(f));
  }, [data, filter]);
  const link = data?.link;
  const when = (s: string | null | undefined) => (s ? new Date(s).toLocaleString(i18n.language) : '—');
  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[90vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{t('telecontrol.panel.title', { name: gatewayName, protocol: data?.protocol === 'DNP3' ? 'DNP3' : 'IEC 104' })}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-wrap items-center gap-2 text-xs">
          {link ? (
            <>
              <Badge variant={link.connected ? 'default' : 'destructive'}>
                {link.connected ? t('telecontrol.panel.connected', { address: link.address }) : t('telecontrol.panel.disconnected')}
              </Badge>
              <span className="text-muted-foreground">{t('telecontrol.panel.last_rx')}: {when(link.last_rx)}</span>
              <span className="text-muted-foreground">{t('telecontrol.panel.events')}: {link.events}</span>
              <span className="text-muted-foreground">{t('telecontrol.panel.lag')}: {formatLag(link.lag_ms)}</span>
              <span className="text-muted-foreground">{t('telecontrol.panel.backlog')}: {formatBytes(link.spool_bytes)}</span>
              {link.discovery_status && <Badge variant="outline">{t('telecontrol.panel.discovery')}: {link.discovery_status}</Badge>}
              {link.info && <span className="text-red-600">{link.info}</span>}
            </>
          ) : <span className="text-muted-foreground">{t('telecontrol.panel.no_link')}</span>}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Input className="h-8 w-56" placeholder={t('telecontrol.panel.filter')} value={filter} onChange={(e) => setFilter(e.target.value)} />
          <Button size="sm" variant="outline" onClick={() => refetch()} disabled={isFetching}><RefreshCw className="h-3.5 w-3.5 mr-1" />{t('utility.refresh')}</Button>
          {isAdmin && (
            <>
              <Button size="sm" onClick={() => discover.mutate()} disabled={discover.isPending}><Search className="h-3.5 w-3.5 mr-1" />{t('telecontrol.panel.interrogate')}</Button>
              <Button size="sm" variant="outline" onClick={() => importAll.mutate(null)} disabled={importAll.isPending || points.length === 0}>
                <Download className="h-3.5 w-3.5 mr-1" />{t('telecontrol.panel.import_all')}
              </Button>
            </>
          )}
          {message && <span className="text-xs text-muted-foreground">{message}</span>}
        </div>
        <table className="w-full text-xs">
          <thead>
            <tr className="text-left text-muted-foreground border-b">
              <th className="py-1">{t('telecontrol.panel.address')}</th>
              <th>{t('telecontrol.panel.type')}</th>
              <th className="text-right">{t('telecontrol.panel.value')}</th>
              <th>{t('telecontrol.panel.quality')}</th>
              <th>{t('telecontrol.panel.cause')}</th>
              <th>{t('telecontrol.panel.source_time')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {points.length === 0 && <tr><td colSpan={7} className="py-4 text-center text-muted-foreground">{t('telecontrol.panel.none')}</td></tr>}
            {points.map((p) => (
              <tr key={`${p.address}:${p.kind}`} className="border-b last:border-0">
                <td className="py-1 font-mono">{p.address}</td>
                <td>{p.type} <span className="text-muted-foreground">({p.kind})</span></td>
                <td className="text-right tabular-nums">{p.value}</td>
                <td>{t(`telecontrol.quality.${QUALITY[p.quality] ?? 'bad'}`)}{p.flags && <span className="text-muted-foreground"> {p.flags}</span>}</td>
                <td>{p.cause}</td>
                <td>{when(p.source_time)}</td>
                <td className="text-right">
                  {p.imported ? <Badge variant="outline">{t('telecontrol.panel.is_tag')}</Badge> : isAdmin && (
                    <Button size="sm" variant="ghost" className="h-6 text-xs" onClick={() => importAll.mutate([p.address])}>{t('telecontrol.panel.import')}</Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </DialogContent>
    </Dialog>
  );
}
