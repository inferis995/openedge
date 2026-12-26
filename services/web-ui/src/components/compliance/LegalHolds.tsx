import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Lock, Plus, Unlock } from '@/components/icons';

import { complianceApi, type LegalHold } from '@/api/compliance';
import { TagsField } from '@/components/automation/common';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { DATA_CLASSES } from './dataClasses';
import TabIntro from './TabIntro';
import TagNames from './TagNames';
import { stamp } from './stamp';

/** What no policy may delete, since when, by whom and why. */
export default function LegalHolds() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['ret-holds'], queryFn: () => complianceApi.holds(true) });
    const inForceFirst = [...list].sort((a, b) => Number(!!a.released_at) - Number(!!b.released_at));
    const [edit, setEdit] = useState<Partial<LegalHold> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['ret-holds'] });
    const create = useMutation({
        // Tags belong to the history: chosen and then left behind by a change of data, they would narrow the hold unseen.
        mutationFn: () => complianceApi.createHold({ ...edit!, tag_ids: edit?.data_class === 'history' ? edit.tag_ids ?? [] : [],
            from: edit?.from ? new Date(edit.from).toISOString() : null, to: edit?.to ? new Date(edit.to).toISOString() : null }),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const release = useMutation({ mutationFn: (id: number) => complianceApi.releaseHold(id), onSuccess: refresh, onError: (e) => showApiError(e, t('compliance.holds.release_failed')) });
    const add = () => setEdit({ data_class: 'history' });
    const span = (h: LegalHold) => (h.from && h.to ? t('compliance.holds.from_to', { from: fmtWhen(h.from), to: fmtWhen(h.to) })
        : h.from ? t('compliance.holds.since', { at: fmtWhen(h.from) }) : h.to ? t('compliance.holds.until', { at: fmtWhen(h.to) }) : t('compliance.holds.always'));
    const problem = !edit ? '' : !edit.name?.trim() ? t('compliance.need_name') : edit.from && edit.to && edit.from >= edit.to ? t('compliance.holds.bad_span') : '';

    return (
        <div className="space-y-4">
            <TabIntro text={t('compliance.holds.help')}>{list.length > 0 && <Button onClick={add}><Plus size={16} /> {t('compliance.holds.new')}</Button>}</TabIntro>
            <QueryState isLoading={isLoading} error={list.length ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 ? <EmptyState icon={Lock} title={t('compliance.holds.empty')} description={t('compliance.holds.empty_hint')} action={<Button onClick={add}>{t('compliance.holds.new')}</Button>} /> : (
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('compliance.name')}</TableHead><TableHead>{t('compliance.status')}</TableHead><TableHead>{t('compliance.retention.class')}</TableHead>
                                <TableHead>{t('compliance.holds.span')}</TableHead><TableHead>{t('compliance.holds.by')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {inForceFirst.map((h) => (
                                    <TableRow key={h.id} className={cn(h.released_at && 'text-muted-foreground')}>
                                        <TableCell><div className="max-w-80"><span className="font-medium">{h.name}</span><span className="block text-xs text-muted-foreground">{h.reason}</span></div></TableCell>
                                        <TableCell>{h.released_at ? <StatusBadge tone="neutral">{t('compliance.holds.was_released')}</StatusBadge> : <StatusBadge tone="info">{t('compliance.holds.active')}</StatusBadge>}</TableCell>
                                        <TableCell><div>{t(`compliance.class.${h.data_class}`)}{h.tag_ids.length > 0 && <span className="block text-xs text-muted-foreground"><TagNames ids={h.tag_ids} /></span>}</div></TableCell>
                                        <TableCell>{span(h)}</TableCell>
                                        <TableCell><div>{t('compliance.holds.placed', { by: h.created_by, at: stamp(h.created_at) })}{h.released_at && <span className="block">{t('compliance.holds.released', { by: h.released_by, at: stamp(h.released_at) })}</span>}</div></TableCell>
                                        <TableCell>{!h.released_at && (
                                            <RowActions label={h.name} actions={[{ id: 'release', label: t('compliance.holds.release'), icon: Unlock, onSelect: async () => {
                                                if (await confirmAction({ title: t('compliance.holds.release_confirm', { name: h.name }), description: t('compliance.holds.release_hint'), confirmLabel: t('compliance.holds.release'), destructive: true })) release.mutate(h.id);
                                            } }]} />
                                        )}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{t('compliance.holds.new')}</DialogTitle><DialogDescription>{t('compliance.holds.new_hint')}</DialogDescription></DialogHeader>
                    {edit && (
                        <form id="hold" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (!problem) create.mutate(); }}>
                            <Field label={t('compliance.name')} htmlFor="hold-name"><Input id="hold-name" value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('compliance.retention.class')} htmlFor="hold-class">
                                <NativeSelect id="hold-class" className="w-full" value={edit.data_class} onChange={(e) => setEdit({ ...edit, data_class: e.target.value as LegalHold['data_class'] })}>
                                    {[...DATA_CLASSES, 'all'].map((c) => <option key={c} value={c}>{t(`compliance.class.${c}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            {edit.data_class === 'history' && <Field className="sm:col-span-2" label={t('compliance.holds.tags')} hint={t('compliance.holds.tags_hint')}><TagsField value={edit.tag_ids ?? []} onChange={(tag_ids) => setEdit({ ...edit, tag_ids })} /></Field>}
                            <Field label={t('compliance.holds.from')} htmlFor="hold-from" optional><Input id="hold-from" type="datetime-local" value={edit.from ?? ''} onChange={(e) => setEdit({ ...edit, from: e.target.value })} /></Field>
                            <Field label={t('compliance.holds.to')} htmlFor="hold-to" optional><Input id="hold-to" type="datetime-local" value={edit.to ?? ''} onChange={(e) => setEdit({ ...edit, to: e.target.value })} /></Field>
                            <Field className="sm:col-span-2" label={t('compliance.holds.reason')} htmlFor="hold-reason" optional><Textarea id="hold-reason" rows={2} value={edit.reason ?? ''} onChange={(e) => setEdit({ ...edit, reason: e.target.value })} /></Field>
                        </form>
                    )}
                    <DialogFooter className="sm:items-center">
                        {problem && <p className="text-xs text-muted-foreground max-sm:order-last sm:mr-auto">{problem}</p>}
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" form="hold" disabled={!!problem || create.isPending}>{t('compliance.holds.place')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
