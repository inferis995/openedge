import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Clapperboard, Pencil, Play, Plus, Square, Trash2, X } from '@/components/icons';

import { automationApi, type ProgramValue, type Scene, type SceneStep, type ValueType } from '@/api/automation';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { RunsTable, TagPicker, ValueInput } from '@/components/automation/common';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Scenes (docs/modules/AUTOMATION.md): named sets of writes, in order, with
// delays, activated from here, by a schedule, by a rule, from the CLI or MCP.

const kindOf = (dataType?: string): ValueType => (dataType === 'BOOL' ? 'bool' : dataType?.includes('STRING') ? 'text' : 'number');

function SceneEditor({ scene, open, onOpenChange }: { scene?: Scene | null; open: boolean; onOpenChange: (o: boolean) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: tags = [] } = useOrgTags();
    const [name, setName] = useState(scene?.name ?? '');
    const [description, setDescription] = useState(scene?.description ?? '');
    const [restore, setRestore] = useState(scene?.restore_on_deactivate ?? false);
    const [steps, setSteps] = useState<SceneStep[]>(scene?.steps.map((s) => ({ tag_id: s.tag_id, value: s.value, delay_ms: s.delay_ms })) ?? []);
    const setStep = (i: number, patch: Partial<SceneStep>) => setSteps(steps.map((s, j) => (j === i ? { ...s, ...patch } : s)));
    const move = (i: number, by: number) => {
        const next = [...steps];
        const [x] = next.splice(i, 1);
        next.splice(i + by, 0, x);
        setSteps(next);
    };
    const typeOf = (id: number) => kindOf(tags.find((tg) => tg.id === id)?.data_type);
    const valid = name.trim() !== '' && steps.length > 0 && steps.every((s) => s.tag_id > 0 && s.value !== undefined && s.value !== null
        && !(typeof s.value === 'number' && Number.isNaN(s.value)));
    const save = useMutation({
        mutationFn: () => automationApi.saveScene({ id: scene?.id, name, description, restore_on_deactivate: restore, steps }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-scenes'] }); showApiSuccess(t('auto.saved')); onOpenChange(false); },
        onError: (e) => showApiError(e),
    });
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{scene ? t('auto.edit_scene') : t('auto.new_scene')}</DialogTitle>
                    <DialogDescription>{t('auto.scene_editor_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3">
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="grid gap-1"><Label htmlFor="sc-name">{t('auto.name')}</Label><Input id="sc-name" value={name} onChange={(e) => setName(e.target.value)} /></div>
                        <div className="grid gap-1"><Label htmlFor="sc-desc">{t('auto.description')}</Label><Input id="sc-desc" value={description} onChange={(e) => setDescription(e.target.value)} /></div>
                    </div>
                    <Label>{t('auto.steps')}</Label>
                    {steps.map((s, i) => (
                        <div key={i} className="grid gap-2 rounded-md border p-2 sm:grid-cols-[2rem_1fr_10rem_8rem_auto] sm:items-center">
                            <span className="text-xs text-muted-foreground">{i + 1}</span>
                            <TagPicker value={s.tag_id || undefined} onChange={(id) => setStep(i, { tag_id: id, value: kindOf(tags.find((tg) => tg.id === id)?.data_type) === 'bool' ? true : kindOf(tags.find((tg) => tg.id === id)?.data_type) === 'text' ? '' : 0 })} />
                            <ValueInput type={typeOf(s.tag_id)} value={s.value} onChange={(v: ProgramValue) => setStep(i, { value: v })} />
                            <div className="flex items-center gap-1" title={t('auto.delay_hint')}>
                                <Input type="number" min={0} step={0.5} value={(s.delay_ms ?? 0) / 1000} disabled={i === 0}
                                    onChange={(e) => setStep(i, { delay_ms: Math.round(Number(e.target.value) * 1000) })} />
                                <span className="text-xs text-muted-foreground">s</span>
                            </div>
                            <div className="flex">
                                <Button type="button" variant="ghost" size="icon" className="h-8 w-8" disabled={i === 0} aria-label={t('auto.up')} onClick={() => move(i, -1)}><ArrowUp size={16} /></Button>
                                <Button type="button" variant="ghost" size="icon" className="h-8 w-8" disabled={i === steps.length - 1} aria-label={t('auto.down')} onClick={() => move(i, 1)}><ArrowDown size={16} /></Button>
                                <Button type="button" variant="ghost" size="icon" className="h-8 w-8" aria-label={t('common.delete')} onClick={() => setSteps(steps.filter((_, j) => j !== i))}><X size={16} /></Button>
                            </div>
                        </div>
                    ))}
                    <Button type="button" variant="outline" size="sm" className="w-fit gap-1" onClick={() => setSteps([...steps, { tag_id: 0, value: 0 }])}><Plus size={16} />{t('auto.add_step')}</Button>
                    <label className="flex items-center gap-2 text-sm"><Switch checked={restore} onCheckedChange={setRestore} />{t('auto.restore')}</label>
                    <p className="text-xs text-muted-foreground -mt-2">{t('auto.restore_hint')}</p>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function SceneCard({ s, isAdmin, onEdit }: { s: Scene; isAdmin: boolean; onEdit: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [showLog, setShowLog] = useState(false);
    const runs = useQuery({ queryKey: ['automation-runs', 'scene', s.id], queryFn: () => automationApi.runs({ kind: 'scene', ref_id: s.id, limit: 20 }), enabled: showLog });
    const done = (msg: string) => () => {
        qc.invalidateQueries({ queryKey: ['automation-scenes'] });
        qc.invalidateQueries({ queryKey: ['automation-runs'] });
        showApiSuccess(msg);
    };
    const activate = useMutation({ mutationFn: () => automationApi.activate(s.id), onSuccess: done(t('auto.scene_activated')), onError: (e) => showApiError(e) });
    const deactivate = useMutation({ mutationFn: () => automationApi.deactivate(s.id), onSuccess: done(t('auto.scene_deactivated')), onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: () => automationApi.deleteScene(s.id), onSuccess: done(t('auto.deleted')), onError: (e) => showApiError(e) });
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {s.name}
                    {s.active && <StatusBadge tone="good">{t('auto.active')}</StatusBadge>}
                    {s.restore_on_deactivate && <StatusBadge tone="info" dot={false}>{t('auto.restores')}</StatusBadge>}
                    <span className="ml-auto flex gap-1">
                        <Button size="sm" className="gap-1" disabled={activate.isPending} onClick={() => activate.mutate()}><Play size={16} />{t('auto.activate')}</Button>
                        <Button size="sm" variant="outline" className="gap-1" disabled={deactivate.isPending || !s.active} onClick={() => deactivate.mutate()}><Square size={16} />{t('auto.deactivate')}</Button>
                        {isAdmin && <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t('common.edit')} onClick={onEdit}><Pencil size={16} /></Button>}
                        {isAdmin && <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t('common.delete')} onClick={async () => {
                            if (await confirmAction({ title: t('auto.delete_scene', { name: s.name }), destructive: true })) del.mutate();
                        }}><Trash2 size={16} /></Button>}
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent className="text-sm space-y-2">
                {s.description && <p className="text-muted-foreground">{s.description}</p>}
                <ol className="list-decimal pl-5 text-xs">
                    {s.steps.map((st, i) => (
                        <li key={i}>{st.delay_ms ? <span className="text-muted-foreground">{t('auto.after', { s: st.delay_ms / 1000 })} </span> : null}
                            <span className="font-medium">{st.alias || `t${st.tag_id}`}</span> = <span className="font-mono">{String(st.value)}</span></li>
                    ))}
                </ol>
                {s.activated_at && <p className="text-xs text-muted-foreground">{t('auto.activated_by', { at: new Date(s.activated_at).toLocaleString(i18n.language), by: s.activated_by })}</p>}
                <Button variant="link" size="sm" className="px-0" onClick={() => setShowLog(!showLog)}>{showLog ? t('auto.hide_log') : t('auto.show_log')}</Button>
                {showLog && <RunsTable runs={runs.data ?? []} />}
            </CardContent>
        </Card>
    );
}

export default function ScenesPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [editing, setEditing] = useState<Scene | null | undefined>(undefined);
    const list = useQuery({ queryKey: ['automation-scenes', selectedOrgId], queryFn: automationApi.scenes, enabled: !!selectedOrgId, refetchInterval: 15_000 });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('auto.pick_org')}</p>;
    const rows = list.data ?? [];
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.scenes_title')} icon={Clapperboard} description={t('auto.scenes_hint')}
                breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: t('auto.scenes_title') }]}
                actions={isAdmin && <Button className="gap-1" onClick={() => setEditing(null)}><Plus size={16} />{t('auto.new_scene')}</Button>} />
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} skeleton="cards">
                {rows.length === 0 ? <EmptyState icon={Clapperboard} title={t('auto.no_scenes')} description={t('auto.no_scenes_hint')} /> : (
                    <div className="grid gap-3 lg:grid-cols-2">
                        {rows.map((s) => <SceneCard key={s.id} s={s} isAdmin={isAdmin} onEdit={() => setEditing(s)} />)}
                    </div>
                )}
            </QueryState>
            {editing !== undefined && <SceneEditor scene={editing} open onOpenChange={(o) => !o && setEditing(undefined)} />}
        </div>
    );
}
