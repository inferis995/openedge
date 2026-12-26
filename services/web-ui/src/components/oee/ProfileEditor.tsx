import { useId, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { areasApi } from '@/api/areas';
import { oeeApi, type OEEProfile } from '@/api/dashboard';
import { tagsApi } from '@/api/tags';
import { Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field, FormError } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { formatApiError, showApiSuccess } from '@/lib/api-error-handler';
import { focusField } from '@/lib/focusField';
import { windowHours } from '@/lib/oee';
import { likelyTags, newProfile, profileForm, profileProblems, profileRequest, type ProfileForm } from '@/lib/oeeProfile';
import { typedNumber } from '@/lib/typedNumber';
import { TagField } from './TagField';

/** The windows the dashboard's figures are about, in minutes. */
const WINDOWS = [60, 240, 480, 720, 1440];

/** The fields that can be wrong, in the order they are on screen, and the end of their id. */
const CHECKED = [['name', 'name'], ['run', 'run-from'], ['pieces_per_hour', 'pph'], ['target_oee', 'target']] as const;

/** A part of the form: its title and a line above, no box. */
const Part = ({ title, children }: { title: string; children: ReactNode }) => (
    <section className="space-y-3 border-t pt-4 first:border-t-0 first:pt-0">
        <h3 className="text-sm font-semibold">{title}</h3>
        {children}
    </section>
);

const SwitchRow = ({ id, label, hint, checked, onChange }: { id: string; label: string; hint: string; checked: boolean; onChange: (v: boolean) => void }) => (
    <div className="flex items-start justify-between gap-6 py-2.5 first:pt-0 last:pb-0">
        <div className="min-w-0 space-y-0.5">
            <Label htmlFor={id} className="cursor-pointer">{label}</Label>
            <p id={`${id}-hint`} className="text-xs text-muted-foreground">{hint}</p>
        </div>
        <Switch id={id} checked={checked} onCheckedChange={onChange} aria-describedby={`${id}-hint`} />
    </div>
);

/** Makes a line, or changes one. Mounted anew for each: the form starts from what it is given. */
export function ProfileEditor({ profile, onClose }: { profile: OEEProfile | null; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const queries = useQueryClient();
    const id = useId();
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
        const first = CHECKED.find(([key]) => problems[key]);
        if (first) focusField(`${id}-${first[1]}`);
        else save.mutate();
    };
    const windows = [...new Set([...WINDOWS, f.window_minutes])].sort((a, b) => a - b);

    return (
        <Dialog open onOpenChange={(open) => !open && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{t(profile ? 'oeeProfiles.edit_title' : 'oeeProfiles.new_title')}</DialogTitle>
                    <DialogDescription>{t('oeeProfiles.editor_desc')}</DialogDescription>
                </DialogHeader>
                <form id={id} className="space-y-5" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                    <Part title={t('oeeProfiles.part_unit')}>
                        <div className="grid gap-4 md:grid-cols-2">
                            <Field label={t('common.name')} htmlFor={`${id}-name`} error={wrong('name')}>
                                <Input id={`${id}-name`} aria-invalid={!!wrong('name')} value={f.name} onChange={(e) => set('name', e.target.value)} placeholder={t('oeeProfiles.name_placeholder')} />
                            </Field>
                            <Field label={t('oeeProfiles.area')} htmlFor={`${id}-area`} optional>
                                <NativeSelect id={`${id}-area`} className="w-full" value={f.area_id ?? ''} onChange={(e) => set('area_id', e.target.value ? Number(e.target.value) : null)}>
                                    <option value="">{t('oeeProfiles.no_area')}</option>
                                    {(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('oeeProfiles.description')} htmlFor={`${id}-desc`} optional className="md:col-span-2">
                                <Input id={`${id}-desc`} value={f.description} onChange={(e) => set('description', e.target.value)} />
                            </Field>
                        </div>
                        <SwitchRow id={`${id}-enabled`} label={t('oeeProfiles.enabled')} hint={t('oeeProfiles.enabled_hint')} checked={f.enabled} onChange={(v) => set('enabled', v)} />
                    </Part>
                    <Part title={t('oeeProfiles.tags')}><Tags f={f} set={set} id={id} wrong={wrong} /></Part>
                    <Part title={t('oeeProfiles.part_calc')}>
                        <div className="grid gap-4 md:grid-cols-2">
                            <Field label={t('oeeProfiles.window')} htmlFor={`${id}-win`} hint={t('oeeProfiles.window_hint')}>
                                <NativeSelect id={`${id}-win`} className="w-full" value={f.window_minutes} onChange={(e) => set('window_minutes', Number(e.target.value))}>
                                    {windows.map((m) => <option key={m} value={m}>{t('oeeProfiles.last_hours', windowHours(m, i18n.language))}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('oeeProfiles.target_oee')} htmlFor={`${id}-target`} error={wrong('target_oee')}>
                                <Input id={`${id}-target`} inputMode="decimal" aria-invalid={!!wrong('target_oee')} className="md:w-28" value={f.target_oee} onChange={(e) => set('target_oee', e.target.value)} />
                            </Field>
                        </div>
                        <div className="divide-y">
                            {(['respect_shifts', 'respect_maintenance'] as const).map((key) => (
                                <SwitchRow key={key} id={`${id}-${key}`} label={t(`oeeProfiles.${key}`)} hint={t(`oeeProfiles.${key}_hint`)} checked={f[key]} onChange={(v) => set(key, v)} />
                            ))}
                        </div>
                    </Part>
                    <FormError>{save.error ? formatApiError(save.error).message : undefined}</FormError>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose} disabled={save.isPending}>{t('common.cancel')}</Button>
                    <Button type="submit" form={id} disabled={save.isPending}>
                        {save.isPending && <Loader2 size={16} className="animate-spin" />}{t(profile ? 'oeeProfiles.save_changes' : 'oeeProfiles.create_profile')}
                    </Button>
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
    const likely = likelyTags(tags, f);
    return (
        <div className="divide-y">
            <TagField id={`${id}-run`} role="running" tags={tags} value={f.run_time_tag_id} band={{ from, to }}
                // The values one tag runs at say nothing of another.
                onChange={(v) => { set('run_time_tag_id', v); set('run_from', ''); set('run_to', ''); }}
                label={t('oeeProfiles.run_tag')} hint={t('oeeProfiles.run_tag_hint')} likely={likely.running}>
                {f.run_time_tag_id === null ? (
                    <Field label={t('oeeProfiles.availability_mode')} htmlFor={`${id}-mode`}
                        hint={t(f.availability_mode === 'alarms' ? 'oeeProfiles.by_alarms_hint' : 'oeeProfiles.by_values_hint')}>
                        <NativeSelect id={`${id}-mode`} className="w-full" value={f.availability_mode} onChange={(e) => set('availability_mode', e.target.value)}>
                            <option value="values">{t('oeeProfiles.by_values')}</option>
                            <option value="alarms">{t('oeeProfiles.by_alarms')}</option>
                        </NativeSelect>
                    </Field>
                ) : run?.data_type !== 'BOOL' && (
                    <div className="grid gap-1.5">
                        <div className="flex flex-wrap items-center gap-2 text-sm">
                            <span>{t('oeeProfiles.runs_from')}</span>
                            <Input id={`${id}-run-from`} inputMode="decimal" aria-invalid={!!wrong('run')} className="w-24 text-right" aria-label={t('oeeProfiles.runs_from_label')} value={f.run_from} onChange={(e) => set('run_from', e.target.value)} />
                            <span>{t('oeeProfiles.runs_to')}</span>
                            <Input inputMode="decimal" aria-invalid={!!wrong('run')} className="w-24 text-right" aria-label={t('oeeProfiles.runs_to_label')} value={f.run_to} onChange={(e) => set('run_to', e.target.value)} />
                        </div>
                        <Note error={wrong('run')}>{t('oeeProfiles.runs_hint')}</Note>
                    </div>
                )}
            </TagField>
            <TagField id={`${id}-made`} role="counter" tags={tags} value={f.produced_tag_id} onChange={(v) => set('produced_tag_id', v)}
                label={t('oeeProfiles.produced_tag')} hint={t('oeeProfiles.produced_tag_hint')} likely={likely.produced}>
                <div className="grid gap-1.5">
                    <div className="flex flex-wrap items-center gap-2 text-sm">
                        <Label htmlFor={`${id}-pph`} className="font-normal">{t('oeeProfiles.top_rate')}</Label>
                        <Input id={`${id}-pph`} inputMode="decimal" aria-invalid={!!wrong('pieces_per_hour')} className="w-24 text-right" value={f.pieces_per_hour} onChange={(e) => set('pieces_per_hour', e.target.value)} />
                        <span className="text-muted-foreground">{t('oeeProfiles.pph_unit')}</span>
                    </div>
                    <Note error={wrong('pieces_per_hour')}>{t('oeeProfiles.pieces_per_hour_hint')}</Note>
                </div>
            </TagField>
            <TagField id={`${id}-good`} role="counter" tags={tags} value={f.good_tag_id} onChange={(v) => set('good_tag_id', v)}
                label={t('oeeProfiles.good_tag')} hint={t('oeeProfiles.good_tag_hint')} likely={likely.good} />
        </div>
    );
}

/** Under a small field: what to write, or what is wrong with it. */
const Note = ({ error, children }: { error?: string; children: ReactNode }) => (error
    ? <p role="alert" className="text-xs font-medium text-status-critical">{error}</p>
    : <p className="text-xs text-muted-foreground">{children}</p>);
