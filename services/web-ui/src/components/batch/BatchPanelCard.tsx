import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

import { batchApi, type PhaseRun } from '@/api/batch';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { STATE_TONE } from '@/lib/batch';
import { RangeBar } from '@/components/ui/range-bar';
import { WorkPanel } from '@/components/mes/WorkPanel';
import { CommandBar, ConfirmDialog, ProcedureView } from './BatchParts';

/** The operator panel's batch: what runs on the machine (a unit), its
 * phases there, the prompts to confirm and the commands, with big buttons. */
export function BatchPanelCard({ asset }: { asset: number }) {
    const { t } = useTranslation();
    const online = useOnlineStatus();
    const { data = [], isLoading } = useQuery({ queryKey: ['mes-panel', 'batch', asset], queryFn: () => batchApi.active(asset), refetchInterval: 2_000 });
    const [confirming, setConfirming] = useState<{ batch: number; phase: PhaseRun } | null>(null);
    if (isLoading || data.length === 0) return null;
    return (
        <>
            {data.map((b) => (
                <WorkPanel key={b.id} id={`panel-batch-${b.id}`} tone={STATE_TONE[b.status]} state={t(`batch.state.${b.status}`)}
                    title={<Link className="hover:underline" to={`/batches/${b.id}`}>{b.code}</Link>}
                    subtitle={`${b.recipe_name}, ${t('batch.version', { v: b.version })}`}
                    actions={<CommandBar batch={b} size="lg" disabled={!online} />}>
                    <div className="flex items-center gap-4 px-4 py-4 sm:px-5">
                        <RangeBar value={b.progress} label={t('batch.progress')} className="h-4" />
                        <span className="shrink-0 whitespace-nowrap text-xl font-semibold">{t('batch.phases_of', { done: b.phases_done, total: b.phases_total })}</span>
                    </div>
                    <ProcedureView batch={b} onlyUnit={asset} compact onConfirm={online ? (p) => setConfirming({ batch: b.id, phase: p }) : undefined} />
                </WorkPanel>
            ))}
            {confirming && (() => {
                const b = data.find((x) => x.id === confirming.batch);
                return b ? <ConfirmDialog batch={b} phase={confirming.phase} onClose={() => setConfirming(null)} /> : null;
            })()}
        </>
    );
}
