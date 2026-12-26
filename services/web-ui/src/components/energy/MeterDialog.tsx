import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { InfoTip } from '@/components/verticals/kit';
import type { Meter } from '@/api/energy';
import type { Area, Site, Tag } from '@/types';
import { CARRIERS, FieldGroup, numOrNull, TagOptions } from './common';

/** A meter: which one it is, where it hangs in the tree, what it reads, what it is compared with. */
export function MeterDialog({ initial, meters, sites, areas, tags, saving, onSave, onClose }: {
    initial: Partial<Meter>;
    meters: Meter[];
    sites: Site[];
    areas: Area[];
    tags: Tag[];
    saving: boolean;
    onSave: (m: Partial<Meter>) => void;
    onClose: () => void;
}) {
    const { t } = useTranslation();
    const [edit, setEdit] = useState(initial);
    const [tried, setTried] = useState(false);
    const set = (p: Partial<Meter>) => setEdit((cur) => ({ ...cur, ...p }));
    const parents = meters.filter((m) => m.id !== edit.id && m.site_id === edit.site_id && m.carrier === edit.carrier);
    const errors = {
        name: !edit.name?.trim() && t('energy.meters.need_name'),
        parent: edit.kind === 'sub' && !edit.parent_id && t(parents.length === 0 ? 'energy.meters.need_general' : 'energy.meters.need_parent'),
        tag: edit.kind === 'virtual' && !edit.tag_id && t('energy.meters.need_tag'),
        multiplier: !((edit.multiplier ?? 1) > 0) && t('energy.meters.need_multiplier'),
    };
    const error = (k: keyof typeof errors) => (tried && errors[k]) || undefined;
    const save = () => {
        setTried(true);
        if (!Object.values(errors).some(Boolean)) onSave(edit);
    };
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{edit.id ? t('energy.meters.edit') : t('energy.meters.add')}</DialogTitle></DialogHeader>
                <FieldGroup>
                    <Field label={t('energy.meters.name')} htmlFor="em-name" error={error('name')}>
                        <Input id="em-name" value={edit.name ?? ''} onChange={(e) => set({ name: e.target.value })} />
                    </Field>
                    <Field label={t('energy.meters.code')} htmlFor="em-code" optional>
                        <Input id="em-code" value={edit.code ?? ''} onChange={(e) => set({ code: e.target.value })} />
                    </Field>
                    <Field label={t('energy.carrier')} htmlFor="em-carrier">
                        <NativeSelect id="em-carrier" className="w-full" value={edit.carrier} onChange={(e) => set({ carrier: e.target.value as Meter['carrier'], parent_id: null })}>
                            {CARRIERS.map((c) => <option key={c} value={c}>{t(`energy.carriers.${c}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.meters.kind')} htmlFor="em-kind">
                        <NativeSelect id="em-kind" className="w-full" value={edit.kind} onChange={(e) => set({ kind: e.target.value as Meter['kind'] })}>
                            {(['general', 'sub', 'virtual'] as const).map((k) => <option key={k} value={k}>{t(`energy.meters.kinds.${k}`)}</option>)}
                        </NativeSelect>
                    </Field>
                </FieldGroup>
                <FieldGroup title={t('energy.meters.group_place')}>
                    <Field label={t('energy.site')} htmlFor="em-site">
                        <NativeSelect id="em-site" className="w-full" value={edit.site_id ?? ''} onChange={(e) => set({ site_id: Number(e.target.value), area_id: null, parent_id: null })}>
                            {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.meters.area')} htmlFor="em-area">
                        <NativeSelect id="em-area" className="w-full" value={edit.area_id ?? ''} onChange={(e) => set({ area_id: numOrNull(e.target.value) })}>
                            <option value="">{t('energy.meters.no_area')}</option>
                            {areas.filter((a) => a.site_id === edit.site_id).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.meters.parent')} htmlFor="em-parent" error={error('parent')}>
                        <NativeSelect id="em-parent" className="w-full" value={edit.parent_id ?? ''} onChange={(e) => set({ parent_id: numOrNull(e.target.value) })}>
                            <option value="">{t('energy.meters.no_parent')}</option>
                            {parents.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.cost_center')} htmlFor="em-cc" optional>
                        <Input id="em-cc" value={edit.cost_center ?? ''} onChange={(e) => set({ cost_center: e.target.value })} />
                    </Field>
                </FieldGroup>
                <FieldGroup title={t('energy.meters.group_reading')}>
                    <Field label={t('energy.meters.tag')} htmlFor="em-tag" error={error('tag')} className="sm:col-span-2">
                        <NativeSelect id="em-tag" className="w-full" value={edit.tag_id ?? ''} onChange={(e) => set({ tag_id: numOrNull(e.target.value) })}>
                            <option value="">{t('energy.meters.no_tag')}</option>
                            <TagOptions tags={tags} />
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.meters.mode')} htmlFor="em-mode" action={<InfoTip className="-my-1" label={t('energy.meters.mode')}>{t('vx.meters.mode_hint')}</InfoTip>}>
                        <NativeSelect id="em-mode" className="w-full" value={edit.mode} onChange={(e) => set({ mode: e.target.value as Meter['mode'] })}>
                            {(['counter', 'power'] as const).map((k) => <option key={k} value={k}>{t(`energy.meters.modes.${k}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('energy.meters.multiplier')} htmlFor="em-mult" error={error('multiplier')}
                        action={<InfoTip className="-my-1" label={t('energy.meters.multiplier')}>{t('vx.meters.multiplier_hint')}</InfoTip>}>
                        <Input id="em-mult" type="number" step="any" className="sm:w-32" value={edit.multiplier ?? 1} onChange={(e) => set({ multiplier: Number(e.target.value) })} />
                    </Field>
                </FieldGroup>
                {edit.carrier === 'electricity' && (
                    <FieldGroup title={t('energy.meters.group_peak')}>
                        <Field label={t('energy.meters.power_tag')} htmlFor="em-ptag" optional className="sm:col-span-2">
                            <NativeSelect id="em-ptag" className="w-full" value={edit.power_tag_id ?? ''} onChange={(e) => set({ power_tag_id: numOrNull(e.target.value) })}>
                                <option value="">{t('energy.meters.no_tag')}</option>
                                <TagOptions tags={tags} />
                            </NativeSelect>
                        </Field>
                        <Field label={t('energy.meters.contracted_kw')} htmlFor="em-contracted" optional>
                            <Input id="em-contracted" type="number" step="any" className="sm:w-32" value={edit.contracted_kw ?? ''} onChange={(e) => set({ contracted_kw: numOrNull(e.target.value) })} />
                        </Field>
                        <Field label={t('energy.meters.threshold_kw')} htmlFor="em-threshold" optional hint={t('energy.meters.threshold_hint')}>
                            <Input id="em-threshold" type="number" step="any" className="sm:w-32" value={edit.peak_threshold_kw ?? ''} onChange={(e) => set({ peak_threshold_kw: numOrNull(e.target.value) })} />
                        </Field>
                    </FieldGroup>
                )}
                <FieldGroup>
                    <Field label={t('energy.meters.notes')} htmlFor="em-notes" optional className="sm:col-span-2">
                        <Textarea id="em-notes" rows={2} value={edit.notes ?? ''} onChange={(e) => set({ notes: e.target.value })} />
                    </Field>
                    <label className="flex items-center gap-2.5 text-sm font-medium sm:col-span-2 max-sm:min-h-11">
                        <Switch checked={edit.enabled ?? true} onCheckedChange={(v) => set({ enabled: v })} /> {t('energy.meters.enabled')}
                    </label>
                </FieldGroup>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={saving} onClick={save}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
