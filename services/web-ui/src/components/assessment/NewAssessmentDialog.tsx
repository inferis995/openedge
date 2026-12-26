import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Trash2 } from '@/components/icons';
import { assessmentApi, type CreateInput, type EntityType } from '@/api/assessment';
import { InventoryZonePicker } from '@/components/ot/common';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Textarea } from '@/components/ui/textarea';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { tx } from '@/lib/assessment';
import { splitName } from './format';

interface ZoneDraft { name: string; sl_target: number; description: string; zone_ref?: number }

/** A new assessment: against what, on which zones, and what the report will say of its scope. */
export function NewAssessmentDialog({ org, onClose }: { org: number; onClose: (id?: number) => void }) {
    const { t, i18n } = useTranslation();
    const ui = i18n.language;
    const qc = useQueryClient();
    const fws = useQuery({ queryKey: ['asm-frameworks', org], queryFn: () => assessmentApi.frameworks(org) });
    const [title, setTitle] = useState('');
    const [picked, setPicked] = useState<string[]>(['quickcheck']);
    const [lang, setLang] = useState<'it' | 'en'>(ui.startsWith('en') ? 'en' : 'it');
    const [zones, setZones] = useState<ZoneDraft[]>([{ name: t('asm.zone_default'), sl_target: 2, description: '' }]);
    const [scope, setScope] = useState('');
    const [lines, setLines] = useState('');
    const [tried, setTried] = useState(false);
    // A catalog whose questions depend on the entity type (ACN baseline): the
    // organization's own is proposed, important when its NIS2 profile has none.
    const me = useQuery({ queryKey: ['asm-me', org], queryFn: () => assessmentApi.me(org), staleTime: 30_000 });
    const [entityPicked, setEntityPicked] = useState<EntityType | null>(null);
    const entity: EntityType = entityPicked ?? (me.data?.entity_type || 'important');
    const entityScoped = (fws.data ?? []).find((f) => f.by_entity && picked.includes(f.key));
    const zoneScoped = (fws.data ?? []).some((f) => f.zone_scoped && picked.includes(f.key));
    const save = useMutation({
        mutationFn: () => {
            const body: CreateInput = {
                title, frameworks: picked, language: lang,
                scope: { description: scope.trim(), lines: lines.split(',').map((l) => l.trim()).filter(Boolean) },
            };
            if (entityScoped) body.entity_type = entity;
            if (zoneScoped) body.zones = zones.filter((z) => z.name.trim()).map((z) => ({ ...z, name: z.name.trim() }));
            return assessmentApi.create(org, body);
        },
        onSuccess: (a) => { void qc.invalidateQueries({ queryKey: ['asm-list'] }); onClose(a.id); },
        onError: (e) => showApiError(e, t('asm.create_failed')),
    });
    const toggle = (k: string) => setPicked((p) => (p.includes(k) ? p.filter((x) => x !== k) : [...p, k]));
    const setZone = (i: number, p: Partial<ZoneDraft>) => setZones((zs) => zs.map((x, j) => (j === i ? { ...x, ...p } : x)));
    const noTitle = !title.trim();
    const noFramework = picked.length === 0;
    const noZone = zoneScoped && !zones.some((z) => z.name.trim());
    const create = () => {
        setTried(true);
        if (!noTitle && !noFramework && !noZone) save.mutate();
    };
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle>{t('asm.new')}</DialogTitle>
                    <DialogDescription>{t('asm.new_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-5">
                    <Field label={t('asm.title_field')} htmlFor="asm-title" error={tried && noTitle && t('asm.need_title')}>
                        <Input id="asm-title" value={title} onChange={(e) => setTitle(e.target.value)} placeholder={t('asm.title_placeholder')} autoFocus />
                    </Field>
                    <fieldset className="min-w-0 space-y-1.5">
                        <legend className="text-sm font-medium">{t('asm.frameworks')}</legend>
                        <QueryState isLoading={fws.isLoading} error={fws.data ? undefined : fws.error} onRetry={() => void fws.refetch()} skeleton="form">
                            <div className="divide-y rounded-lg border">
                                {(fws.data ?? []).map((f) => {
                                    const n = splitName(f.name, ui);
                                    return (
                                        <div key={f.key} className="flex items-start gap-2 pr-2">
                                            <label className="flex min-w-0 flex-1 cursor-pointer items-start gap-3 py-2.5 pl-3">
                                                <input type="checkbox" className="mt-0.5" checked={picked.includes(f.key)} onChange={() => toggle(f.key)} />
                                                <span className="min-w-0 text-sm">
                                                    <span className="block font-medium">{n.short}</span>
                                                    {n.rest && <span className="block text-muted-foreground">{n.rest}</span>}
                                                </span>
                                            </label>
                                            <span className="shrink-0 pt-2.5 text-right text-sm text-muted-foreground">{t('asm.questions_count', { count: f.questions })}
                                                {f.custom > 0 && <span className="block text-xs">{t('asm.fw_custom', { count: f.custom })}</span>}</span>
                                            {tx(f.description, ui) ? <InfoTip className="mt-2" label={t('asm.fw_about', { name: n.short })}>{tx(f.description, ui)}</InfoTip> : <span className="w-6" />}
                                        </div>
                                    );
                                })}
                            </div>
                        </QueryState>
                        {tried && noFramework && <FormError>{t('asm.need_framework')}</FormError>}
                    </fieldset>
                    {entityScoped?.by_entity && (
                        <Field label={t('asm.entity.label')} htmlFor="asm-entity" hint={t(me.data?.entity_type ? 'asm.entity.from_profile' : 'asm.entity.not_recorded')}>
                            <NativeSelect id="asm-entity" value={entity} onChange={(e) => setEntityPicked(e.target.value as EntityType)}>
                                {(['important', 'essential'] as const).map((k) => (
                                    <option key={k} value={k}>{t(`asm.entity.${k}`)}, {t('asm.entity.requirements', { count: entityScoped.by_entity?.[k] ?? 0 })}</option>
                                ))}
                            </NativeSelect>
                        </Field>
                    )}
                    {zoneScoped && (
                        <fieldset className="min-w-0 space-y-2">
                            <legend className="text-sm font-medium">{t('asm.zones')}</legend>
                            <p className="text-xs text-muted-foreground">{t('asm.zones_help')}</p>
                            <InventoryZonePicker org={org} taken={zones.flatMap((z) => (z.zone_ref ? [z.zone_ref] : []))}
                                onPick={(z) => setZones((zs) => [...zs.filter((x) => x.name.trim() && x.name !== t('asm.zone_default')), z])} />
                            <div className="grid grid-cols-[minmax(0,1fr)_7rem_auto] items-center gap-2">
                                <span className="text-xs font-medium text-muted-foreground" aria-hidden>{t('asm.zone_name')}</span><span className="text-xs font-medium text-muted-foreground" aria-hidden>{t('asm.sl_target')}</span><span />
                                {zones.map((z, i) => [
                                    <Input key={`n${i}`} aria-label={t('asm.zone_name')} value={z.name} onChange={(e) => setZone(i, { name: e.target.value })} />,
                                    <NativeSelect key={`s${i}`} aria-label={t('asm.sl_target')} value={z.sl_target} onChange={(e) => setZone(i, { sl_target: Number(e.target.value) })}>
                                        {[1, 2, 3, 4].map((s) => <option key={s} value={s}>SL {s}</option>)}
                                    </NativeSelect>,
                                    <IconButton key={`d${i}`} icon={Trash2} label={t('asm.zone_remove')} disabled={zones.length < 2} onClick={() => setZones((zs) => zs.filter((_, j) => j !== i))} />,
                                ])}
                            </div>
                            <Button type="button" variant="outline" size="sm" onClick={() => setZones((zs) => [...zs, { name: '', sl_target: 2, description: '' }])}>
                                <Plus className="size-4" aria-hidden />{t('asm.zone_add')}</Button>
                            {tried && noZone && <FormError>{t('asm.need_zone')}</FormError>}
                        </fieldset>
                    )}
                    <Field label={t('asm.scope')} htmlFor="asm-scope" optional>
                        <Textarea id="asm-scope" rows={2} value={scope} onChange={(e) => setScope(e.target.value)} placeholder={t('asm.scope_placeholder')} />
                    </Field>
                    <div className="grid grid-cols-[minmax(0,1fr)] gap-4 sm:grid-cols-[minmax(0,1fr)_11rem]">
                        <Field label={t('asm.lines')} htmlFor="asm-lines" optional hint={t('asm.lines_hint')}>
                            <Input id="asm-lines" value={lines} onChange={(e) => setLines(e.target.value)} placeholder={t('asm.lines_placeholder')} />
                        </Field>
                        <Field label={t('asm.language')} htmlFor="asm-lang">
                            <NativeSelect id="asm-lang" value={lang} onChange={(e) => setLang(e.target.value as 'it' | 'en')}>
                                <option value="it">Italiano</option><option value="en">English</option>
                            </NativeSelect>
                        </Field>
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                    <Button disabled={save.isPending} onClick={create}>{t('asm.create')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
