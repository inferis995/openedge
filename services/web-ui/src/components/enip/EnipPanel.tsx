import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { enipApi, enipTypeLabel } from '@/api/enip';
import { DiscoveryDialog, Facts, PointTable, ScanPanel, SourceList, SourceNote, SourceRow, TagCell } from '@/components/gateways/discovery';
import { scanRunning, useNotice, withTags, type PanelProps } from '@/components/gateways/discoveryState';
import { AlertTriangle, Cpu } from '@/components/icons';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { TableCell, TableRow } from '@/components/ui/table';
import { useAuthStore } from '@/stores/useAuthStore';

// A Logix controller's tags: upload the list, browse it (structures with
// their members), import tags.
export function EnipPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();

  const query = useQuery({
    queryKey: ['enip-tags', gatewayId],
    queryFn: () => enipApi.tags(gatewayId),
    enabled: open,
    refetchInterval: (q) => (open && scanRunning(q.state.data?.discovery?.status) ? 2000 : false),
  });
  const discovery = query.data?.discovery;
  const tags = query.data?.tags ?? [];

  const upload = useMutation({
    mutationFn: () => enipApi.discover(gatewayId),
    onSuccess: () => { state.clear(); void query.refetch(); },
    onError: state.fail,
  });
  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof enipApi.importTags>[1]) => enipApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['enip-tags', gatewayId] });
    },
    onError: state.fail,
  });

  return (
    <DiscoveryDialog title={t('enip.panel.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <ScanPanel query={query} scan={discovery} count={tags.length} icon={Cpu}
        action={isAdmin && { label: t('enip.panel.upload'), run: () => upload.mutate(), pending: upload.isPending }}
        text={{
          summary: t('enip.panel.tags', { count: tags.length }),
          never: t('enip.panel.never_uploaded'), none: t('enip.panel.no_tags'), hint: t('enip.panel.upload_hint'),
          running: t('enip.panel.uploading'), failed: t('enip.panel.upload_error'),
        }}
        facts={(
          <>
            {discovery?.status === 'done' && discovery.error && (
              <Alert variant="warning"><AlertTriangle aria-hidden /><AlertDescription>{discovery.error}</AlertDescription></Alert>
            )}
            <Facts items={[
              [t('enip.panel.product'), discovery?.product_name], [t('enip.panel.vendor'), discovery?.vendor],
              [t('enip.panel.revision'), discovery?.revision], [t('enip.panel.serial'), discovery?.serial && <span className="font-mono">{discovery.serial}</span>],
            ]} />
          </>
        )}>
        <SourceList items={tags} idOf={(tag) => tag.name} textOf={(tag) => `${tag.name} ${tag.type}`} search={t('enip.panel.filter')}>
          {(tag, row) => (
            <SourceRow {...row} name={tag.name} code detail={<span className="font-mono">{enipTypeLabel(tag)}</span>}
              count={withTags(t('mbus.panel.values', { count: tag.leaves.length }), tag.leaves.filter((l) => l.imported).length, t)}
              actions={isAdmin && tag.leaves.some((l) => !l.imported) && (
                <Button size="sm" variant="outline" onClick={() => importTags.mutate({ tags: [tag.name] })} disabled={importTags.isPending}>
                  {tag.leaves.length > 1 ? t('enip.panel.import_members') : t('gatewaysPage.scan.make_tag')}
                </Button>
              )}>
              {tag.leaves.length === 0 ? <SourceNote>{t('enip.panel.no_leaves')}</SourceNote> : (
                <PointTable nested heads={[
                  { label: t('enip.panel.col_member') }, { label: t('enip.panel.col_type') }, { label: t('enip.panel.col_tag_type') }, { label: t('common.actions'), silent: true },
                ]}>
                  {tag.leaves.map((l) => (
                    <TableRow key={l.path}>
                      <TableCell className="break-all font-mono">{l.path}</TableCell>
                      <TableCell className="font-mono text-muted-foreground">{l.type}</TableCell>
                      <TableCell className="font-mono text-muted-foreground">{l.data_type}</TableCell>
                      <TableCell className="text-right">
                        <TagCell imported={l.imported} can={isAdmin} busy={importTags.isPending} onMake={() => importTags.mutate({ points: [{ code: l.path }] })} name={l.path} />
                      </TableCell>
                    </TableRow>
                  ))}
                </PointTable>
              )}
            </SourceRow>
          )}
        </SourceList>
      </ScanPanel>
    </DiscoveryDialog>
  );
}
