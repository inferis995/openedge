import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useTranslation } from 'react-i18next';
import { Boxes, Pencil, Plus, Trash2, Wrench } from '@/components/icons';

import { batchApi, type EquipmentClass, type Unit } from '@/api/batch';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { keyOf } from '@/lib/batch';
import { useMachines } from '@/lib/mesFormat';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge as ToneBadge } from '@/components/ui/status-badge';
import { Field, MachineSelect, TagSelect } from '@/components/mes/common';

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
    return (
        <div className="space-y-4">
            <PageHeader title={t('batch.equipment.title')} icon={Wrench} description={t('batch.equipment.description')}
                actions={isAdmin && <Button onClick={() => setEditing({ name: '', description: '', tag_keys: [], units: [] })}><Plus className="mr-2 size-4" />{t('batch.equipment.new')}</Button>}
                secondaryActions={<Button variant="outline" asChild><Link to="/batch-recipes">{t('batch.recipes.title')}</Link></Button>} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('batch.load_failed')} skeleton="cards">
                {data.length === 0 ? (
                    <EmptyState icon={Boxes} title={t('batch.equipment.empty')} description={t('batch.equipment.empty_hint')}
                        action={isAdmin ? <Button onClick={() => setEditing({ name: '', description: '', tag_keys: [], units: [] })}><Plus className="mr-2 size-4" />{t('batch.equipment.new')}</Button> : undefined} />
                ) : (
                    <div className="grid gap-3 md:grid-cols-2">
                        {data.map((c) => (
                            <section key={c.id} className="space-y-2 rounded-lg border p-4">
                                <div className="flex items-start justify-between gap-2">
                                    <div><h2 className="font-semibold">{c.name}</h2><p className="text-sm text-muted-foreground">{c.description}</p></div>
                                    {isAdmin && <div className="flex gap-1">
                                        <Button size="icon" variant="ghost" onClick={() => setEditing(c)} aria-label={t('common.edit')}><Pencil className="size-4" /></Button>
                                        <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={async () => {
                                            if (await confirmAction({ title: t('batch.equipment.delete_title', { name: c.name }), destructive: true })) del.mutate(c.id);
                                        }}><Trash2 className="size-4" /></Button>
                                    </div>}
                                </div>
                                <div className="flex flex-wrap gap-1">{c.tag_keys.map((k) => <code key={k} className="rounded bg-muted px-1.5 py-0.5 text-xs">{k}</code>)}</div>
                                <ul className="space-y-1 text-sm">
                                    {c.units.map((u) => (
                                        <li key={u.asset_id} className="flex flex-wrap items-center gap-2">
                                            <span className="font-medium">{u.asset_name}</span>
                                            {u.busy && <ToneBadge tone="good" pulse>{t('batch.busy', { code: u.busy })}</ToneBadge>}
                                            <span className="text-xs text-muted-foreground">{c.tag_keys.map((k) => `${k}: ${u.tag_names?.[k] || '—'}`).join(' · ')}</span>
                                        </li>
                                    ))}
                                    {c.units.length === 0 && <li className="text-xs text-muted-foreground">{t('batch.equipment.no_units')}</li>}
                                </ul>
                            </section>
                        ))}
                    </div>
                )}
            </QueryState>
            {editing && <ClassDialog value={editing} onClose={() => setEditing(null)} />}
        </div>
    );
};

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
            <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
                <DialogHeader><DialogTitle>{value.id ? value.name : t('batch.equipment.new')}</DialogTitle><DialogDescription>{t('batch.equipment.help')}</DialogDescription></DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('batch.editor.name')}><Input value={name} onChange={(e) => setName(e.target.value)} /></Field>
                    <Field label={t('batch.equipment.tag_keys')}>
                        <Input value={keys} onChange={(e) => setKeys(e.target.value)} onBlur={() => setKeys(tagKeys.map((k) => (/^[a-z][a-z0-9_]*$/.test(k) ? k : keyOf(k))).join(', '))}
                            placeholder="sp_temp, cmd, done, pv" />
                    </Field>
                    <div className="sm:col-span-2"><Field label={t('batch.description_label')}><Textarea rows={2} value={desc} onChange={(e) => setDesc(e.target.value)} /></Field></div>
                </div>
                <div className="space-y-3">
                    <h3 className="text-sm font-semibold">{t('batch.equipment.units')}</h3>
                    {units.map((u, i) => (
                        <div key={u.asset_id} className="space-y-2 rounded-md border p-3">
                            <div className="flex items-center justify-between">
                                <span className="font-medium">{u.asset_name ?? `#${u.asset_id}`}</span>
                                <Button size="icon" variant="ghost" onClick={() => setUnits(units.filter((_, j) => j !== i))} aria-label={t('common.delete')}><Trash2 className="size-4" /></Button>
                            </div>
                            <div className="grid gap-2 sm:grid-cols-2">
                                {tagKeys.map((k) => (
                                    <Field key={k} label={k}>
                                        <TagSelect value={u.tags[k] ?? ''} onChange={(v) => setUnits(units.map((x, j) => (j === i ? { ...x, tags: { ...x.tags, [k]: Number(v) || 0 } } : x)))} />
                                    </Field>
                                ))}
                            </div>
                        </div>
                    ))}
                    <div className="flex flex-wrap items-end gap-2">
                        <div className="w-72"><Field label={t('batch.equipment.add_unit')}><MachineSelect value={adding} onChange={setAdding} /></Field></div>
                        <Button variant="outline" disabled={!adding || units.some((u) => u.asset_id === adding)}
                            onClick={() => { if (adding) { setUnits([...units, { asset_id: adding, asset_name: machines.find((m) => m.id === adding)?.name, tags: {} }]); setAdding(''); } }}><Plus className="mr-1 size-4" />{t('batch.equipment.add')}</Button>
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!name.trim() || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export default BatchEquipmentPage;
