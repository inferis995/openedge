import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Search } from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { useAuthStore } from '@/stores/useAuthStore';
import { sunspecApi } from '@/api/utility';
import { errorMessage } from '@/lib/waterForm';

interface Props {
  gatewayId: number;
  gatewayName: string;
  open: boolean;
  onClose: () => void;
}

// A SunSpec device on a Modbus gateway: walk its model chain, read the
// models, import a model's monitoring points as tags.
export function SunSpecPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const [message, setMessage] = useState<string | null>(null);
  const { data } = useQuery({
    queryKey: ['sunspec', gatewayId],
    queryFn: () => sunspecApi.models(gatewayId),
    enabled: open,
    refetchInterval: (q) => {
      const s = q.state.data?.discovery?.status;
      return open && (s === 'requested' || s === 'running') ? 2000 : false;
    },
  });
  const discover = useMutation({
    mutationFn: () => sunspecApi.discover(gatewayId),
    onSuccess: () => { setMessage(t('sunspec.requested')); qc.invalidateQueries({ queryKey: ['sunspec', gatewayId] }); },
    onError: (e) => setMessage(errorMessage(e)),
  });
  const importModel = useMutation({
    mutationFn: (model: number) => sunspecApi.import(gatewayId, [model]),
    onSuccess: (r) => setMessage(t('sunspec.imported', { created: r.created, skipped: r.skipped })),
    onError: (e) => setMessage(errorMessage(e)),
  });
  const dev = data?.device;
  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
        <DialogHeader><DialogTitle>{t('sunspec.title', { name: gatewayName })}</DialogTitle></DialogHeader>
        <div className="flex flex-wrap items-center gap-2 text-xs">
          {dev && dev.manufacturer && <Badge variant="outline">{dev.manufacturer} {dev.model} · {dev.serial}</Badge>}
          {data?.discovery && <Badge variant="outline">{data.discovery.status}{data.discovery.error ? `: ${data.discovery.error}` : ''}</Badge>}
          {isAdmin && <Button size="sm" onClick={() => discover.mutate()} disabled={discover.isPending}><Search className="h-3.5 w-3.5 mr-1" />{t('sunspec.discover')}</Button>}
          {message && <span className="text-muted-foreground">{message}</span>}
        </div>
        {(data?.models ?? []).length === 0 && <div className="text-sm text-muted-foreground">{t('sunspec.none')}</div>}
        {(data?.models ?? []).map((m) => (
          <div key={m.address} className="rounded-md border p-3 space-y-2">
            <div className="flex items-center gap-2 text-sm font-medium">
              {t('sunspec.model', { id: m.id })} {m.name && <span className="text-muted-foreground font-normal">{m.name}</span>}
              <span className="text-[11px] text-muted-foreground font-normal">@{m.address} · L {m.length}</span>
              {isAdmin && m.known && m.id !== 1 && (
                <Button size="sm" variant="outline" className="ml-auto h-7 text-xs" onClick={() => importModel.mutate(m.id)}>
                  <Download className="h-3.5 w-3.5 mr-1" />{t('sunspec.import')}
                </Button>
              )}
            </div>
            {m.error && <div className="text-xs text-red-600">{m.error}</div>}
            <div className="grid grid-cols-2 md:grid-cols-4 gap-x-4 gap-y-1 text-xs">
              {m.points.filter((p) => p.implemented).map((p) => (
                <div key={p.point} className="flex justify-between gap-2">
                  <span className="text-muted-foreground" title={p.label}>{p.point}</span>
                  <span className="tabular-nums">{p.text ?? `${Number(p.value.toPrecision(6))} ${p.units}`}</span>
                </div>
              ))}
            </div>
          </div>
        ))}
      </DialogContent>
    </Dialog>
  );
}
