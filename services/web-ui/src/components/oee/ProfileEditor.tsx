import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { areasApi } from '@/api/areas';
import { oeeApi, type OEEProfile } from '@/api/dashboard';
import { tagsApi } from '@/api/tags';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { formatApiError, showApiSuccess } from '@/lib/api-error-handler';
import { likelyTag, newProfile, profileForm, profileProblems, profileRequest, type ProfileForm } from '@/lib/oeeProfile';
import { typedNumber } from '@/lib/typedNumber';
import { TagField } from './TagField';

/** The windows the dashboard's figures are about, in hours. */
const WINDOWS = [1, 4, 8, 12, 24];

/** Makes a line, or changes one. Mounted anew for each: the form starts from what it is given. */
export function ProfileEditor({ profile, onClose }: { profile: OEEProfile | null; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const queries = useQueryClient();
    const [f, setF] = useState<ProfileForm>(profile ? profileForm(profile, i18n.language) : newProfile);
    const [tried, setTried] = useState(false);
    const set = <K extends keyof ProfileForm>(key: K, v: ProfileForm[K]) => setF((was) => ({ ...was, [key]: v }));
    const problems = profileProblems(f, i18n.language);
    const wrong = (key: keyof typeof problems) => {
        const p = problems[key];
        return p && (tried || p !== 'name_required') ? t(`oeeProfiles.${p}`) : undefined;
    };

    const areas = useQuery({ queryKey: ['areas-all'], queryFn: () => areasApi.getAll() });
    const save = useMutation({
        mutationFn: async () => {
            const body = profileRequest(f, profile, i18n.language);
            return profile ? oeeApi.updateProfile(profile.id, body) : oeeApi.createProfile(body);
        },
        onSuccess: () => {
            showApiSuccess(t(profile ? 'oeeProfiles.updated' : 'oeeProfiles.created'));
            void queries.invalidateQueries({ queryKey: ['oee-profiles'] });
            void queries.invalidateQueries({ queryKey: ['oee-hierarchy'] });
            void queries.invalidateQueries({ queryKey: ['dashboard-overview'] });
            onClose();
        },
    });
    const submit = () => {
        setTried(true);
        if (Object.keys(problems).length === 0) save.mutate();
    };
    const id = useId();
    const windows = [...new Set([...WINDOWS, f.window_minutes / 60])].sort((a, b) => a - b);

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-2xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{t(profile ? 'oeeProfiles.edit_title' : 'oeeProfiles.new_title')}</DialogTitle>
                    <DialogDescription>{t('oeeProfiles.editor_desc')}</DialogDescription>
                </DialogHeader>
                <form id={id} className="grid gap-5 py-2" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('common.name')} htmlFor={`${id}-name`} error={wrong('name')}>
                            <Input id={`${id}-name`} value={f.name} onChange={(e) => set('name', e.target.value)} placeholder={t('oeeProfiles.name_placeholder')} />
                        </Field>
                        <Field label={t('oeeProfiles.area')} htmlFor={`${id}-area`} optional>
                            <NativeSelect id={`${id}-area`} className="w-full" value={f.area_id ?? ''} onChange={(e) => set('area_id', e.target.value ? Number(e.target.value) : null)}>
                                <option value="">{t('oeeProfiles.no_area')}</option>
                                {(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('oeeProfiles.description')} htmlFor={`${id}-desc`} optional className="sm:col-span-2">
                            <Input id={`${id}-desc`} value={f.description} onChange={(e) => set('description', e.target.value)} />
                        </Field>
                        <Field label={t('oeeProfiles.window')} htmlFor={`${id}-win`} hint={t('oeeProfiles.window_hint')}>
                            <NativeSelect id={`${id}-win`} className="w-full" value={f.window_minutes} onChange={(e) => set('window_minutes', Number(e.target.value))}>
                                {windows.map((h) => <option key={h} value={h * 60}>{t('oeeProfiles.last_hours', { count: h })}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('oeeProfiles.target_oee')} htmlFor={`${id}-target`} error={wrong('target_oee')}>
                            <Input id={`${id}-target`} inputMode="decimal" value={f.target_oee} onChange={(e) => set('target_oee', e.target.value)} />
                        </Field>
                    </div>
                    <Tags f={f} set={set} id={id} wrong={wrong} />
                    <Planned f={f} set={set} id={id} />
                    <FormError>{save.error ? formatApiError(save.error).message : undefined}</FormError>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={save.isPending}>{t('common.cancel')}</Button>
                    <Button type="submit" form={id} disabled={save.isPending}>{t(profile ? 'oeeProfiles.save_changes' : 'oeeProfiles.create_profile')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

type Setter = <K extends keyof ProfileForm>(key: K, v: ProfileForm[K]) => void;

/** What the three factors are measured with. */
function Tags({ f, set, id, wrong }: { f: ProfileForm; set: Setter; id: string; wrong: (key: 'pieces_per_hour' | 'run') => string | undefined }) {
    const { t, i18n } = useTranslation();
    const { data } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000 });
    const all = data ?? [];
    const here = f.area_id === null ? all : all.filter((x) => x.area_id === f.area_id);
    const taken = [f.run_time_tag_id, f.produced_tag_id, f.good_tag_id];
    // The tags of the line's area, and those it has: a line may span areas.
    const tags = here.length > 0 ? [...here, ...all.filter((x) => x.area_id !== f.area_id && f.area_id !== null && taken.includes(x.id))] : all;
    const from = typedNumber(f.run_from, i18n.language) ?? null, to = typedNumber(f.run_to, i18n.language) ?? null;
    const run = tags.find((x) => x.id === f.run_time_tag_id);
    return (
        <fieldset className="grid gap-4 border-t pt-4">
            <legend className="sr-only">{t('oeeProfiles.tags')}</legend>
            <TagField id={`${id}-run`} role="running" tags={tags} value={f.run_time_tag_id} onChange={(v) => set('run_time_tag_id', v)}
                label={t('oeeProfiles.run_tag')} hint={t('oeeProfiles.run_tag_hint')} likely={likelyTag(here, 'running', taken)} band={{ from, to }}>
                {run?.data_type !== 'BOOL' && (
                    <div className="grid gap-1.5">
                        <div className="flex flex-wrap items-center gap-2 text-sm">
                            <span>{t('oeeProfiles.runs_from')}</span>
                            <Input inputMode="decimal" className="w-24" aria-label={t('oeeProfiles.runs_from_label')} value={f.run_from} onChange={(e) => set('run_from', e.target.value)} />
                            <span>{t('oeeProfiles.runs_to')}</span>
                            <Input inputMode="decimal" className="w-24" aria-label={t('oeeProfiles.runs_to_label')} value={f.run_to} onChange={(e) => set('run_to', e.target.value)} />
                        </div>
                        {wrong('run')
                            ? <p role="alert" className="text-xs font-medium text-status-critical">{wrong('run')}</p>
                            : <p className="text-xs text-muted-foreground">{t('oeeProfiles.runs_hint')}</p>}
                    </div>
                )}
            </TagField>
            {f.run_time_tag_id === null && (
                <Field label={t('oeeProfiles.availability_mode')} htmlFor={`${id}-mode`}
                    hint={t(f.availability_mode === 'alarms' ? 'oeeProfiles.by_alarms_hint' : 'oeeProfiles.by_values_hint')}>
                    <NativeSelect id={`${id}-mode`} className="w-full" value={f.availability_mode} onChange={(e) => set('availability_mode', e.target.value)}>
                        <option value="values">{t('oeeProfiles.by_values')}</option>
                        <option value="alarms">{t('oeeProfiles.by_alarms')}</option>
                    </NativeSelect>
                </Field>
            )}
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_11rem]">
                <TagField id={`${id}-made`} role="counter" tags={tags} value={f.produced_tag_id} onChange={(v) => set('produced_tag_id', v)}
                    label={t('oeeProfiles.produced_tag')} hint={t('oeeProfiles.produced_tag_hint')} likely={likelyTag(here, 'produced', taken)} />
                <Field label={t('oeeProfiles.pieces_per_hour')} htmlFor={`${id}-pph`} error={wrong('pieces_per_hour')} hint={t('oeeProfiles.pieces_per_hour_hint')}>
                    <Input id={`${id}-pph`} inputMode="decimal" value={f.pieces_per_hour} onChange={(e) => set('pieces_per_hour', e.target.value)} />
                </Field>
            </div>
            <TagField id={`${id}-good`} role="counter" tags={tags} value={f.good_tag_id} onChange={(v) => set('good_tag_id', v)}
                label={t('oeeProfiles.good_tag')} hint={t('oeeProfiles.good_tag_hint')} likely={f.produced_tag_id === null ? undefined : likelyTag(here, 'good', taken)} />
        </fieldset>
    );
}

/** What of the time counts as planned production. */
function Planned({ f, set, id }: { f: ProfileForm; set: Setter; id: string }) {
    const { t } = useTranslation();
    return (
        <fieldset className="grid gap-4 border-t pt-4">
            <legend className="sr-only">{t('oeeProfiles.planned')}</legend>
            {(['respect_shifts', 'respect_maintenance', 'enabled'] as const).map((key) => (
                <div key={key} className="flex items-start gap-3">
                    <Switch id={`${id}-${key}`} checked={f[key]} onCheckedChange={(v) => set(key, v)} aria-describedby={`${id}-${key}-hint`} />
                    <div className="grid gap-0.5">
                        <Label htmlFor={`${id}-${key}`}>{t(`oeeProfiles.${key}`)}</Label>
                        <p id={`${id}-${key}-hint`} className="text-xs text-muted-foreground">{t(`oeeProfiles.${key}_hint`)}</p>
                    </div>
                </div>
            ))}
        </fieldset>
    );
}
