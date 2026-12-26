import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { telecontrolApi, type TelecontrolLink } from '@/api/utility';
import { formatBytes, formatLag } from '@/lib/format';
import { DiscoveryDialog, Facts, PointTable, Reading, ScanPanel, TagCell } from '@/components/gateways/discovery';
import { scanRunning, shortTime, useNotice, type PanelProps } from '@/components/gateways/discoveryState';
import { AlertTriangle, RadioTower } from '@/components/icons';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { StatusBadge } from '@/components/ui/status-badge';
import { TableCell, TableRow } from '@/components/ui/table';
import { usePagination } from '@/hooks/useDataTable';
import { useAuthStore } from '@/stores/useAuthStore';

const QUALITY = ['good', 'uncertain', 'bad'] as const;

// An IEC 104 or DNP3 station: the link, an interrogation, the points it
// reported, import.
export function TelecontrolPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();
  const [filter, setFilter] = useState('');
  const query = useQuery({
    queryKey: ['telecontrol-points', gatewayId],
    queryFn: () => telecontrolApi.points(gatewayId),
    enabled: open,
    refetchInterval: (q) => (open ? (scanRunning(q.state.data?.link?.discovery_status) ? 2000 : 10_000) : false),
  });
  const discover = useMutation({
    mutationFn: () => telecontrolApi.discover(gatewayId),
    onSuccess: () => { state.clear(); void query.refetch(); },
    onError: state.fail,
  });
  const importTags = useMutation({
    mutationFn: (addresses: string[] | null) =>
      telecontrolApi.import(gatewayId, addresses ? { points: addresses.map((address) => ({ address })) } : { all: true }),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['telecontrol-points', gatewayId] });
    },
    onError: state.fail,
  });
  const link = query.data?.link;
  const all = useMemo(() => query.data?.points ?? [], [query.data]);
  const points = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return f ? all.filter((p) => `${p.address} ${p.kind} ${p.type}`.toLowerCase().includes(f)) : all;
  }, [all, filter]);
  const pager = usePagination(points);
  // The driver writes the causes of IEC 60870-5-101 in English words.
  const cause = (c: string) => (c ? t(`telecontrol.cause.${c.replace(/[^a-z]+/g, '_')}`, { defaultValue: c }) : '');

  return (
    <DiscoveryDialog title={t('telecontrol.panel.title', { protocol: query.data?.protocol === 'DNP3' ? 'DNP3' : 'IEC 104' })}
      gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <ScanPanel query={query} count={all.length} icon={RadioTower}
        scan={link?.discovery_status ? { status: link.discovery_status, finished_at: link.discovery_at, error: link.discovery_error } : null}
        action={isAdmin && { label: t('telecontrol.panel.interrogate'), run: () => discover.mutate(), pending: discover.isPending }}
        secondary={isAdmin && (
          <Button variant="outline" onClick={() => importTags.mutate(null)} disabled={importTags.isPending || points.length === 0}>{t('telecontrol.panel.import_all')}</Button>
        )}
        text={{
          summary: t('telecontrol.panel.points', { count: all.length }),
          never: t('telecontrol.panel.never'), none: t('telecontrol.panel.none'), hint: t('telecontrol.panel.hint'),
          running: t('telecontrol.panel.interrogating'), failed: t('telecontrol.panel.failed'),
        }}
        facts={<LinkState link={link} />}>
        <div className="space-y-3">
          <Toolbar>
            <SearchInput value={filter} onValueChange={(v) => { setFilter(v); pager.setPage(0); }} placeholder={t('telecontrol.panel.filter')} className="sm:w-80" />
          </Toolbar>
          {points.length === 0
            ? <p className="rounded-lg border px-4 py-8 text-center text-sm text-muted-foreground">{t('empty.no_match')}</p>
            : (
              <PointTable heads={[
                { label: t('telecontrol.panel.address') }, { label: t('telecontrol.panel.type') }, { label: t('telecontrol.panel.value'), right: true },
                { label: t('telecontrol.panel.quality') }, { label: t('telecontrol.panel.cause') }, { label: t('telecontrol.panel.source_time') },
                { label: t('common.actions'), silent: true },
              ]}>
                {pager.visible.map((p) => {
                  const q = QUALITY[p.quality] ?? 'bad';
                  return (
                    <TableRow key={`${p.address}:${p.kind}`}>
                      <TableCell className="font-mono font-medium">{p.address}</TableCell>
                      <TableCell>{p.type} <span className="text-muted-foreground">({p.kind})</span></TableCell>
                      <TableCell className="text-right font-medium"><Reading value={p.value} /></TableCell>
                      <TableCell>
                        <span>
                          {q === 'good' ? t('telecontrol.quality.good')
                            : <StatusBadge tone={q === 'bad' ? 'critical' : 'warning'}>{t(`telecontrol.quality.${q}`)}</StatusBadge>}
                          {p.flags && <span className="ml-1.5 text-muted-foreground">{p.flags}</span>}
                        </span>
                      </TableCell>
                      <TableCell className="text-muted-foreground max-sm:hidden!">{cause(p.cause)}</TableCell>
                      <TableCell className="whitespace-nowrap text-muted-foreground">{p.source_time ? new Date(p.source_time).toLocaleString(i18n.language) : '–'}</TableCell>
                      <TableCell className="text-right">
                        <TagCell imported={p.imported} can={isAdmin} busy={importTags.isPending} onMake={() => importTags.mutate([p.address])} name={p.address} />
                      </TableCell>
                    </TableRow>
                  );
                })}
              </PointTable>
            )}
          <DataTablePagination {...pager} />
        </div>
      </ScanPanel>
    </DiscoveryDialog>
  );
}

function LinkState({ link }: { link: TelecontrolLink | null | undefined }) {
  const { t, i18n } = useTranslation();
  if (!link) return <p className="text-sm text-muted-foreground">{t('telecontrol.panel.no_link')}</p>;
  return (
    <>
      <Facts items={[
        [t('telecontrol.panel.link'), <StatusBadge key="s" tone={link.connected ? 'good' : 'critical'}>{t(link.connected ? 'telecontrol.panel.connected' : 'telecontrol.panel.disconnected')}</StatusBadge>],
        [t('telecontrol.panel.address'), link.address && <span className="font-mono">{link.address}</span>],
        [t('telecontrol.panel.last_rx'), shortTime(link.last_rx, i18n.language)],
        [t('telecontrol.panel.events'), link.events.toLocaleString(i18n.language)],
        [t('telecontrol.panel.lag'), formatLag(link.lag_ms)],
        [t('telecontrol.panel.backlog'), formatBytes(link.spool_bytes)],
      ]} />
      {link.info && <Alert variant="destructive"><AlertTriangle aria-hidden /><AlertDescription className="break-words">{link.info}</AlertDescription></Alert>}
    </>
  );
}
