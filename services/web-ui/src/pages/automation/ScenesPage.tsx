import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Clapperboard, Plus, Trash2 } from '@/components/icons';

import { automationApi, type ProgramValue, type Scene, type SceneStep, type ValueType } from '@/api/automation';
import { PickOrg } from '@/components/buildings/common';
import { RunsTable, TagPicker, ValueInput } from '@/components/automation/common';
import { useRefusal } from '@/components/automation/useNote';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { AddRow, FormSection, MissingNote, SwitchLine } from '@/components/sequences/common';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { livePoll } from '@/lib/livePoll';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen } from '@/lib/mesFormat';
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
    const stepOk = (s: SceneStep) => s.tag_id > 0 && s.value !== undefined && s.value !== null && !(typeof s.value === 'number' && Number.isNaN(s.value));
    const valid = name.trim() !== '' && steps.length > 0 && steps.every(stepOk);
    const firstValue = (id: number): ProgramValue => { const k = typeOf(id); return k === 'bool' ? true : k === 'text' ? '' : 0; };
    const refused = useRefusal();
    const save = useMutation({
        mutationFn: () => automationApi.saveScene({ id: scene?.id, name, description, restore_on_deactivate: restore, steps }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-scenes'] }); showApiSuccess(t('auto.saved')); onOpenChange(false); },
        onError: refused,
    });
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{scene ? t('auto.edit_scene') : t('auto.new_scene')}</DialogTitle>
                    <DialogDescription>{t('auto.scene_editor_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('auto.name')} htmlFor="sc-name"><Input id="sc-name" value={name} onChange={(e) => setName(e.target.value)} /></Field>
                        <Field label={t('auto.description')} htmlFor="sc-desc" optional><Input id="sc-desc" value={description} onChange={(e) => setDescription(e.target.value)} /></Field>
                    </div>
                    <FormSection title={t('auto.steps')}>
                        {steps.length > 0 && (
                            <ol className="divide-y rounded-md border">
                                {steps.map((s, i) => (
                                    <li key={i} className="grid gap-x-3 gap-y-2 p-3 sm:grid-cols-[1.25rem_minmax(0,1fr)_8rem_9rem_auto] sm:items-center">
                                        <span className="text-sm font-semibold text-muted-foreground max-sm:hidden">{i + 1}</span>
                                        <TagPicker value={s.tag_id || undefined} onChange={(id) => setStep(i, { tag_id: id, value: firstValue(id) })} />
                                        <ValueInput type={typeOf(s.tag_id)} value={s.value} onChange={(v: ProgramValue) => setStep(i, { value: v })} />
                                        {i === 0 ? <span className="text-sm text-muted-foreground">{t('auto.at_once')}</span> : (
                                            <label className="flex items-center gap-2 text-sm" title={t('auto.delay_hint')}>
                                                {t('auto.wait')}
                                                <Input type="number" min={0} step={0.5} className="w-16 min-w-0 px-2 text-right" value={(s.delay_ms ?? 0) / 1000}
                                                    onChange={(e) => setStep(i, { delay_ms: Math.round(Number(e.target.value) * 1000) })} />
                                                s
                                            </label>
                                        )}
                                        <div className="flex justify-end">
                                            <IconButton icon={ArrowUp} label={t('auto.up')} disabled={i === 0} onClick={() => move(i, -1)} />
                                            <IconButton icon={ArrowDown} label={t('auto.down')} disabled={i === steps.length - 1} onClick={() => move(i, 1)} />
                                            <IconButton icon={Trash2} className="text-muted-foreground" label={t('auto.remove_step', { n: i + 1 })} onClick={() => setSteps(steps.filter((_, j) => j !== i))} />
                                        </div>
                                    </li>
                                ))}
                            </ol>
                        )}
                        <AddRow onClick={() => setSteps([...steps, { tag_id: 0, value: 0 }])}>{t('auto.add_step')}</AddRow>
                    </FormSection>
                    <FormSection title={t('auto.on_deactivate')}>
                        <div>
                            <SwitchLine checked={restore} onChange={setRestore}>{t('auto.restore')}</SwitchLine>
                            <p className="mt-1 text-xs text-muted-foreground">{t('auto.restore_hint')}</p>
                        </div>
                    </FormSection>
                </div>
                <DialogFooter>
                    <MissingNote fields={[
                        name.trim() === '' && t('auto.name'),
                        steps.length === 0 && t('auto.missing_step'),
                        steps.some((s) => !stepOk(s)) && t('auto.missing_step_values', { n: steps.map((s, i) => (stepOk(s) ? 0 : i + 1)).filter(Boolean).join(', ') }),
                    ]} />
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** What a scene wrote the last times. */
function SceneLogDialog({ s, onClose }: { s: Scene; onClose: () => void }) {
    const { t } = useTranslation();
    const runs = useQuery({ queryKey: ['automation-runs', 'scene', s.id], queryFn: () => automationApi.runs({ kind: 'scene', ref_id: s.id, limit: 20 }) });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-4xl">
                <DialogHeader>
                    <DialogTitle>{t('auto.log_of', { name: s.name })}</DialogTitle>
                    <DialogDescription>{t('auto.scene_log_hint')}</DialogDescription>
                </DialogHeader>
                {runs.isLoading ? <PageSkeleton rows={3} />
                    : runs.error && !runs.data ? <ErrorState title={t('auto.log_failed')} error={runs.error} onRetry={() => void runs.refetch()} />
                    : <div><RunsTable runs={runs.data ?? []} /></div>}
            </DialogContent>
        </Dialog>
    );
}

function SceneRow({ s, isAdmin, onEdit, onLog }: { s: Scene; isAdmin: boolean; onEdit: () => void; onLog: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { data: tags = [] } = useOrgTags();
    const done = (msg: string) => () => {
        qc.invalidateQueries({ queryKey: ['automation-scenes'] });
        qc.invalidateQueries({ queryKey: ['automation-runs'] });
        showApiSuccess(msg);
    };
    const refused = useRefusal();
    const activate = useMutation({ mutationFn: () => automationApi.activate(s.id), onSuccess: done(t('auto.scene_activated')), onError: refused });
    const deactivate = useMutation({ mutationFn: () => automationApi.deactivate(s.id), onSuccess: done(t('auto.scene_deactivated')), onError: refused });
    const del = useMutation({ mutationFn: () => automationApi.deleteScene(s.id), onSuccess: done(t('auto.deleted')), onError: (e) => showApiError(e) });
    const valueOf = (st: SceneStep) => {
        const unit = tags.find((x) => x.id === st.tag_id)?.eu_unit;
        if (typeof st.value === 'boolean') return t(st.value ? 'auto.on' : 'auto.off');
        const v = typeof st.value === 'number' ? st.value.toLocaleString(i18n.language, { maximumFractionDigits: 6 }) : st.value;
        return unit ? `${v}\u00a0${unit}` : v;
    };
    const actions: (RowAction | false)[] = [
        s.active && { id: 'deactivate', label: t('auto.deactivate'), primary: true, disabled: deactivate.isPending, onSelect: () => deactivate.mutate() },
        { id: 'activate', label: t(s.active ? 'auto.activate_again' : 'auto.activate'), primary: !s.active, disabled: activate.isPending, onSelect: () => activate.mutate() },
        { id: 'log', label: t('auto.log'), onSelect: onLog },
        isAdmin && { id: 'edit', label: t('common.edit'), onSelect: onEdit },
        isAdmin && { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
            if (await confirmAction({ title: t('auto.delete_scene', { name: s.name }), destructive: true })) del.mutate();
        })() },
    ];
    return (
        <TableRow>
            <TableCell className="align-top">
                <span className="block"><span className="font-medium">{s.name}</span>
                    {s.description && <span className="block text-xs text-muted-foreground">{s.description}</span>}</span>
            </TableCell>
            <TableCell className="align-top">
                <ol className="grid gap-0.5">
                    {s.steps.map((st, i) => (
                        <li key={i}>{st.alias || t('auto.tag_n', { id: st.tag_id })}: <span className="font-medium">{valueOf(st)}</span>
                            {!!st.delay_ms && <span className="text-muted-foreground"> {t('auto.after', { s: st.delay_ms / 1000 })}</span>}</li>
                    ))}
                </ol>
            </TableCell>
            <TableCell className="align-top">
                <span className="block">
                    <StatusBadge tone={s.active ? 'good' : 'neutral'}>{t(s.active ? 'auto.active' : 'auto.inactive')}</StatusBadge>
                    {s.activated_at && <span className="block text-xs text-muted-foreground">{t('auto.activated_by', { at: fmtWhen(s.activated_at), by: s.activated_by })}</span>}
                </span>
            </TableCell>
            <TableCell className="align-top">{t(s.restore_on_deactivate ? 'auto.restores' : 'auto.leaves')}</TableCell>
            <TableCell className="align-top text-right"><RowActions label={s.name} actions={actions.filter((a): a is RowAction => !!a)} /></TableCell>
        </TableRow>
    );
}

export default function ScenesPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [editing, setEditing] = useState<Scene | null | undefined>(undefined);
    const [logOf, setLogOf] = useState<Scene | null>(null);
    const list = useQuery({ queryKey: ['automation-scenes', selectedOrgId], queryFn: automationApi.scenes, enabled: !!selectedOrgId, refetchInterval: livePoll(15_000) });
    if (!selectedOrgId) return <PickOrg title={t('auto.scenes_title')} />;
    const rows = list.data ?? [];
    const create = isAdmin && <Button onClick={() => setEditing(null)}><Plus size={16} />{t('auto.new_scene')}</Button>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.scenes_title')} description={t('auto.scenes_hint')}
                breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: t('auto.scenes_title') }]}
                actions={rows.length > 0 && create} />
            <QueryState isLoading={list.isLoading} error={list.data ? null : list.error} onRetry={() => void list.refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {rows.length === 0 ? <EmptyState icon={Clapperboard} title={t('auto.no_scenes')} description={t('auto.no_scenes_hint')} action={create || undefined} /> : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('auto.name')}</TableHead><TableHead>{t('auto.writes')}</TableHead><TableHead>{t('auto.log_status')}</TableHead>
                                    <TableHead>{t('auto.on_deactivate')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>{rows.map((s) => <SceneRow key={s.id} s={s} isAdmin={isAdmin} onEdit={() => setEditing(s)} onLog={() => setLogOf(s)} />)}</TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            {editing !== undefined && <SceneEditor scene={editing} open onOpenChange={(o) => !o && setEditing(undefined)} />}
            {logOf && <SceneLogDialog s={logOf} onClose={() => setLogOf(null)} />}
        </div>
    );
}
