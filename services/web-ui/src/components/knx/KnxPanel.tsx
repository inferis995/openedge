import { useMemo, useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { knxApi, KNX_DPTS, fileToBase64, guessDpt, type KnxAddress, type KnxImportResult, type KnxSeen } from '@/api/knx';
import { DiscoveryDialog, PointTable, ScanPanel, TagCell } from '@/components/gateways/discovery';
import { useNotice, type NoticeState, type PanelProps } from '@/components/gateways/discoveryState';
import { Network, Upload } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { TableCell, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { usePagination } from '@/hooks/useDataTable';
import { useAuthStore } from '@/stores/useAuthStore';

// A KNX gateway's group addresses: picked from what the bus monitor saw, or
// from the ETS project export, made into tags.
export function KnxPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t } = useTranslation();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();
  const monitor = <BusMonitor gatewayId={gatewayId} open={open} canImport={isAdmin} state={state} />;

  return (
    <DiscoveryDialog title={t('knx.panel.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      {isAdmin ? (
        <Tabs defaultValue="monitor">
          <TabsList>
            <TabsTrigger value="monitor">{t('knx.panel.monitor_title')}</TabsTrigger>
            <TabsTrigger value="ets">{t('knx.panel.ets_title')}</TabsTrigger>
          </TabsList>
          <TabsContent value="monitor">{monitor}</TabsContent>
          <TabsContent value="ets" forceMount className="data-[state=inactive]:hidden"><EtsImport gatewayId={gatewayId} state={state} /></TabsContent>
        </Tabs>
      ) : monitor}
    </DiscoveryDialog>
  );
}

function EtsImport({ gatewayId, state }: { gatewayId: number; state: NoticeState }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const [file, setFile] = useState<{ name: string; b64: string } | null>(null);
  const [preview, setPreview] = useState<KnxImportResult | null>(null);

  const load = useMutation({
    mutationFn: async (f: File) => {
      const b64 = await fileToBase64(f);
      setFile({ name: f.name, b64 });
      return knxApi.importETS(gatewayId, b64, true);
    },
    onSuccess: (r) => { state.clear(); setPreview(r); },
    onError: (e) => { setPreview(null); state.fail(e); },
  });
  const commit = useMutation({
    mutationFn: () => knxApi.importETS(gatewayId, file?.b64 ?? '', false),
    onSuccess: (r) => {
      state.imported(r);
      setPreview(null);
      setFile(null);
      void qc.invalidateQueries({ queryKey: ['knx-seen', gatewayId] });
      void qc.invalidateQueries({ queryKey: ['tags'] });
    },
    onError: state.fail,
  });
  const existing = preview?.existing ?? {};
  const rows = useMemo<(KnxAddress & { unsupported?: boolean })[]>(() => [
    ...(preview?.addresses ?? []),
    ...(preview?.unsupported ?? []).map((a) => ({ ...a, unsupported: true })),
  ], [preview]);
  const pager = usePagination(rows);
  const fresh = (preview?.addresses ?? []).filter((a) => !existing[a.address]).length;
  const pick = <T extends 'default' | 'outline'>(variant: T) => (
    <Button variant={variant} onClick={() => input.current?.click()} disabled={load.isPending}>
      <Upload size={16} aria-hidden /> {load.isPending ? t('knx.panel.ets_reading') : t(preview ? 'knx.panel.ets_other' : 'knx.panel.ets_pick')}
    </Button>
  );

  return (
    <div>
      <input ref={input} type="file" accept=".csv,.xml,.txt" className="hidden" aria-label={t('knx.panel.ets_pick')} tabIndex={-1}
        onChange={(e) => { const f = e.target.files?.[0]; if (f) load.mutate(f); e.target.value = ''; }} />
      {!preview ? (
        <EmptyState icon={Upload} title={t('knx.panel.ets_empty')} description={t('knx.panel.ets_hint')} action={pick('default')} />
      ) : (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
            <div className="min-w-0 flex-1 basis-60">
              <p className="break-words font-semibold">{file?.name}</p>
              <p className="text-sm text-muted-foreground">
                {t('knx.panel.ets_found', { total: preview.addresses?.length ?? 0, fresh, unsupported: preview.unsupported?.length ?? 0 })}
              </p>
            </div>
            <div className="flex items-center gap-2 max-sm:w-full max-sm:flex-col max-sm:items-stretch">
              {pick('outline')}
              <Button onClick={() => commit.mutate()} disabled={commit.isPending || fresh === 0}>{t('knx.panel.ets_import', { count: fresh })}</Button>
            </div>
          </div>
          <PointTable heads={[
            { label: t('knx.panel.col_address') }, { label: t('knx.panel.col_name') }, { label: t('knx.panel.col_path') },
            { label: t('knx.panel.col_dpt') }, { label: t('knx.panel.col_tag') },
          ]}>
            {pager.visible.map((a) => (
              <TableRow key={a.address} className={a.unsupported ? 'text-muted-foreground' : undefined}>
                <TableCell className="font-mono">{a.address}</TableCell>
                <TableCell className={a.unsupported ? undefined : 'font-medium'}>{a.name}</TableCell>
                <TableCell className="text-muted-foreground">{a.path}</TableCell>
                {a.unsupported
                  ? <TableCell colSpan={2} className="max-sm:justify-start! max-sm:text-left!">{a.raw_dpt ? t('knx.panel.no_dpt', { dpt: a.raw_dpt }) : t('knx.panel.missing_dpt')}</TableCell>
                  : (
                    <>
                      <TableCell>{a.dpt}{a.unit && <span className="text-muted-foreground"> {a.unit}</span>}</TableCell>
                      <TableCell className="text-muted-foreground">{existing[a.address] ? t('knx.panel.already', { tag: existing[a.address] }) : t('knx.panel.new_tag')}</TableCell>
                    </>
                  )}
              </TableRow>
            ))}
          </PointTable>
          <DataTablePagination {...pager} />
        </div>
      )}
    </div>
  );
}

function BusMonitor({ gatewayId, open, canImport, state }: { gatewayId: number; open: boolean; canImport: boolean; state: NoticeState }) {
  const { t, i18n } = useTranslation();
  const qc = useQueryClient();
  const [filter, setFilter] = useState('');
  const [dpts, setDpts] = useState<Record<string, string>>({});
  const query = useQuery({
    queryKey: ['knx-seen', gatewayId],
    queryFn: () => knxApi.seen(gatewayId),
    enabled: open,
    refetchInterval: open ? 10000 : false,
  });
  const seen = useMemo(() => query.data ?? [], [query.data]);
  const add = useMutation({
    mutationFn: (s: KnxSeen) => knxApi.importPoints(gatewayId, [{ address: s.address, dpt: dpts[s.address] ?? guessDpt(s) }]),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['knx-seen', gatewayId] });
    },
    onError: state.fail,
  });
  const shown = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return f ? seen.filter((s) => s.address.includes(f) || (s.tag_alias ?? '').toLowerCase().includes(f)) : seen;
  }, [seen, filter]);
  const pager = usePagination(shown);

  return (
    <ScanPanel query={query} count={seen.length} icon={Network}
      text={{ summary: t('knx.panel.addresses', { count: seen.length }), note: t('knx.panel.monitor_hint'), never: t('knx.panel.monitor_empty'), hint: t('knx.panel.monitor_empty_hint') }}>
      <div className="space-y-3">
        <Toolbar>
          <SearchInput value={filter} onValueChange={(v) => { setFilter(v); pager.setPage(0); }} placeholder={t('knx.panel.search')} className="sm:w-80" />
        </Toolbar>
        {shown.length === 0
          ? <p className="rounded-lg border px-4 py-8 text-center text-sm text-muted-foreground">{t('empty.no_match')}</p>
          : (
            <PointTable heads={[
              { label: t('knx.panel.col_address') }, { label: t('knx.panel.col_last') }, { label: t('knx.panel.col_source') },
              { label: t('knx.panel.col_count'), right: true }, { label: t('knx.panel.col_tag') }, { label: t('common.actions'), silent: true },
            ]}>
              {pager.visible.map((s) => (
                <TableRow key={s.address}>
                  <TableCell className="font-mono font-medium">{s.address}</TableCell>
                  <TableCell>
                    <span>
                      {s.last_service && t(`knx.service.${s.last_service}`, { defaultValue: s.last_service })}
                      {s.last_raw && <span className="ml-2 font-mono text-muted-foreground">{s.last_raw}</span>}
                      {s.small && <span className="text-muted-foreground"> (bit)</span>}
                    </span>
                  </TableCell>
                  <TableCell className="font-mono text-muted-foreground max-sm:hidden!">{s.last_source}</TableCell>
                  <TableCell className="text-right max-sm:hidden!">{s.telegrams.toLocaleString(i18n.language)}</TableCell>
                  <TableCell>
                    {s.tag_alias ? <span className="font-medium">{s.tag_alias}</span> : canImport ? (
                      <NativeSelect value={dpts[s.address] ?? guessDpt(s)} onChange={(e) => setDpts((d) => ({ ...d, [s.address]: e.target.value }))}
                        aria-label={t('knx.panel.dpt_of', { address: s.address })} className="-my-1 w-56 max-sm:w-52">
                        {KNX_DPTS.map((d) => <option key={d.value} value={d.value}>{t(`knx.dpt.${d.value.replace('.', '_')}`, { defaultValue: d.label })}</option>)}
                      </NativeSelect>
                    ) : <span className="text-muted-foreground">–</span>}
                  </TableCell>
                  <TableCell className="text-right">
                    <TagCell imported={!!s.tag_alias} can={canImport} busy={add.isPending} onMake={() => add.mutate(s)} name={s.address} />
                  </TableCell>
                </TableRow>
              ))}
            </PointTable>
          )}
        <DataTablePagination {...pager} />
      </div>
    </ScanPanel>
  );
}
