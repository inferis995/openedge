// The operations of an order's routing in the order's detail: sequence,
// machine, standards, state, quantities and OEE of each, and its actions.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { SlidersHorizontal } from '@/components/icons';
import { useTranslation } from 'react-i18next';

import { mesOperationsApi, type OperationAction, type RoutedOrder } from '@/api/mesOperations';
import { showApiError } from '@/lib/api-error-handler';
import { useOnlineStatus } from '@/hooks/useOnlineStatus';
import { useProductionAccess } from '@/hooks/useProductionAccess';
import { useWaitingEntry } from '@/hooks/useQuantityEntry';
import { formatDuration } from '@/lib/mes';
import { fmtNum, pct } from '@/lib/mesFormat';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { OperationActions, OperationStatusBadge } from '@/components/mes/OperationParts';
import { IconButton } from '@/components/ui/icon-button';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { useCustomFields } from '@/hooks/useCustomFields';
import { fieldLabel } from '@/lib/customFields';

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
        mutationFn: ({ op, a, reason }: { op: number; a: OperationAction; reason?: string }) => mesOperationsApi.action(order.id, op, a, reason),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-order-operations', order.id] });
            qc.invalidateQueries({ queryKey: ['mes-order', order.id] });
            qc.invalidateQueries({ queryKey: ['mes-orders'] });
        },
        onError: (e) => showApiError(e, t('mesRouting.action_failed')),
    });
    const { manage, operate } = useProductionAccess();
    const online = useOnlineStatus();
    // Pieces on their way are for the operation active now.
    const waiting = useWaitingEntry(order.id);
    // The operations' own fields: a column each, changed in a dialog.
    const { defs, lang } = useCustomFields('order_operation', routed);
    const [fieldsOf, setFieldsOf] = useState<{ id: number; name: string } | null>(null);
    if (!routed) return null;
    const closed = order.status === 'closed' || order.status === 'cancelled';
    return (
        <section className="space-y-3" aria-labelledby="order-operations">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h2 id="order-operations" className="text-base font-semibold">{t('mesRouting.title')}</h2>
                <span className="text-sm text-muted-foreground">{t('mesRouting.count', { count: ops.length })}</span>
            </div>
            <div className="overflow-hidden rounded-lg border bg-card">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('mesRouting.seq')}</TableHead>
                            <TableHead>{t('mesRouting.operation')}</TableHead>
                            <TableHead>{t('mesRouting.state')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.good')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.scrap')}</TableHead>
                            <TableHead className="text-right">OEE</TableHead>
                            <TableHead className="text-right">{t('mesRouting.run_time')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.setup')}</TableHead>
                            <TableHead className="text-right">{t('mesRouting.cycle')}</TableHead>
                            {defs.map((d) => <TableHead key={d.key}>{fieldLabel(d, lang)}</TableHead>)}
                            <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {ops.map((op) => (
                            <TableRow key={op.id}>
                                <TableCell className="text-muted-foreground">{op.external_ref || String(op.seq).padStart(4, '0')}</TableCell>
                                <TableCell><div>
                                    <div className="font-medium">{op.name}</div>
                                    <div className="text-xs text-muted-foreground">{op.asset_name || op.work_center || t('mesRouting.no_machine')}</div>
                                </div></TableCell>
                                <TableCell><OperationStatusBadge status={op.status} /></TableCell>
                                <TableCell className="whitespace-nowrap text-right"><span><span className="font-medium">{fmtNum(op.good_qty)}</span> <span className="text-muted-foreground">{t('vx.panel.of', { total: fmtNum(op.quantity) })}</span></span></TableCell>
                                <TableCell className="text-right">{fmtNum(op.scrap_qty)}</TableCell>
                                <TableCell className="whitespace-nowrap text-right"><span>{pct(op.oee?.oee)}{op.oee?.oee != null && <span className="text-muted-foreground"> %</span>}</span></TableCell>
                                <TableCell className="whitespace-nowrap text-right">{formatDuration(op.active_seconds)}</TableCell>
                                <TableCell className="whitespace-nowrap text-right text-muted-foreground">{formatDuration(op.setup_s)}</TableCell>
                                <TableCell className="whitespace-nowrap text-right text-muted-foreground">{fmtNum(op.run_s, 2)} s</TableCell>
                                {defs.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={op.custom?.[d.key]} lang={lang} /></TableCell>)}
                                <TableCell className="whitespace-nowrap max-sm:[&:not(:has(button))]:hidden!">
                                    <div className="flex items-center justify-end gap-2">
                                        {!closed && operate && <OperationActions status={op.status} last={op.last} name={op.name} busy={!online || act.isPending || !!waiting}
                                            canReopen={manage} onAction={(a, reason) => act.mutate({ op: op.id, a, reason })} />}
                                        {defs.length > 0 && <IconButton size="sm" icon={SlidersHorizontal} label={`${t('customFields.card_title')}: ${op.name}`} onClick={() => setFieldsOf({ id: op.id, name: op.name })} />}
                                    </div>
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
            <Dialog open={!!fieldsOf} onOpenChange={(v) => { if (!v) setFieldsOf(null); }}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{fieldsOf?.name}</DialogTitle></DialogHeader>
                    {fieldsOf && <CustomFieldsCard entity="order_operation" id={fieldsOf.id} className="border-0"
                        onSaved={() => qc.invalidateQueries({ queryKey: ['mes-order-operations', order.id] })} />}
                </DialogContent>
            </Dialog>
        </section>
    );
}
