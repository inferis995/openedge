import { useMemo, useState, type DragEvent } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { useSearchParams } from 'react-router-dom';
import { ArrowDown, ArrowUp, GripVertical, Pencil, Plus, SlidersHorizontal, Trash2 } from '@/components/icons';
import { customFieldsApi, type CustomEntity, type CustomEntityInfo, type CustomFieldDef } from '@/api/customFields';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { IconButton } from '@/components/ui/icon-button';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { FieldEditorDialog } from '@/components/custom-fields/FieldEditorDialog';
import { PresetsDialog } from '@/components/custom-fields/PresetsDialog';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fieldLabel } from '@/lib/customFields';
import { cn } from '@/lib/utils';
import { NativeSelect } from '@/components/ui/native-select';

/** A name inside a sentence: "Lotti" becomes "lotti", an acronym stays as it is. */
const inSentence = (s: string) => (/^[A-Z]{2}/.test(s) ? s : s.charAt(0).toLowerCase() + s.slice(1));

/**
 * Impostazioni › Moduli › Campi personalizzati: per entity type, the
 * organization's own fields: create and change them with a live preview,
 * drag them in order, delete them (their values are kept), restore them;
 * starting sets for a kind of plant.
 */
export default function CustomFieldsPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language || 'it';
    const en = lang.startsWith('en');
    const qc = useQueryClient();
    const [params, setParams] = useSearchParams();
    const entitiesQ = useQuery({ queryKey: ['custom-field-entities'], queryFn: customFieldsApi.entities });
    // A record without states comes as null, and the editor counts them.
    const entities = useMemo(() => (entitiesQ.data?.entities ?? []).map((e) => ({ ...e, states: e.states ?? [] })), [entitiesQ.data]);
    const selected = (params.get('entity') as CustomEntity | null) ?? entities[0]?.key ?? 'production_order';
    const entity = entities.find((e) => e.key === selected) ?? entities[0];
    const fieldsQ = useQuery({
        queryKey: ['custom-fields-admin', selected],
        queryFn: () => customFieldsApi.list(selected, true),
        enabled: !!entity,
    });
    const all = useMemo(() => fieldsQ.data?.fields ?? [], [fieldsQ.data]);
    const active = useMemo(() => all.filter((f) => !f.deleted_at), [all]);
    const deleted = useMemo(() => all.filter((f) => f.deleted_at), [all]);
    const usage = fieldsQ.data?.usage ?? {};
    const [editor, setEditor] = useState<{ field: CustomFieldDef | null } | null>(null);
    const [presetsOpen, setPresetsOpen] = useState(false);
    const [toDelete, setToDelete] = useState<CustomFieldDef | null>(null);
    const [dragging, setDragging] = useState<number | null>(null);
    const [order, setOrder] = useState<number[] | null>(null);

    // Every field of the organization, for the presets ("already there").
    const allKeys = useQuery({
        queryKey: ['custom-fields-admin-all', entities.map((e) => e.key).join(',')],
        queryFn: async () => {
            const out = new Set<string>();
            for (const e of entities) {
                const r = await customFieldsApi.list(e.key, true);
                r.fields.forEach((f) => out.add(`${f.entity}.${f.key}`));
            }
            return out;
        },
        enabled: presetsOpen && entities.length > 0,
    });

    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['custom-fields-admin'] });
        void qc.invalidateQueries({ queryKey: ['custom-fields'] });
        void qc.invalidateQueries({ queryKey: ['custom-field-entities'] });
    };
    const reorder = useMutation({
        mutationFn: (ids: number[]) => customFieldsApi.reorder(selected, ids),
        onSuccess: () => { setOrder(null); refresh(); },
        onError: (e) => { setOrder(null); showApiError(e, t('customFields.settings.reorder_failed')); },
    });
    const remove = useMutation({
        mutationFn: (id: number) => customFieldsApi.remove(id),
        onSuccess: (r) => {
            refresh();
            showApiSuccess(t('customFields.settings.deleted'), r.records_with_values ? t('customFields.settings.deleted_kept', { count: r.records_with_values }) : undefined);
        },
        onError: (e) => showApiError(e, t('customFields.settings.delete_failed')),
    });
    const restore = useMutation({
        mutationFn: (id: number) => customFieldsApi.restore(id),
        onSuccess: (d) => { refresh(); showApiSuccess(t('customFields.settings.restored', { label: d.label })); },
        onError: (e) => showApiError(e, t('customFields.settings.restore_failed')),
    });

    const ordered = order ? order.map((id) => active.find((f) => f.id === id)).filter((f): f is CustomFieldDef => !!f) : active;
    const move = (from: number, to: number) => {
        if (to < 0 || to >= ordered.length || from === to) return;
        const ids = ordered.map((f) => f.id);
        const [id] = ids.splice(from, 1);
        ids.splice(to, 0, id);
        setOrder(ids);
        reorder.mutate(ids);
    };
    const onDrop = (e: DragEvent, to: number) => {
        e.preventDefault();
        const from = ordered.findIndex((f) => f.id === dragging);
        setDragging(null);
        if (from >= 0) move(from, to);
    };
    const name = (e?: CustomEntityInfo) => (e ? (en ? e.name.en : e.name.it) : '');
    const sections = [...new Set(active.map((f) => f.section).filter((s): s is string => !!s))];
    const linkTargets = entities.filter((e) => e.linkable);
    const pick = (k: string) => setParams((p) => { p.set('entity', k); return p; }, { replace: true });

    return (
        <>
            <SettingsPageHeader
                secondaryActions={<Button variant="outline" onClick={() => setPresetsOpen(true)}>{t('customFields.presets.button')}</Button>}
                actions={<Button disabled={!entity} onClick={() => setEditor({ field: null })}><Plus className="size-4" aria-hidden /> {t('customFields.settings.new')}</Button>}
            />
            <QueryState isLoading={entitiesQ.isLoading} error={entitiesQ.error} onRetry={() => void entitiesQ.refetch()} errorTitle={t('customFields.settings.load_failed')}>
                <div className="grid gap-6 lg:grid-cols-[14rem_minmax(0,1fr)]">
                    <div className="lg:hidden">
                        <label htmlFor="cf-entity" className="mb-1 block text-sm font-medium">{t('customFields.settings.entity')}</label>
                        <NativeSelect id="cf-entity" className="w-full" value={selected} onChange={(e) => pick(e.target.value)}>
                            {entities.map((e) => <option key={e.key} value={e.key}>{name(e)} ({e.fields})</option>)}
                        </NativeSelect>
                    </div>
                    <nav aria-label={t('customFields.settings.entity')} className="hidden lg:block">
                        <ul className="space-y-px">
                            {entities.map((e) => (
                                <li key={e.key}>
                                    <button type="button" onClick={() => pick(e.key)} aria-current={e.key === selected ? 'true' : undefined}
                                        className={cn('flex w-full items-center justify-between gap-2 rounded-md px-3 py-2 text-left text-sm transition-colors',
                                            e.key === selected ? 'bg-primary/10 font-medium' : 'hover:bg-muted')}>
                                        <span className="min-w-0">
                                            <span className="block">{name(e)}</span>
                                            {!e.enabled && <span className="block text-xs text-muted-foreground">{t('customFields.settings.module_off')}</span>}
                                        </span>
                                        <span className="text-muted-foreground">{e.fields}</span>
                                    </button>
                                </li>
                            ))}
                        </ul>
                    </nav>

                    <section className="min-w-0 space-y-4" aria-labelledby="cf-entity-title">
                        <div>
                            <h2 id="cf-entity-title" className="flex flex-wrap items-center gap-2 text-base font-semibold">
                                {name(entity)}
                                {entity && !entity.enabled && <StatusBadge tone="neutral">{t('customFields.settings.module_off')}</StatusBadge>}
                            </h2>
                            <p className="text-sm text-muted-foreground">{entity ? (en ? entity.description.en : entity.description.it) : ''}</p>
                        </div>
                        <QueryState isLoading={fieldsQ.isLoading} error={fieldsQ.error} onRetry={() => void fieldsQ.refetch()} errorTitle={t('customFields.settings.load_failed')}>
                            {ordered.length === 0 ? (
                                <div className="rounded-lg border bg-card"><EmptyState icon={SlidersHorizontal}
                                    title={t('customFields.settings.empty_title', { entity: inSentence(name(entity)) })}
                                    description={t('customFields.settings.empty_desc')}
                                    action={<Button variant="outline" onClick={() => setPresetsOpen(true)}>{t('customFields.presets.button')}</Button>} /></div>
                            ) : (
                                <>
                                    <ul className="divide-y rounded-lg border bg-card" data-testid="custom-field-list">
                                        {ordered.map((f, i) => (
                                            <li key={f.id} draggable onDragStart={() => setDragging(f.id)} onDragEnd={() => setDragging(null)}
                                                onDragOver={(e) => e.preventDefault()} onDrop={(e) => onDrop(e, i)}
                                                className={cn('flex items-start gap-3 px-4 py-3 text-sm', dragging === f.id && 'opacity-50')}>
                                                <GripVertical className="mt-0.5 hidden size-4 shrink-0 cursor-grab text-muted-foreground sm:block" aria-hidden />
                                                <div className="grid min-w-0 flex-1 gap-x-4 gap-y-1 sm:grid-cols-[minmax(0,1.15fr)_minmax(0,0.95fr)_minmax(0,1.4fr)]">
                                                    <div className="min-w-0">
                                                        <p className="font-medium">{fieldLabel(f, lang)}</p>
                                                        <p className="break-all font-mono text-xs text-muted-foreground">{f.key}</p>
                                                    </div>
                                                    <div className="min-w-0">
                                                        <p>{t(`customFields.type.${f.type}`)}{f.unit && <span className="text-muted-foreground"> ({f.unit})</span>}</p>
                                                        {f.section && <p className="text-muted-foreground">{f.section}</p>}
                                                    </div>
                                                    <div className="min-w-0 text-muted-foreground">
                                                        <p>{t('customFields.settings.records', { count: usage[f.key] ?? 0 })}</p>
                                                        {f.required && <p className="first-letter:uppercase">{t('customFields.settings.required_short')}</p>}
                                                        {f.visible_roles.length === 1 && f.visible_roles[0] === 'admin' && <p className="first-letter:uppercase">{t('customFields.settings.visible_admin')}</p>}
                                                        {f.locked_states.length > 0 && (
                                                            <p className="first-letter:uppercase">{t('customFields.settings.locked_short', { states: f.locked_states.map((s) => entity?.states.find((x) => x.key === s)?.name[en ? 'en' : 'it'] ?? s).join(', ') })}</p>
                                                        )}
                                                    </div>
                                                </div>
                                                <div className="-my-1 flex shrink-0 items-center max-sm:-mr-2 max-sm:flex-col">
                                                    <span className="flex">
                                                        <IconButton icon={ArrowUp} label={t('customFields.settings.move_up', { label: f.label })} disabled={i === 0 || reorder.isPending} onClick={() => move(i, i - 1)} />
                                                        <IconButton icon={ArrowDown} label={t('customFields.settings.move_down', { label: f.label })} disabled={i === ordered.length - 1 || reorder.isPending} onClick={() => move(i, i + 1)} />
                                                    </span>
                                                    <span className="flex">
                                                        <IconButton icon={Pencil} label={t('customFields.settings.edit', { label: f.label })} onClick={() => setEditor({ field: f })} />
                                                        <IconButton icon={Trash2} label={t('customFields.settings.delete', { label: f.label })} onClick={() => setToDelete(f)} />
                                                    </span>
                                                </div>
                                            </li>
                                        ))}
                                    </ul>
                                    {ordered.length > 1 && <p className="text-sm text-muted-foreground">{t('customFields.settings.order_help')}</p>}
                                </>
                            )}
                            {deleted.length > 0 && (
                                <details className="rounded-lg border bg-card">
                                    <summary className="cursor-pointer px-4 py-3 text-sm font-medium">{t('customFields.settings.deleted_title', { count: deleted.length })}</summary>
                                    <p className="px-4 pb-3 text-sm text-muted-foreground">{t('customFields.settings.deleted_help')}</p>
                                    <ul className="divide-y border-t">
                                        {deleted.map((f) => (
                                            <li key={f.id} className="flex items-center gap-3 px-4 py-2.5 text-sm">
                                                <div className="grid min-w-0 flex-1 gap-x-4 sm:grid-cols-2">
                                                    <div><p className="font-medium">{fieldLabel(f, lang)}</p><p className="font-mono text-xs text-muted-foreground">{f.key}</p></div>
                                                    <p className="text-muted-foreground">{t('customFields.settings.records_kept', { count: usage[f.key] ?? 0 })}</p>
                                                </div>
                                                <Button variant="outline" size="sm" disabled={restore.isPending} onClick={() => restore.mutate(f.id)}>{t('customFields.settings.restore')}</Button>
                                            </li>
                                        ))}
                                    </ul>
                                </details>
                            )}
                        </QueryState>
                    </section>
                </div>
            </QueryState>
            {editor && entity && (
                <FieldEditorDialog key={editor.field?.id ?? 'new'} open onOpenChange={(v) => { if (!v) setEditor(null); }} entity={entity}
                    field={editor.field} usage={editor.field ? usage[editor.field.key] ?? 0 : 0} sections={sections} linkTargets={linkTargets}
                    onSaved={(d) => { refresh(); showApiSuccess(editor.field ? t('customFields.settings.updated', { label: d.label }) : t('customFields.settings.created', { label: d.label })); }} />
            )}
            <PresetsDialog open={presetsOpen} onOpenChange={setPresetsOpen} entities={entities} existing={allKeys.data ?? new Set()} />
            <ConfirmDialog open={!!toDelete} destructive
                title={t('customFields.settings.delete_title', { label: toDelete?.label ?? '' })}
                description={(toDelete && (usage[toDelete.key] ?? 0) > 0
                    ? t('customFields.settings.delete_desc_used', { count: usage[toDelete.key] ?? 0 })
                    : t('customFields.settings.delete_desc')) + ' ' + t('customFields.settings.delete_desc_restore')}
                confirmLabel={t('customFields.settings.delete_confirm')}
                onConfirm={() => { if (toDelete) remove.mutate(toDelete.id); }}
                onCancel={() => setToDelete(null)} />
        </>
    );
}
