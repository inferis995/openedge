import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus, Tags, Trash2 } from '@/components/icons';

import { complianceApi, type TagGroup } from '@/api/compliance';
import { TagsField } from '@/components/automation/common';
import { RowActions } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import TabIntro from './TabIntro';
import TagNames from './TagNames';

/** Tags that are kept, and proven, together. */
export default function TagGroups({ groups, isLoading, error, onRetry }: { groups: TagGroup[]; isLoading: boolean; error: unknown; onRetry: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [edit, setEdit] = useState<Partial<TagGroup> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['ret-groups'] });
    const save = useMutation({
        mutationFn: () => complianceApi.saveTagGroup({ id: edit?.id, name: edit?.name, tag_ids: edit?.tag_ids ?? [] }),
        onSuccess: () => { refresh(); setEdit(null); },
        onError: (e) => showApiError(e, t('compliance.save_failed')),
    });
    const del = useMutation({ mutationFn: (id: number) => complianceApi.deleteTagGroup(id), onSuccess: refresh, onError: (e) => showApiError(e, t('compliance.groups.delete_failed')) });
    const add = () => setEdit({});
    const problem = edit && !edit.name?.trim() ? t('compliance.need_name') : '';
    return (
        <div className="space-y-4">
            <TabIntro text={t('compliance.groups.help')}>{groups.length > 0 && <Button onClick={add}><Plus size={16} /> {t('compliance.groups.new')}</Button>}</TabIntro>
            <QueryState isLoading={isLoading} error={groups.length ? undefined : error} onRetry={onRetry}>
                <div className="rounded-lg border bg-card">
                    {groups.length === 0 ? <EmptyState icon={Tags} title={t('compliance.groups.empty')} description={t('compliance.groups.empty_hint')} action={<Button onClick={add}>{t('compliance.groups.new')}</Button>} /> : (
                        <Table>
                            <TableHeader><TableRow><TableHead>{t('compliance.name')}</TableHead><TableHead className="text-right">{t('compliance.groups.count')}</TableHead><TableHead>{t('compliance.groups.tags')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead></TableRow></TableHeader>
                            <TableBody>
                                {groups.map((g) => (
                                    <TableRow key={g.id}>
                                        <TableCell className="font-medium">{g.name}</TableCell>
                                        <TableCell className="text-right">{g.tag_ids.length}</TableCell>
                                        <TableCell className="sm:w-1/2">{g.tag_ids.length ? <TagNames ids={g.tag_ids} max={6} /> : <span className="text-muted-foreground">–</span>}</TableCell>
                                        <TableCell>
                                            <RowActions label={g.name} actions={[
                                                { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => setEdit(g) },
                                                { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: async () => {
                                                    if (await confirmAction({ title: t('compliance.groups.delete_confirm', { name: g.name }), description: t('compliance.groups.delete_hint'), confirmLabel: t('compliance.groups.delete'), destructive: true })) del.mutate(g.id);
                                                } },
                                            ]} />
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            <Dialog open={edit !== null} onOpenChange={(o) => { if (!o) setEdit(null); }}>
                <DialogContent>
                    <DialogHeader><DialogTitle>{edit?.id ? t('compliance.groups.edit') : t('compliance.groups.new')}</DialogTitle><DialogDescription>{t('compliance.groups.empty_hint')}</DialogDescription></DialogHeader>
                    {edit && (
                        <form id="tag-group" className="grid gap-4" onSubmit={(e) => { e.preventDefault(); if (!problem) save.mutate(); }}>
                            <Field label={t('compliance.name')} htmlFor="grp-name"><Input id="grp-name" value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('compliance.groups.tags')}><TagsField value={edit.tag_ids ?? []} onChange={(tag_ids) => setEdit({ ...edit, tag_ids })} /></Field>
                        </form>
                    )}
                    <DialogFooter className="sm:items-center">
                        {problem && <p className="text-xs text-muted-foreground max-sm:order-last sm:mr-auto">{problem}</p>}
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" form="tag-group" disabled={!!problem || save.isPending}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
