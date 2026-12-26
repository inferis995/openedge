import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Archive as ArchiveIcon, Pencil, Play, Plus, Trash2 } from '@/components/icons';

import { complianceApi, type DataClass, type RetentionPolicy, type TagGroup } from '@/api/compliance';
import { RowActions } from '@/components/table/RowActions';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { DATA_CLASSES } from './dataClasses';
import TabIntro from './TabIntro';
import { stamp } from './stamp';

const unit = (n: number, name: 'day' | 'year', lang: string, digits = 0) => new Intl.NumberFormat(lang, { style: 'unit', unit: name, unitDisplay: 'long', maximumFractionDigits: digits }).format(n);

/** How long each class of data is kept before it is archived and deleted. */
export default function RetentionPolicies({ groups }: { groups: TagGroup[] }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const qc = useQueryClient();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['ret-policies'], queryFn: complianceApi.policies });
    const [edit, setEdit] = useState<Partial<RetentionPolicy> | null>(null);
    const refresh = () => qc.invalidateQueries({ queryKey: ['ret-policies'] });
    const save = useMutation({ mutationFn: () => complianceApi.savePolicy(edit!), onSuccess: () => { refresh(); setEdit(null); }, onError: (e) => showApiError(e, t('compliance.save_failed')) });
    const run = useMutation({
        mutationFn: (id: number) => complianceApi.runPolicy(id),
        onSuccess: (r: { archived: number; deleted: number }) => {
            refresh();
            qc.invalidateQueries({ queryKey: ['ret-archives'] });
            showApiSuccess(t('compliance.retention.ran', { archived: r.archived, deleted: r.deleted }));
        },
        onError: (e) => showApiError(e, t('compliance.retention.run_failed')),
    });
    const del = useMutation({ mutationFn: (id: number) => complianceApi.deletePolicy(id), onSuccess: refresh, onError: (e) => showApiError(e, t('compliance.retention.delete_failed')) });
    const add = () => setEdit({ data_class: 'history', retain_days: 1825, enabled: true });
    const list = data?.policies ?? [];
    const kept = (days: number) => <>{unit(days, 'day', lang)}{days >= 365 && <span className="block text-xs text-muted-foreground">{t('compliance.retention.about', { years: unit(days / 365, 'year', lang, 1) })}</span>}</>;
    const nameOf = (p: RetentionPolicy) => (p.data_class !== 'history' ? '' : p.tag_group_id ? groups.find((g) => g.id === p.tag_group_id)?.name ?? t('compliance.audit.id_n', { id: p.tag_group_id }) : t('compliance.retention.all_tags'));
    const days = edit?.retain_days ?? 0;
    const problem = !edit ? '' : !edit.name?.trim() ? t('compliance.need_name') : days < 1 ? t('compliance.retention.need_days') : '';

    return (
        <div className="space-y-4">
            <TabIntro text={t('compliance.retention.help')}>{list.length > 0 && <Button onClick={add}><Plus size={16} /> {t('compliance.retention.new')}</Button>}</TabIntro>
            {data?.historian_retention_days && data.historian_retention_days !== '0' && (
                <Alert variant="warning"><AlertTriangle /><p>{t('compliance.retention.global_warning', { days: data.historian_retention_days })}</p></Alert>
            )}
            <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()}>
                <div className="rounded-lg border bg-card">
                    {list.length === 0 ? <EmptyState icon={ArchiveIcon} title={t('compliance.retention.empty')} description={t('compliance.retention.empty_hint')} action={<Button onClick={add}>{t('compliance.retention.new')}</Button>} /> : (
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('compliance.name')}</TableHead><TableHead>{t('compliance.status')}</TableHead><TableHead>{t('compliance.retention.class')}</TableHead>
                                <TableHead>{t('compliance.retention.kept')}</TableHead><TableHead>{t('compliance.retention.last_run')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow></TableHeader>
                            <TableBody>
                                {list.map((p) => (
                                    <TableRow key={p.id}>
                                        <TableCell className="font-medium">{p.name}</TableCell>
                                        <TableCell><StatusBadge tone={p.enabled ? 'good' : 'neutral'}>{p.enabled ? t('compliance.retention.on') : t('compliance.retention.off')}</StatusBadge></TableCell>
                                        <TableCell><div>{t(`compliance.class.${p.data_class}`)}<span className="block text-xs text-muted-foreground">{nameOf(p)}</span></div></TableCell>
                                        <TableCell><div>{kept(p.retain_days)}</div></TableCell>
                                        <TableCell>{p.last_run_at ? <div>{stamp(p.last_run_at)}{p.last_result?.deleted !== undefined && <span className="block text-xs text-muted-foreground">{t('compliance.retention.last_result', { archived: (p.last_result.archived ?? 0).toLocaleString(lang), deleted: p.last_result.deleted.toLocaleString(lang) })}</span>}</div> : <span className="text-muted-foreground">{t('compliance.retention.never_run')}</span>}</TableCell>
                                        <TableCell>
                                            <RowActions label={p.name} actions={[
                                                { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: () => setEdit(p) },
                                                { id: 'run', label: t('compliance.retention.run'), icon: Play, disabled: run.isPending, onSelect: async () => {
                                                    if (await confirmAction({ title: t('compliance.retention.run_confirm', { name: p.name }), description: t('compliance.retention.run_hint', { days: unit(p.retain_days, 'day', lang) }), confirmLabel: t('compliance.retention.run_do'), destructive: true })) run.mutate(p.id);
                                                } },
                                                { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: async () => {
                                                    if (await confirmAction({ title: t('compliance.retention.delete_confirm', { name: p.name }), description: t('compliance.retention.delete_hint'), confirmLabel: t('compliance.retention.delete_do'), destructive: true })) del.mutate(p.id);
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
                    <DialogHeader>
                        <DialogTitle>{edit?.id ? t('compliance.retention.edit') : t('compliance.retention.new')}</DialogTitle>
                        <DialogDescription>{t('compliance.retention.policy_hint')}</DialogDescription>
                    </DialogHeader>
                    {edit && (
                        <form id="policy" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (!problem) save.mutate(); }}>
                            <Field className="sm:col-span-2" label={t('compliance.name')} htmlFor="pol-name"><Input id="pol-name" value={edit.name ?? ''} placeholder={t('compliance.retention.name_placeholder')} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('compliance.retention.class')} htmlFor="pol-class">
                                <NativeSelect id="pol-class" className="w-full" value={edit.data_class} onChange={(e) => setEdit({ ...edit, data_class: e.target.value as DataClass })}>
                                    {DATA_CLASSES.map((c) => <option key={c} value={c}>{t(`compliance.class.${c}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            {edit.data_class === 'history' && (
                                <Field label={t('compliance.retention.group')} htmlFor="pol-group">
                                    <NativeSelect id="pol-group" className="w-full" value={edit.tag_group_id ?? ''} onChange={(e) => setEdit({ ...edit, tag_group_id: e.target.value ? Number(e.target.value) : null })}>
                                        <option value="">{t('compliance.retention.all_tags')}</option>
                                        {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                                    </NativeSelect>
                                </Field>
                            )}
                            <Field label={t('compliance.retention.days')} htmlFor="pol-days" hint={days >= 365 ? t('compliance.retention.about', { years: unit(days / 365, 'year', lang, 1) }) : undefined}>
                                <Input id="pol-days" type="number" min={1} value={edit.retain_days ?? 0} onChange={(e) => setEdit({ ...edit, retain_days: Number(e.target.value) })} />
                            </Field>
                            <label className="flex items-start gap-3 text-sm sm:col-span-2">
                                <Switch checked={!!edit.enabled} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} aria-describedby="pol-on-hint" />
                                <span><span className="block font-medium">{t('compliance.retention.on')}</span><span id="pol-on-hint" className="block text-muted-foreground">{t('compliance.retention.on_hint')}</span></span>
                            </label>
                        </form>
                    )}
                    <DialogFooter className="sm:items-center">
                        {problem && <p className="text-xs text-muted-foreground max-sm:order-last sm:mr-auto">{problem}</p>}
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button type="submit" form="policy" disabled={!!problem || save.isPending}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
