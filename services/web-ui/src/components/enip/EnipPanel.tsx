import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronDown, ChevronRight, Cpu, Download, RefreshCw, Upload } from '@/components/icons';

import { enipApi, enipTypeLabel, EnipTag } from '@/api/enip';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Input } from '@/components/ui/input';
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

// A Logix controller's tags: upload the list, browse it (structures with
// their members), import tags.
export function EnipPanel({ gatewayId, gatewayName, open, onClose }: Props) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const { isAdmin } = useAuthStore();
  const [message, setMessage] = useState<string | null>(null);
  const [filter, setFilter] = useState('');
  const [expanded, setExpanded] = useState<string | null>(null);

  const { data, refetch, isFetching } = useQuery({
    queryKey: ['enip-tags', gatewayId],
    queryFn: () => enipApi.tags(gatewayId),
    enabled: open,
    refetchInterval: (q) => {
      const s = q.state.data?.discovery?.status;
      return open ? (s === 'requested' || s === 'running' ? 2000 : false) : false;
    },
  });
  const discovery = data?.discovery;
  const uploading = discovery?.status === 'requested' || discovery?.status === 'running';
  const tags = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return (data?.tags ?? []).filter((x) => !f || x.name.toLowerCase().includes(f) || x.type.toLowerCase().includes(f));
  }, [data, filter]);

  const upload = useMutation({
    mutationFn: () => enipApi.discover(gatewayId),
    onSuccess: () => { setMessage(null); void refetch(); },
    onError: (e) => setMessage(errorText(e)),
  });
  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof enipApi.importTags>[1]) => enipApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      setMessage(t('enip.panel.imported', { created: r.created, skipped: r.skipped }) + (r.errors?.length ? ` — ${r.errors.join('; ')}` : ''));
      void qc.invalidateQueries({ queryKey: ['enip-tags', gatewayId] });
    },
    onError: (e) => setMessage(errorText(e)),
  });

  return (
    <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="max-w-5xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Cpu size={18} /> {t('enip.panel.title', { name: gatewayName })}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <div className="text-muted-foreground">
            {!discovery && t('enip.panel.never_uploaded')}
            {uploading && <span className="flex items-center gap-2"><RefreshCw size={16} className="animate-spin" /> {t('enip.panel.uploading')}</span>}
            {discovery?.status === 'done' && t('enip.panel.upload_done', { tags: discovery.tags })}
            {discovery?.status === 'error' && <span className="text-destructive">{t('enip.panel.upload_error', { error: discovery.error ?? '' })}</span>}
            {discovery?.product_name && (
              <div className="text-xs">{discovery.product_name}{discovery.vendor ? ` · ${discovery.vendor}` : ''}{discovery.revision ? ` · rev ${discovery.revision}` : ''}{discovery.serial ? ` · SN ${discovery.serial}` : ''}</div>
            )}
            {discovery?.status === 'done' && discovery.error && <div className="text-xs text-amber-600">{discovery.error}</div>}
          </div>
          <div className="flex gap-2">
            <Button variant="ghost" size="sm" onClick={() => void refetch()} disabled={isFetching}><RefreshCw size={16} /></Button>
            {isAdmin() && (
              <Button size="sm" onClick={() => upload.mutate()} disabled={upload.isPending || uploading}>
                <Upload size={16} /> {t('enip.panel.upload')}
              </Button>
            )}
          </div>
        </div>
        <p className="text-xs text-muted-foreground">{t('enip.panel.upload_hint')}</p>
        {message && <div className="text-sm rounded-md border p-2 bg-muted/40">{message}</div>}
        <Input value={filter} placeholder={t('enip.panel.filter')} onChange={(e) => setFilter(e.target.value)} className="h-8" />
        {tags.length === 0 ? (
          <p className="text-sm text-muted-foreground py-6 text-center">{t('enip.panel.no_tags')}</p>
        ) : (
          <div className="divide-y rounded-md border">
            {tags.map((tag) => (
              <TagRow key={tag.name} tag={tag} open={expanded === tag.name}
                onToggle={() => setExpanded(expanded === tag.name ? null : tag.name)}
                canImport={isAdmin()} importing={importTags.isPending}
                onImportTag={() => importTags.mutate({ tags: [tag.name] })}
                onImportLeaf={(path) => importTags.mutate({ points: [{ code: path }] })} />
            ))}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

interface RowProps {
  tag: EnipTag;
  open: boolean;
  onToggle: () => void;
  canImport: boolean;
  importing: boolean;
  onImportTag: () => void;
  onImportLeaf: (path: string) => void;
}

function TagRow({ tag, open, onToggle, canImport, importing, onImportTag, onImportLeaf }: RowProps) {
  const { t } = useTranslation();
  const imported = tag.leaves.filter((l) => l.imported).length;
  return (
    <div className="p-2">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <button type="button" onClick={onToggle} className="flex items-center gap-1 font-medium font-mono">
          {open ? <ChevronDown size={16} /> : <ChevronRight size={16} />}
          {tag.name}
        </button>
        <Badge variant="outline">{enipTypeLabel(tag)}</Badge>
        <span className="text-xs text-muted-foreground">{t('enip.panel.leaves', { n: tag.leaves.length, tags: imported })}</span>
        <div className="flex-1" />
        {canImport && tag.leaves.length > 0 && (
          <Button size="sm" variant="outline" className="h-7" onClick={onImportTag} disabled={importing}>
            <Download size={16} /> {tag.leaves.length > 1 ? t('enip.panel.import_members') : t('enip.panel.make_tag')}
          </Button>
        )}
      </div>
      {open && (
        <table className="w-full text-xs mt-2">
          <tbody>
            {tag.leaves.map((l) => (
              <tr key={l.path} className="border-t">
                <td className="p-1 font-mono">{l.path}</td>
                <td className="p-1">{l.type} → {l.data_type}</td>
                <td className="p-1 text-right">
                  {l.imported ? <Badge variant="outline">{t('enip.panel.is_tag')}</Badge> : canImport && (
                    <Button size="sm" variant="ghost" className="h-6" onClick={() => onImportLeaf(l.path)} disabled={importing}>
                      {t('enip.panel.make_tag')}
                    </Button>
                  )}
                </td>
              </tr>
            ))}
            {tag.leaves.length === 0 && (
              <tr><td className="p-1 text-muted-foreground">{t('enip.panel.no_leaves')}</td></tr>
            )}
          </tbody>
        </table>
      )}
    </div>
  );
}
