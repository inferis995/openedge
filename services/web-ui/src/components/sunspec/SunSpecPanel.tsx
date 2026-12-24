import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { sunspecApi } from '@/api/utility';
import { DiscoveryDialog, Facts, Reading, ScanPanel, SourceList, SourceNote, SourceRow } from '@/components/gateways/discovery';
import { scanRunning, useNotice, type PanelProps } from '@/components/gateways/discoveryState';
import { PlugZap } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { useAuthStore } from '@/stores/useAuthStore';

// A 32-bit float carries noise after the sixth figure; a counter's units are all real.
const tidy = (v: number) => (Math.abs(v) >= 1e6 ? Math.round(v) : Number(v.toPrecision(6)));

// A SunSpec device on a Modbus gateway: walk its model chain, read the
// models, import a model's monitoring points as tags.
export function SunSpecPanel({ gatewayId, gatewayName, open, onClose }: PanelProps) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const isAdmin = useAuthStore().isAdmin();
  const state = useNotice();
  const query = useQuery({
    queryKey: ['sunspec', gatewayId],
    queryFn: () => sunspecApi.models(gatewayId),
    enabled: open,
    refetchInterval: (q) => (open && scanRunning(q.state.data?.discovery?.status) ? 2000 : false),
  });
  const discover = useMutation({
    mutationFn: () => sunspecApi.discover(gatewayId),
    onSuccess: () => { state.clear(); void qc.invalidateQueries({ queryKey: ['sunspec', gatewayId] }); },
    onError: state.fail,
  });
  const importModel = useMutation({
    mutationFn: (model: number) => sunspecApi.import(gatewayId, [model]),
    onSuccess: state.imported,
    onError: state.fail,
  });
  const dev = query.data?.device;
  const models = query.data?.models ?? [];
  return (
    <DiscoveryDialog title={t('sunspec.title')} gatewayName={gatewayName} open={open} onClose={onClose} state={state}>
      <ScanPanel query={query} scan={query.data?.discovery} count={models.length} icon={PlugZap}
        action={isAdmin && { label: t('sunspec.discover'), run: () => discover.mutate(), pending: discover.isPending }}
        text={{
          summary: t('sunspec.models', { count: models.length }),
          never: t('sunspec.never'), none: t('sunspec.none'), hint: t('sunspec.hint'),
          running: t('sunspec.running'), failed: t('sunspec.failed'),
        }}
        facts={<Facts items={[
          [t('sunspec.manufacturer'), dev?.manufacturer], [t('sunspec.device_model'), dev?.model],
          [t('sunspec.serial'), dev?.serial && <span className="font-mono">{dev.serial}</span>],
        ]} />}>
        <SourceList items={models} idOf={(m) => String(m.address)} textOf={(m) => `${m.id} ${m.name}`} initiallyOpen={(m) => m.points.some((p) => p.implemented)}>
          {(m, row) => {
            const points = m.points.filter((p) => p.implemented);
            return (
              <SourceRow {...row} name={m.name || t('sunspec.unknown')} error={m.error}
                detail={t('sunspec.model_at', { id: m.id, address: m.address, length: m.length })}
                count={points.length > 0 && t('sunspec.points', { count: points.length })}
                actions={isAdmin && m.known && m.id !== 1 && (
                  <Button size="sm" variant="outline" onClick={() => importModel.mutate(m.id)} disabled={importModel.isPending}>{t('sunspec.import')}</Button>
                )}>
                {points.length === 0 ? <SourceNote>{t('sunspec.no_points')}</SourceNote> : (
                  <DetailList columns={3} className="py-1 pl-11 pr-4 max-sm:pl-4">
                    {points.map((p) => (
                      <DetailItem key={p.point} label={<span>{p.label} <span className="font-mono text-xs">{p.point}</span></span>} className="last:border-b">
                        <Reading value={p.text ?? tidy(p.value)} unit={p.text ? undefined : p.units} />
                      </DetailItem>
                    ))}
                  </DetailList>
                )}
              </SourceRow>
            );
          }}
        </SourceList>
      </ScanPanel>
    </DiscoveryDialog>
  );
}
