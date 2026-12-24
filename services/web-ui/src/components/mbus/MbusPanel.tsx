import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { mbusApi } from '@/api/mbus';
import { DiscoveryDialog, ScanPanel, SourceList, SourceRow } from '@/components/gateways/discovery';
import { scanRunning, useNotice, withTags, type PanelProps } from '@/components/gateways/discoveryState';
import { Gauge } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { useAuthStore } from '@/stores/useAuthStore';
import { MeterRecords } from './MeterRecords';
import { mediumName } from './meterNames';

// The meters of an M-Bus segment: scan the bus, see each meter's records as
// it last answered, make tags of them.
export function MbusPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();

  const query = useQuery({
    queryKey: ['mbus-meters', gatewayId],
    queryFn: () => mbusApi.meters(gatewayId),
    enabled: open,
    refetchInterval: (q) => (open ? (scanRunning(q.state.data?.discovery?.status) ? 2000 : 30000) : false),
  });
  const meters = query.data?.meters ?? [];

  const scan = useMutation({
    mutationFn: () => mbusApi.discover(gatewayId, { mode: 'both' }),
    onSuccess: () => { state.clear(); void query.refetch(); },
    onError: state.fail,
  });
  const importTags = useMutation({
    mutationFn: (body: Parameters<typeof mbusApi.importTags>[1]) => mbusApi.importTags(gatewayId, body),
    onSuccess: (r) => {
      state.imported(r);
      void qc.invalidateQueries({ queryKey: ['mbus-meters', gatewayId] });
    },
    onError: state.fail,
  });

  return (
    <DiscoveryDialog title={t('mbus.panel.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <ScanPanel query={query} scan={query.data?.discovery} count={meters.length} icon={Gauge}
        action={isAdmin && { label: t('mbus.panel.scan'), run: () => scan.mutate(), pending: scan.isPending }}
        text={{
          summary: t('mbus.panel.meters', { count: meters.length }),
          never: t('mbus.panel.never_scanned'), none: t('mbus.panel.no_meters'), hint: t('mbus.panel.scan_hint'),
          running: t('mbus.panel.scanning'), runningHint: t('mbus.panel.scanning_hint'), failed: t('mbus.panel.scan_error'),
        }}>
        <SourceList items={meters} idOf={(m) => m.address} search={t('mbus.panel.search')}
          textOf={(m) => `${m.address} ${m.secondary} ${m.manufacturer} ${mediumName(m.medium_name, t)}`}>
          {(m, row) => {
            const records = m.records ?? [];
            return (
              <SourceRow {...row} name={m.secondary || m.address} error={m.error}
                detail={[mediumName(m.medium_name, t), m.manufacturer,
                  m.primary != null && m.primary > 0 ? t('mbus.panel.primary', { p: m.primary }) : t('mbus.panel.secondary_only')].filter(Boolean).join(', ')}
                count={withTags(t('mbus.panel.values', { count: records.length }), m.imported.length, t)}
                actions={isAdmin && (
                  <Button size="sm" variant="outline" onClick={() => importTags.mutate({ meters: [m.address] })} disabled={importTags.isPending}>
                    {t('mbus.panel.import_meter')}
                  </Button>
                )}>
                <MeterRecords address={m.address} records={records} imported={m.imported} can={isAdmin} busy={importTags.isPending}
                  onMake={(record) => importTags.mutate({ points: [{ address: m.address, record }] })} />
              </SourceRow>
            );
          }}
        </SourceList>
      </ScanPanel>
    </DiscoveryDialog>
  );
}
