import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Pencil, Thermometer, Trash2 } from '@/components/icons';

import { haccpApi, type CCP } from '@/api/compliance';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import CcpForm from './CcpForm';
import { fmtLimits, fmtSpan } from './haccpText';

/** The control points as they are set up. `edit` is held by the page, whose button opens a new one. */
export default function HaccpPoints({ edit, setEdit, onNew }: { edit: Partial<CCP> | null; setEdit: (c: Partial<CCP> | null) => void; /** Absent: who looks cannot change them. */ onNew?: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const admin = !!onNew;
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['haccp-ccps'], queryFn: haccpApi.ccps });
    const refresh = () => { qc.invalidateQueries({ queryKey: ['haccp-ccps'] }); qc.invalidateQueries({ queryKey: ['haccp-status'] }); };
    const save = useMutation({ mutationFn: () => haccpApi.saveCCP(edit!), onSuccess: () => { refresh(); setEdit(null); }, onError: (e) => showApiError(e, t('compliance.save_failed')) });
    const del = useMutation({ mutationFn: (id: number) => haccpApi.deleteCCP(id), onSuccess: refresh, onError: (e) => showApiError(e, t('haccp.delete_failed')) });
    const remove = async (c: CCP) => {
        if (await confirmAction({ title: t('haccp.delete_confirm', { name: c.name }), description: t('haccp.delete_hint'), confirmLabel: t('haccp.delete'), destructive: true })) del.mutate(c.id);
    };
    const actions = (c: CCP) => (
        <RowActions label={c.name} actions={[
            { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => setEdit(c) },
            { id: 'delete', label: t('common.delete'), icon: Trash2, onSelect: () => void remove(c), destructive: true, separatorBefore: true },
        ]} />
    );
    const noLimit = !!edit && edit.limit_min == null && edit.limit_max == null;
    const crossed = !!edit && edit.limit_min != null && edit.limit_max != null && edit.limit_min > edit.limit_max;
    const problem = !edit ? '' : !edit.name ? t('haccp.need_name') : noLimit ? t('vx.ccp.need_limit') : crossed ? t('vx.ccp.range_invalid') : '';
    return (
        <div className="space-y-3">
            <p className="max-w-[80ch] text-sm text-muted-foreground">{t('vx.ccp.help')}</p>
            <QueryState isLoading={isLoading} error={list.length ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 ? <EmptyState icon={Thermometer} title={t('haccp.empty')} description={t('haccp.empty_hint')} action={onNew && <Button variant="outline" onClick={onNew}>{t('haccp.new')}</Button>} /> : <>
                        <ul className="divide-y sm:hidden">
                            {list.map((c) => (
                                <li key={c.id} className="flex items-start gap-2 py-3 pl-4 pr-2 text-sm">
                                    <div className="min-w-0 flex-1 space-y-0.5">
                                        <p className="text-base font-medium">{c.name}</p>
                                        <p className="text-muted-foreground">{[c.location, t(`haccp.kind.${c.kind}`)].filter(Boolean).join(', ')}</p>
                                        <p>{fmtLimits(c, i18n.language, t)} {c.unit}, {t('vx.ccp.every', { time: fmtSpan(c.interval_minutes, i18n.language) }).toLowerCase()}</p>
                                        <p>{c.tag_id ? c.tag_alias : t('haccp.manual')}</p>
                                        {!c.enabled && <StatusBadge tone="neutral">{t('vx.ccp.off')}</StatusBadge>}
                                    </div>
                                    {admin && actions(c)}
                                </li>
                            ))}
                        </ul>
                        <div className="max-sm:hidden"><Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('haccp.ccp')}</TableHead><TableHead>{t('haccp.kind_label')}</TableHead><TableHead>{t('haccp.hazard')}</TableHead>
                                <TableHead className="text-right">{t('haccp.limits')}</TableHead><TableHead>{t('haccp.source')}</TableHead><TableHead>{t('haccp.every')}</TableHead>{admin && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                            </TableRow></TableHeader>
                            <TableBody>
                                {list.map((c) => (
                                    <TableRow key={c.id}>
                                        <TableCell>
                                            <div>
                                                <span className="flex flex-wrap items-center gap-x-2">
                                                    {admin ? <button type="button" className="text-left font-medium hover:underline" onClick={() => setEdit(c)}>{c.name}</button> : <span className="font-medium">{c.name}</span>}
                                                    {!c.enabled && <StatusBadge tone="neutral">{t('vx.ccp.off')}</StatusBadge>}
                                                </span>
                                                <span className="block text-xs text-muted-foreground">{c.location}</span>
                                            </div>
                                        </TableCell>
                                        <TableCell>{t(`haccp.kind.${c.kind}`)}</TableCell>
                                        <TableCell>{c.hazard || <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell className="whitespace-nowrap text-right">{fmtLimits(c, i18n.language, t)} <span className="text-xs text-muted-foreground">{c.unit}</span></TableCell>
                                        <TableCell>{c.tag_id ? c.tag_alias : t('haccp.manual')}</TableCell>
                                        <TableCell className="whitespace-nowrap">{t('vx.ccp.every', { time: fmtSpan(c.interval_minutes, i18n.language) })}</TableCell>
                                        {admin && (
                                            <TableCell>{actions(c)}</TableCell>
                                        )}
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table></div>
                    </>}
                </div>
            </QueryState>
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent className="sm:max-w-2xl">
                    <DialogHeader>
                        <DialogTitle>{edit?.id ? t('haccp.edit') : t('haccp.new')}</DialogTitle>
                        <DialogDescription>{edit?.id ? edit.name : t('haccp.new_hint')}</DialogDescription>
                    </DialogHeader>
                    {edit && <CcpForm value={edit} onChange={setEdit} />}
                    <DialogFooter className="sm:items-center">
                        {problem && <p className="text-xs text-muted-foreground max-sm:order-last sm:mr-auto">{problem}</p>}
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={save.isPending || !!problem} onClick={() => save.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
