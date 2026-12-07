// The operations of an order's routing in the order's detail: sequence,
// machine, standards, state, quantities and OEE of each, and its actions.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';

import { mesOperationsApi, type OperationAction, type RoutedOrder } from '@/api/mesOperations';
import { showApiError } from '@/lib/api-error-handler';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { formatDuration } from '@/lib/mes';
import { fmtNum, pct } from '@/lib/mesFormat';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { DataTableToolbar } from '@/components/ui/data-table';
import { OperationActions, OperationStatusBadge } from '@/components/mes/OperationParts';

export function OrderOperations({ order }: { order: RoutedOrder }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const routed = (order.operations ?? 0) > 0;
    const { data: ops = [] } = useQuery({
        queryKey: ['mes-order-operations', order.id],
        queryFn: () => mesOperationsApi.list(order.id),
        enabled: routed,
        refetchInterval: 5_000,
    });
    const act = useMutation({
        mutationFn: ({ op, a }: { op: number; a: OperationAction }) => mesOperationsApi.action(order.id, op, a),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-order-operations', order.id] });
            qc.invalidateQueries({ queryKey: ['mes-order', order.id] });
            qc.invalidateQueries({ queryKey: ['mes-orders'] });
        },
        onError: (e) => showApiError(e, t('mesRouting.action_failed')),
    });
    const online = useOnlineStatus();
    if (!routed) return null;
    const closed = order.status === 'closed';
    return (
        <section className="space-y-2" aria-labelledby="order-operations">
            <DataTableToolbar filters={<h2 id="order-operations" className="font-semibold">{t('mesRouting.title')}</h2>}
                actions={<span className="text-sm text-muted-foreground">{t('mesRouting.count', { count: ops.length })}</span>} />
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('mesRouting.seq')}</TableHead>
                            <TableHead>{t('mesRouting.operation')}</TableHead>
                            <TableHead>{t('mesRouting.machine')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.standards')}</TableHead>
                            <TableHead>{t('mesRouting.state')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.good')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.scrap')}</TableHead>
                            <TableHead className="text-right">OEE</TableHead>
                            <TableHead className="text-right">{t('mesRouting.run_time')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {ops.map((op) => (
                            <TableRow key={op.id}>
                                <TableCell className="tabular-nums">{op.external_ref || String(op.seq).padStart(4, '0')}</TableCell>
                                <TableCell className="font-medium">{op.name}</TableCell>
                                <TableCell>{op.asset_name || op.work_center || <span className="text-muted-foreground">{t('mesRouting.no_machine')}</span>}</TableCell>
                                <TableCell className="whitespace-nowrap text-right text-xs tabular-nums text-muted-foreground">
                                    {t('mesRouting.setup_run', { setup: formatDuration(op.setup_s), run: fmtNum(op.run_s, 2) })}
                                </TableCell>
                                <TableCell><OperationStatusBadge status={op.status} /></TableCell>
                                <TableCell className="text-right tabular-nums">{fmtNum(op.good_qty)} / {fmtNum(op.quantity)}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmtNum(op.scrap_qty)}</TableCell>
                                <TableCell className="text-right tabular-nums">{pct(op.oee?.oee)}{op.oee?.oee != null && ' %'}</TableCell>
                                <TableCell className="text-right tabular-nums">{formatDuration(op.active_seconds)}</TableCell>
                                <TableCell>
                                    {!closed && <OperationActions status={op.status} last={op.last} name={op.name} busy={!online || act.isPending}
                                        onAction={(a) => act.mutate({ op: op.id, a })} />}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </section>
    );
}
