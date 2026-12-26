import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { mesApi, type ConnectionTest, type Connector } from '@/api/mes';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { fmtNum } from '@/lib/mesFormat';
import type { StatusTone } from '@/lib/status';

const TONE: Record<ConnectionTest['steps'][number]['status'], StatusTone> = { ok: 'good', failed: 'critical', skipped: 'neutral' };

/** Tries the connector as soon as it opens: nothing is imported, nothing is sent. */
export function ConnectionTestDialog({ connector, onClose }: { connector: Connector; onClose: () => void }) {
    const { t } = useTranslation();
    const { data, isFetching, error, refetch } = useQuery({
        queryKey: ['mes-erp-test', connector.id], queryFn: () => mesApi.testConnector(connector.id), gcTime: 0, staleTime: Infinity, retry: false, refetchOnWindowFocus: false,
    });
    // The server says why nothing was tried in English; the two cases have words of their own here.
    const why = (s: ConnectionTest['steps'][number]) => (s.status !== 'skipped' ? s.detail
        : s.detail?.startsWith('not tried') ? t('erpx.test.not_tried') : t('erpx.test.no_address'));
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="max-h-[90dvh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t('erpx.test.title', { name: connector.name })}</DialogTitle>
                    <DialogDescription>{t('erpx.test.help')}</DialogDescription>
                </DialogHeader>
                <QueryState isLoading={isFetching} error={error} onRetry={() => void refetch()}>
                    <ul className="divide-y rounded-lg border">
                        {data?.steps.map((s) => (
                            <li key={s.step} className="space-y-2 p-3">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                    <span className="font-medium">{t(`erpx.test.step.${s.step}`)}</span>
                                    <StatusBadge tone={TONE[s.status]}>{t(`erpx.test.status.${s.status}`)}</StatusBadge>
                                </div>
                                {s.detail && <p className="break-words text-sm text-muted-foreground">{why(s)}</p>}
                                {s.status === 'ok' && s.step === 'orders' && <p className="text-sm text-muted-foreground">{t('erpx.test.records', { count: s.records ?? 0 })}</p>}
                                {!!s.sample?.length && (
                                    <Table>
                                        <TableHeader><TableRow>
                                            <TableHead>{t('erpx.order')}</TableHead><TableHead>{t('erpx.test.item')}</TableHead><TableHead className="text-right">{t('erpx.test.quantity')}</TableHead>
                                        </TableRow></TableHeader>
                                        <TableBody>
                                            {s.sample.map((o, i) => (
                                                <TableRow key={`${o.code}-${i}`}>
                                                    <TableCell className="align-top"><div className="min-w-0"><span className="font-medium">{o.code || t('erpx.test.no_code')}</span>
                                                        {o.error && <p className="break-words text-xs text-status-critical">{o.error}</p>}</div></TableCell>
                                                    <TableCell className="align-top">{o.item ?? ''}</TableCell>
                                                    <TableCell className="text-right align-top">{o.quantity === undefined ? '' : fmtNum(o.quantity)}</TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                )}
                            </li>
                        ))}
                    </ul>
                </QueryState>
                <DialogFooter>
                    <Button variant="outline" disabled={isFetching} onClick={() => void refetch()}>{t('erpx.test.again')}</Button>
                    <Button onClick={onClose}>{t('common.close')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
