import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { FlaskConical } from '@/components/icons';

import { batchApi, type PhaseRun } from '@/api/batch';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { STATE_CARD } from '@/lib/batch';
import { Progress } from '@/components/mes/common';
import { BatchStateBadge, CommandBar, ConfirmDialog, ProcedureView } from './BatchParts';
import { cn } from '@/lib/utils';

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
                <section key={b.id} className={cn('space-y-3 rounded-lg border-2 p-4', STATE_CARD[b.status])} aria-labelledby={`panel-batch-${b.id}`}>
                    <div className="flex flex-wrap items-start justify-between gap-3">
                        <div className="min-w-0">
                            <h2 id={`panel-batch-${b.id}`} className="flex flex-wrap items-center gap-3 text-2xl font-semibold">
                                <FlaskConical className="size-6" aria-hidden />{b.code} <BatchStateBadge state={b.status} />
                            </h2>
                            <p className="text-muted-foreground">{b.recipe_code} {b.recipe_name} · v{b.version} · <Link className="underline" to={`/batches/${b.id}`}>{t('batch.panel.open')}</Link></p>
                        </div>
                        <CommandBar batch={b} size="lg" disabled={!online} />
                    </div>
                    <div className="flex items-center gap-2"><Progress value={b.progress} /><span className="text-sm tabular-nums">{b.phases_done}/{b.phases_total}</span></div>
                    <ProcedureView batch={b} onlyUnit={asset} compact onConfirm={online ? (p) => setConfirming({ batch: b.id, phase: p }) : undefined} />
                </section>
            ))}
            {confirming && (() => {
                const b = data.find((x) => x.id === confirming.batch);
                return b ? <ConfirmDialog batch={b} phase={confirming.phase} onClose={() => setConfirming(null)} /> : null;
            })()}
        </>
    );
}
