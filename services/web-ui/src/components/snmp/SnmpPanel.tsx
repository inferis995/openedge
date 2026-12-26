import { useMemo } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { snmpApi, snmpTrapLabel, SNMP_PRESETS, type SnmpObject, type SnmpTrap } from '@/api/snmp';
import { DiscoveryDialog, Facts, PointTable, Reading, ScanPanel, SourceList, SourceRow, TagCell } from '@/components/gateways/discovery';
import { numeric, scanRunning, shortTime, useNotice, withTags, type PanelProps } from '@/components/gateways/discoveryState';
import { BellRing, Network } from '@/components/icons';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { TableCell, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { DataTablePagination } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { useAuthStore } from '@/stores/useAuthStore';

// An SNMP agent: walk it, see what it has with the tag each object makes,
// import a preset or single objects; the traps it sent.
export function SnmpPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();

  const query = useQuery({
    queryKey: ['snmp-objects', gatewayId],
    queryFn: () => snmpApi.objects(gatewayId),
    enabled: open,
    refetchInterval: (q) => (open ? (scanRunning(q.state.data?.discovery?.status) ? 2000 : 30000) : false),
  });
  const traps = useQuery({
    queryKey: ['snmp-traps', gatewayId],
    queryFn: () => snmpApi.traps(gatewayId, 200),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const discovery = query.data?.discovery;
  const objects = useMemo(() => query.data?.objects ?? [], [query.data]);
  const groups = useMemo(() => {
    const m = new Map<string, SnmpObject[]>();
    for (const o of objects) m.set(o.preset, [...(m.get(o.preset) ?? []), o]);
    return ([...SNMP_PRESETS, 'custom'] as string[]).filter((p) => m.has(p)).map((preset) => ({ preset, objects: m.get(preset) ?? [] }));
  }, [objects]);

  const walk = useMutation({
    mutationFn: () => snmpApi.discover(gatewayId, {}),
    onSuccess: () => { state.clear(); void query.refetch(); },
    onError: state.fail,
  });
  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof snmpApi.importTags>[1]) => snmpApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['snmp-objects', gatewayId] });
    },
    onError: state.fail,
  });

  return (
    <DiscoveryDialog title={t('snmp.panel.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <Tabs defaultValue="objects">
        <TabsList>
          <TabsTrigger value="objects">{t('snmp.panel.tab_objects')}</TabsTrigger>
          <TabsTrigger value="traps">{t('snmp.panel.tab_traps')} <TabCount n={traps.data?.length} /></TabsTrigger>
        </TabsList>
        <TabsContent value="objects">
          <ScanPanel query={query} scan={discovery} count={objects.length} icon={Network}
            action={isAdmin && { label: t('snmp.panel.walk'), run: () => walk.mutate(), pending: walk.isPending }}
            text={{
              summary: t('snmp.panel.objects', { count: objects.length }),
              never: t('snmp.panel.never_walked'), none: t('snmp.panel.no_objects'), hint: t('snmp.panel.walk_hint'),
              running: t('snmp.panel.walking'), failed: t('snmp.panel.walk_error'),
            }}
            facts={<Facts items={[[t('snmp.panel.agent'), discovery?.sys_name], [t('snmp.panel.descr'), discovery?.sys_descr]]} />}>
            <SourceList items={groups} idOf={(g) => g.preset} textOf={(g) => g.preset} initiallyOpen={objects.length <= 25}>
              {(g, row) => (
                <SourceRow {...row} name={t(`snmp.preset.${g.preset}`)}
                  count={withTags(t('snmp.panel.objects', { count: g.objects.length }), g.objects.filter((o) => o.imported).length, t)}
                  actions={isAdmin && g.preset !== 'custom' && (
                    <Button size="sm" variant="outline" disabled={importTags.isPending} onClick={() => importTags.mutate({ presets: [g.preset] })}>
                      {t('snmp.panel.import_preset')}
                    </Button>
                  )}>
                  <ObjectTable objects={g.objects} can={isAdmin} busy={importTags.isPending} onMake={(oid) => importTags.mutate({ points: [{ oid }] })} />
                </SourceRow>
              )}
            </SourceList>
          </ScanPanel>
        </TabsContent>
        <TabsContent value="traps">
          <ScanPanel query={traps} count={traps.data?.length ?? 0} icon={BellRing}
            text={{ summary: t('snmp.panel.traps', { count: traps.data?.length ?? 0 }), note: t('snmp.panel.traps_hint'), never: t('snmp.panel.no_traps'), hint: t('snmp.panel.traps_empty_hint') }}>
            <TrapTable traps={traps.data ?? []} />
          </ScanPanel>
        </TabsContent>
      </Tabs>
    </DiscoveryDialog>
  );
}

const TabCount = ({ n }: { n?: number }) => (n ? <span className="font-normal text-muted-foreground">{n}</span> : null);

function ObjectTable({ objects, can, busy, onMake }: { objects: SnmpObject[]; can: boolean; busy: boolean; onMake: (oid: string) => void }) {
  const { t } = useTranslation();
  const pager = usePagination(objects);
  return (
    <>
      <PointTable nested heads={[
        { label: t('snmp.panel.col_name') }, { label: t('snmp.panel.col_value'), right: true },
        { label: t('snmp.panel.col_code') }, { label: t('common.actions'), silent: true },
      ]}>
        {pager.visible.map((o) => (
          <TableRow key={o.oid}>
            <TableCell>
              <span className="inline-flex flex-wrap items-center gap-x-2">
                <span className="font-medium">{o.alias}</span>
                {o.suggested && <Badge variant="muted">{t('snmp.panel.suggested')}</Badge>}
              </span>
            </TableCell>
            <TableCell className="text-right">{o.data_type === 'STRING' ? <Reading value={o.value} /> : <Reading value={numeric(o.value)} unit={o.unit} />}</TableCell>
            <TableCell className="break-all font-mono text-muted-foreground">{o.code}</TableCell>
            <TableCell className="text-right"><TagCell imported={o.imported} can={can} busy={busy} onMake={() => onMake(o.oid)} name={o.alias} /></TableCell>
          </TableRow>
        ))}
      </PointTable>
      <div className="px-3"><DataTablePagination {...pager} /></div>
    </>
  );
}

function TrapTable({ traps }: { traps: SnmpTrap[] }) {
  const { t, i18n } = useTranslation();
  const pager = usePagination(traps);
  return (
    <div>
      <PointTable heads={[
        { label: t('snmp.panel.col_time') }, { label: t('snmp.panel.col_trap') }, { label: t('snmp.panel.col_source') }, { label: t('snmp.panel.col_alarm') },
      ]}>
        {pager.visible.map((tr) => (
          <TableRow key={tr.id} className="align-top">
            <TableCell className="whitespace-nowrap">{shortTime(tr.received_at, i18n.language)}</TableCell>
            <TableCell>
              <div className="min-w-0">
                <span className={tr.trap_name ? 'font-medium' : 'break-all font-mono'}>{snmpTrapLabel(tr)}</span>
                {tr.varbinds.map((v) => (
                  <span key={v.oid} className="block text-xs text-muted-foreground"><span className="break-all font-mono">{v.name || v.oid}</span>: {v.value}</span>
                ))}
              </div>
            </TableCell>
            <TableCell>
              <div>
                <span className="font-mono">{tr.source}</span>
                <span className="block text-xs text-muted-foreground">SNMP v{tr.version}{tr.inform && `, ${t('snmp.panel.inform')}`}</span>
              </div>
            </TableCell>
            <TableCell>
              {tr.alarm_key ? (
                <div>
                  <span className="font-medium">{tr.alarm_key}</span>
                  <span className="block text-xs text-muted-foreground">{t(`snmp.action.${tr.action ?? 'event'}`)}</span>
                </div>
              ) : <span className="text-muted-foreground">–</span>}
            </TableCell>
          </TableRow>
        ))}
      </PointTable>
      <DataTablePagination {...pager} />
    </div>
  );
}
