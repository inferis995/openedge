import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Boxes, Pencil, Plus, Trash2 } from '@/components/icons';

import { batchApi, type EquipmentClass, type Unit } from '@/api/batch';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { keyOf } from '@/lib/batch';
import { useMachines } from '@/lib/mesFormat';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { IconButton } from '@/components/ui/icon-button';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { RowActions } from '@/components/table/RowActions';
import { Field, FieldGroup, MachineSelect, TagSelect } from '@/components/mes/common';

/** Equipment classes of batch control: what a unit procedure needs (a
 * reactor, a mixer), the names its recipes give the tags of a unit, and
 * the machines that are units of it, each with its own tags. */
const BatchEquipmentPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const isAdmin = useAuthStore((s) => s.user?.role === 'admin');
    const { data = [], isLoading, error, refetch } = useQuery({ queryKey: ['batch-classes'], queryFn: batchApi.classes });
    const [editing, setEditing] = useState<Partial<EquipmentClass> | null>(null);
    const del = useMutation({
        mutationFn: (id: number) => batchApi.deleteClass(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['batch-classes'] }); showApiSuccess(t('batch.equipment.deleted')); },
        onError: (e) => showApiError(e, t('batch.equipment.delete_failed')),
    });
    const create = () => setEditing({ name: '', description: '', tag_keys: [], units: [] });
    return (
        <div className="space-y-6">
            <PageHeader title={t('batch.equipment.title')} description={t('batch.equipment.description')}
                actions={isAdmin && data.length > 0 && <Button onClick={create}><Plus className="size-4" />{t('batch.equipment.new')}</Button>}
                secondaryActions={<Button variant="outline" asChild><Link to="/batch-recipes">{t('batch.recipes.title')}</Link></Button>} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')}>
                {data.length === 0 ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={Boxes} title={t('batch.equipment.empty')} description={t('batch.equipment.empty_hint')}
                            action={isAdmin ? <Button onClick={create}><Plus className="size-4" />{t('batch.equipment.new')}</Button> : undefined} />
                    </div>
                ) : data.map((c) => (
                    <section key={c.id} className="space-y-3 pb-2">
                        <div className="flex items-start justify-between gap-3">
                            <div className="min-w-0">
                                <h2 className="text-base font-semibold">{c.name}</h2>
                                {c.description && <p className="text-sm text-muted-foreground">{c.description}</p>}
                            </div>
                            {isAdmin && <RowActions label={c.name} actions={[
                                { id: 'edit', label: t('common.edit'), icon: Pencil, primary: true, onSelect: () => setEditing(c) },
                                { id: 'delete', label: t('batch.equipment.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: async () => {
                                    if (await confirmAction({ title: t('batch.equipment.delete_title', { name: c.name }), destructive: true })) del.mutate(c.id);
                                } },
                            ]} />}
                        </div>
                        <UnitsTable c={c} />
                    </section>
                ))}
            </QueryState>
            {editing && <ClassDialog value={editing} onClose={() => setEditing(null)} />}
        </div>
    );
};

/** The units of a class against its keys: which tag each one is, and the ones still missing. */
function UnitsTable({ c }: { c: EquipmentClass }) {
    const { t } = useTranslation();
    if (c.units.length === 0) {
        return (
            <p className="rounded-lg border bg-card px-4 py-4 text-sm text-muted-foreground">
                {t('batch.equipment.no_units')}{c.tag_keys.length > 0 && <> {t('batch.equipment.keys')}: <span className="font-mono">{c.tag_keys.join(', ')}</span>.</>}
            </p>
        );
    }
    return (
        <div className="overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent">
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('batch.unit')}</TableHead><TableHead>{t('batch.status')}</TableHead>
                    {c.tag_keys.map((k) => <TableHead key={k} className="font-mono font-normal">{k}</TableHead>)}
                </TableRow></TableHeader>
                <TableBody>
                    {c.units.map((u) => (
                        <TableRow key={u.asset_id}>
                            <TableCell className="whitespace-nowrap font-medium">{u.asset_name ?? `#${u.asset_id}`}</TableCell>
                            <TableCell className="whitespace-nowrap">{u.busy ? <ToneBadge tone="good">{t('batch.equipment.runs', { code: u.busy })}</ToneBadge> : <ToneBadge tone="neutral">{t('batch.equipment.free')}</ToneBadge>}</TableCell>
                            {c.tag_keys.map((k) => (
                                <TableCell key={k}>{u.tags[k] ? <span>{u.tag_names?.[k] || `#${u.tags[k]}`}</span> : <span className="font-medium text-status-warning">{t('batch.equipment.not_mapped')}</span>}</TableCell>
                            ))}
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}

function ClassDialog({ value, onClose }: { value: Partial<EquipmentClass>; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState(value.name ?? '');
    const [desc, setDesc] = useState(value.description ?? '');
    const [keys, setKeys] = useState((value.tag_keys ?? []).join(', '));
    const [units, setUnits] = useState<Unit[]>(value.units ?? []);
    const [adding, setAdding] = useState<number | ''>('');
    const { data: machines = [] } = useMachines();
    const tagKeys = keys.split(',').map((k) => k.trim()).filter(Boolean);
    const save = useMutation({
        mutationFn: () => batchApi.saveClass({ id: value.id, name, description: desc, tag_keys: tagKeys,
            units: units.map((u) => ({ asset_id: u.asset_id, tags: Object.fromEntries(Object.entries(u.tags).filter(([k, v]) => tagKeys.includes(k) && v > 0)) })) }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['batch-classes'] }); showApiSuccess(t('batch.equipment.saved')); onClose(); },
        onError: (e) => showApiError(e, t('batch.equipment.save_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => { if (!o) onClose(); }}>
            <DialogContent className="sm:max-w-2xl">
                <DialogHeader><DialogTitle>{value.id ? value.name : t('batch.equipment.new')}</DialogTitle><DialogDescription>{t('batch.equipment.help')}</DialogDescription></DialogHeader>
                <div className="space-y-5">
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('batch.editor.name')}><Input value={name} onChange={(e) => setName(e.target.value)} /></Field>
                        <Field label={t('batch.description_label')} optional><Input value={desc} onChange={(e) => setDesc(e.target.value)} /></Field>
                        <Field label={t('batch.equipment.keys')} hint={t('batch.equipment.keys_hint')} className="sm:col-span-2">
                            <Input className="font-mono" value={keys} onChange={(e) => setKeys(e.target.value)} onBlur={() => setKeys(tagKeys.map((k) => (/^[a-z][a-z0-9_]*$/.test(k) ? k : keyOf(k))).join(', '))}
                                placeholder="sp_temp, cmd, done, pv" />
                        </Field>
                    </div>
                    {units.map((u, i) => {
                        const unit = u.asset_name ?? `#${u.asset_id}`;
                        return (
                            <div key={u.asset_id} className="relative border-t pt-4">
                                <FieldGroup title={unit}>
                                    {tagKeys.map((k) => (
                                        <Field key={k} label={<span className="font-mono font-normal">{k}</span>}>
                                            <TagSelect value={u.tags[k] ?? ''} onChange={(v) => setUnits(units.map((x, j) => (j === i ? { ...x, tags: { ...x.tags, [k]: Number(v) || 0 } } : x)))} />
                                        </Field>
                                    ))}
                                    {tagKeys.length === 0 && <p className="text-sm text-muted-foreground sm:col-span-2">{t('batch.equipment.no_keys')}</p>}
                                </FieldGroup>
                                <IconButton size="sm" icon={Trash2} label={t('batch.equipment.remove_unit', { name: unit })} className="absolute right-0 top-2.5" onClick={() => setUnits(units.filter((_, j) => j !== i))} />
                            </div>
                        );
                    })}
                    <div className="flex items-end gap-2 border-t pt-4">
                        <Field label={t('batch.equipment.add_unit')} className="min-w-0 flex-1 sm:max-w-80"><MachineSelect value={adding} onChange={setAdding} /></Field>
                        <Button variant="outline" className="max-sm:h-11" disabled={!adding || units.some((u) => u.asset_id === adding)}
                            onClick={() => { if (adding) { setUnits([...units, { asset_id: adding, asset_name: machines.find((m) => m.id === adding)?.name, tags: {} }]); setAdding(''); } }}>{t('batch.equipment.add')}</Button>
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!name.trim() || save.isPending} onClick={() => save.mutate()}>{t('batch.equipment.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export default BatchEquipmentPage;
