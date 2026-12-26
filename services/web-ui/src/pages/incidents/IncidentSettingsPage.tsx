import { useRef, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Plus, ShieldAlert, Trash2 } from '@/components/icons';
import { incidentsApi, type ServiceLevel, type Settings, type Taxonomy } from '@/api/incidents';
import { OrgPicker } from '@/components/assessment/common';
import { RowsEditor } from '@/components/incidents/common';
import { useLang } from '@/components/incidents/shared';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar } from '@/components/settings/SettingsForm';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';

const CHANNELS = ['email', 'push', 'telegram', 'slack', 'teams', 'pagerduty'];

/**
 * Impostazioni › Moduli › Incidenti NIS2: the organization's identity as
 * the notifications carry it, who is warned before a deadline and how,
 * the thresholds that make an incident significant, the incident team, the
 * taxonomy.
 */
export default function IncidentSettingsPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const formRef = useRef<HTMLFormElement>(null);
    const { org } = useAssessmentOrg();
    const me = useQuery({ queryKey: ['nis2', 'me', org], queryFn: () => incidentsApi.me(org as number), enabled: !!org, retry: false });
    const st = useQuery({ queryKey: ['nis2', 'settings', org], queryFn: () => incidentsApi.settings(org as number), enabled: !!org && !!me.data });
    // The form starts from the saved settings and starts again when they change.
    const [edit, setEdit] = useState<{ base?: string; form: Settings | null; hours: string }>({ form: null, hours: '' });
    const base = st.data ? `${st.data.org_id}/${st.data.updated_at}${JSON.stringify(st.data.alert_hours)}` : undefined;
    const fresh = st.data && edit.base !== base;
    const savedHours = (st.data?.alert_hours ?? []).join(', ');
    const form = fresh ? st.data ?? null : edit.form;
    const hours = fresh ? savedHours : edit.hours;
    const setForm = (fn: (f: Settings | null) => Settings | null) => setEdit({ base, form: fn(form), hours });
    const setHours = (h: string) => setEdit({ base, form, hours: h });
    const dirty = !!form && !!st.data && !fresh && (hours !== savedHours || JSON.stringify(form) !== JSON.stringify(st.data));
    const invalidate = () => void qc.invalidateQueries({ queryKey: ['nis2'] });
    const save = useMutation({
        mutationFn: (body: Partial<Settings> & { reset_taxonomy?: boolean }) => incidentsApi.saveSettings(org as number, body),
        onSuccess: () => { toast.success(t('common.saved')); invalidate(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    if (!org) return <EmptyState className="rounded-lg border bg-card" icon={ShieldAlert} title={t('nis2.pick_org')} />;
    if (me.isError) return <EmptyState className="rounded-lg border bg-card" icon={ShieldAlert} title={t('nis2.no_access')} description={t('nis2.no_access_help')} />;
    const manager = !!me.data?.manager;
    const set = <K extends keyof Settings>(k: K, v: Settings[K]) => setForm((f) => (f ? { ...f, [k]: v } : f));
    const toggleChannel = (c: string) => form && set('alert_channels', form.alert_channels.includes(c) ? form.alert_channels.filter((x) => x !== c) : [...form.alert_channels, c]);
    const submit = () => {
        if (!form) return;
        const alertHours = hours.split(',').map((h) => Number(h.trim())).filter((h) => h > 0);
        save.mutate({
            legal_name: form.legal_name, entity_type: form.entity_type, sector: form.sector, subsector: form.subsector, acn_code: form.acn_code,
            vat_number: form.vat_number, contact_name: form.contact_name, contact_email: form.contact_email, contact_phone: form.contact_phone,
            language: form.language, alert_hours: alertHours, alert_channels: form.alert_channels, alert_overdue: form.alert_overdue,
            csirt_name: form.csirt_name, csirt_email: form.csirt_email, csirt_phone: form.csirt_phone, csirt_substitutes: form.csirt_substitutes,
            dpo_contact: form.dpo_contact, service_levels: form.service_levels.filter((l) => l.name.trim() || l.threshold.trim()),
        });
    };
    const input = (k: keyof Settings, label: string, opts: { type?: string; placeholder?: string; className?: string } = {}) => (
        <Field label={label} htmlFor={`set-${k}`} className={opts.className}>
            <Input id={`set-${k}`} type={opts.type} placeholder={opts.placeholder} value={String(form?.[k] ?? '')} onChange={(e) => set(k, e.target.value as never)} />
        </Field>
    );
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('nis2.nav.settings')} secondaryActions={<OrgPicker />} />
            <QueryState isLoading={st.isLoading || me.isLoading} error={st.data ? undefined : st.error} onRetry={() => void st.refetch()} skeleton="form">
                {form && (
                    <>
                        <form ref={formRef} onSubmit={(e) => { e.preventDefault(); submit(); }}>
                            <fieldset disabled={!manager} className="min-w-0 space-y-6">
                                <SettingsCard title={t('nis2.set.identity')} description={t('nis2.set.identity_help')}>
                                    <div className="grid gap-4 sm:grid-cols-2">
                                        {input('legal_name', t('nis2.set.legal_name'), { placeholder: form.org_name })}
                                        <Field label={t('nis2.set.entity_type')} htmlFor="set-entity">
                                            <NativeSelect id="set-entity" className="w-full" value={form.entity_type} onChange={(e) => set('entity_type', e.target.value as Settings['entity_type'])}>
                                                <option value="">{t('nis2.pd.unanswered')}</option>
                                                {['essential', 'important', 'not_in_scope'].map((v) => <option key={v} value={v}>{t(`nis2.set.entity_${v}`)}</option>)}
                                            </NativeSelect>
                                        </Field>
                                        {input('sector', t('nis2.set.sector'), { placeholder: t('nis2.set.sector_placeholder') })}
                                        {input('subsector', t('nis2.set.subsector'))}
                                        {input('acn_code', t('nis2.set.acn_code'))}
                                        {input('vat_number', t('nis2.set.vat'))}
                                        <Field label={t('nis2.set.language')} htmlFor="set-lang">
                                            <NativeSelect id="set-lang" className="w-full" value={form.language} onChange={(e) => set('language', e.target.value as 'it' | 'en')}>
                                                <option value="it">Italiano</option><option value="en">English</option>
                                            </NativeSelect>
                                        </Field>
                                    </div>
                                </SettingsCard>
                                <SettingsCard title={t('nis2.set.people')} description={t('nis2.set.csirt_help')}>
                                    <div className="space-y-5">
                                        <Person title={t('nis2.set.contact_name')}>
                                            {input('contact_name', t('nis2.set.p_name'))}
                                            {input('contact_email', t('nis2.set.p_email'), { type: 'email' })}
                                            {input('contact_phone', t('nis2.set.p_phone'), { type: 'tel' })}
                                        </Person>
                                        <Person title={t('nis2.set.csirt_name')}>
                                            {input('csirt_name', t('nis2.set.p_name'))}
                                            {input('csirt_email', t('nis2.set.p_email'), { type: 'email' })}
                                            {input('csirt_phone', t('nis2.set.p_phone'), { type: 'tel' })}
                                            {input('csirt_substitutes', t('nis2.set.csirt_substitutes'), { placeholder: t('nis2.set.csirt_substitutes_placeholder'), className: 'sm:col-span-3' })}
                                        </Person>
                                        <Person title={t('nis2.set.dpo')}>
                                            {input('dpo_contact', t('nis2.set.dpo_label'), { placeholder: t('nis2.set.dpo_placeholder'), className: 'sm:col-span-3' })}
                                        </Person>
                                    </div>
                                </SettingsCard>
                                <SettingsCard title={t('nis2.set.levels')} description={t('nis2.set.levels_help')}>
                                    <RowsEditor<ServiceLevel> label={t('nis2.set.levels_list')} rows={form.service_levels ?? []} ro={!manager} addLabel={t('nis2.set.level_add')}
                                        blank={{ kind: 'service', name: '', measure: '', threshold: '' }} onChange={(rows) => set('service_levels', rows)}
                                        render={(l, upd) => (<>
                                            <NativeSelect aria-label={t('nis2.set.level_kind')} className="w-44" value={l.kind} onChange={(e) => upd({ ...l, kind: e.target.value as ServiceLevel['kind'] })}>
                                                {(['service', 'access'] as const).map((k) => <option key={k} value={k}>{t(`nis2.set.level_${k}`)}</option>)}
                                            </NativeSelect>
                                            <Input aria-label={t('nis2.set.level_name')} className="min-w-40 flex-1" value={l.name} onChange={(e) => upd({ ...l, name: e.target.value })}
                                                placeholder={t(`nis2.set.level_name_${l.kind}`)} />
                                            <Input aria-label={t('nis2.set.level_measure')} className="min-w-40 flex-1" value={l.measure} onChange={(e) => upd({ ...l, measure: e.target.value })}
                                                placeholder={t(`nis2.set.level_measure_${l.kind}`)} />
                                            <Input aria-label={t('nis2.set.level_threshold')} className="min-w-40 flex-1" value={l.threshold} onChange={(e) => upd({ ...l, threshold: e.target.value })}
                                                placeholder={t(`nis2.set.level_threshold_${l.kind}`)} />
                                        </>)} />
                                </SettingsCard>
                                <SettingsCard title={t('nis2.set.alerts')} description={t('nis2.set.alerts_help')}>
                                    <div className="space-y-5">
                                        <Field label={t('nis2.set.alert_hours')} htmlFor="set-hours" hint={t('nis2.set.alert_hours_hint')}>
                                            <Input id="set-hours" className="w-40" value={hours} onChange={(e) => setHours(e.target.value)} placeholder="6, 1" />
                                        </Field>
                                        <div role="group" aria-label={t('nis2.set.channels')} className="space-y-2">
                                            <p className="text-sm font-medium">{t('nis2.set.channels')}</p>
                                            <div className="flex flex-wrap gap-x-5 gap-y-2">
                                                {CHANNELS.map((c) => (
                                                    <label key={c} className="flex items-center gap-2 text-sm">
                                                        <Checkbox checked={form.alert_channels.includes(c)} onCheckedChange={() => toggleChannel(c)} />{t(`nis2.set.channel_${c}`)}
                                                    </label>
                                                ))}
                                            </div>
                                            <p className="max-w-[80ch] text-xs text-muted-foreground">{t('nis2.set.channels_help')}</p>
                                        </div>
                                        <label className="flex items-center gap-2 text-sm">
                                            <Switch checked={form.alert_overdue} onCheckedChange={(v) => set('alert_overdue', v)} />{t('nis2.set.alert_overdue')}
                                        </label>
                                    </div>
                                </SettingsCard>
                            </fieldset>
                        </form>
                        {manager && (
                            <div className={cn('rounded-lg border bg-card px-4 py-3 sm:px-5', dirty && 'sticky bottom-0 z-10')}>
                                <SaveBar dirty={dirty} saving={save.isPending} onSave={() => formRef.current?.requestSubmit()} onReset={() => setEdit({ form: null, hours: '' })} />
                            </div>
                        )}
                    </>
                )}
            </QueryState>
            {me.data && <TeamCard org={org} manager={manager} onChanged={invalidate} />}
            {st.data && <TaxonomyCard settings={st.data} manager={manager} saving={save.isPending} save={(b) => save.mutateAsync(b)} />}
        </div>
    );
}

function Person({ title, children }: { title: string; children: React.ReactNode }) {
    return (
        <section className="space-y-3 border-t pt-4 first:border-t-0 first:pt-0">
            <h3 className="text-sm font-semibold">{title}</h3>
            <div className="grid gap-4 sm:grid-cols-3">{children}</div>
        </section>
    );
}

/** Who handles the incidents and who is warned: each change is saved at once. */
function TeamCard({ org, manager, onChanged }: { org: number; manager: boolean; onChanged: () => void }) {
    const { t } = useTranslation();
    const [newMember, setNewMember] = useState(0);
    const team = useQuery({ queryKey: ['nis2', 'team', org], queryFn: () => incidentsApi.team(org) });
    const people = useQuery({ queryKey: ['nis2', 'people', org], queryFn: () => incidentsApi.people(org), enabled: manager });
    const setMember = useMutation({
        mutationFn: ({ uid, officer, contact }: { uid: number; officer: boolean; contact: boolean }) => incidentsApi.setTeam(org, uid, { officer, contact }),
        onSuccess: () => { setNewMember(0); onChanged(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const removeMember = useMutation({
        mutationFn: (uid: number) => incidentsApi.removeTeam(org, uid),
        onSuccess: onChanged,
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const rows = team.data ?? [];
    const inTeam = new Set(rows.map((m) => m.user_id));
    return (
        <SettingsCard title={t('nis2.set.team')} description={t('nis2.set.team_help')}>
            <QueryState isLoading={team.isLoading} error={team.data ? undefined : team.error} onRetry={() => void team.refetch()}>
                <div className="space-y-4">
                    {rows.length === 0 ? <p className="text-sm">{t('nis2.set.team_empty')}</p> : (
                        <div className="overflow-hidden rounded-md border">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('nis2.set.member')}</TableHead><TableHead>{t('nis2.set.officer')}</TableHead><TableHead>{t('nis2.set.contact')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow></TableHeader>
                                <TableBody>
                                    {rows.map((m) => {
                                        const name = m.full_name || m.username;
                                        return (
                                            <TableRow key={m.user_id}>
                                                <TableCell><div>
                                                    <span className="font-medium">{name}</span>{m.external && <Badge variant="outline" className="ml-2">{t('nis2.set.external')}</Badge>}
                                                    {m.email && <span className="block text-xs text-muted-foreground">{m.email}</span>}
                                                </div></TableCell>
                                                <TableCell><Switch aria-label={`${t('nis2.set.officer')}, ${name}`} disabled={!manager} checked={m.officer}
                                                    onCheckedChange={(v) => setMember.mutate({ uid: m.user_id, officer: v, contact: m.contact })} /></TableCell>
                                                <TableCell><Switch aria-label={`${t('nis2.set.contact')}, ${name}`} disabled={!manager} checked={m.contact}
                                                    onCheckedChange={(v) => setMember.mutate({ uid: m.user_id, officer: m.officer, contact: v })} /></TableCell>
                                                <TableCell className="text-right">{manager && <IconButton size="sm" icon={Trash2} label={t('nis2.set.team_remove', { name })} onClick={() => removeMember.mutate(m.user_id)} />}</TableCell>
                                            </TableRow>
                                        );
                                    })}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                    {manager && (
                        <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); if (newMember) setMember.mutate({ uid: newMember, officer: true, contact: true }); }}>
                            <NativeSelect aria-label={t('nis2.set.member')} className="w-full sm:w-72" value={newMember} onChange={(e) => setNewMember(Number(e.target.value))}>
                                <option value={0}>{t('nis2.set.pick_member')}</option>
                                {(people.data ?? []).filter((p) => !inTeam.has(p.id)).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                            </NativeSelect>
                            <Button type="submit" variant="outline" disabled={!newMember}><Plus className="size-4" aria-hidden />{t('nis2.set.team_add')}</Button>
                        </form>
                    )}
                    <p className="max-w-[80ch] text-xs text-muted-foreground">{t('nis2.set.team_assessor')}</p>
                </div>
            </QueryState>
        </SettingsCard>
    );
}

/** The categories an incident is classified with: ENISA's, or the organization's own. */
function TaxonomyCard({ settings, manager, saving, save }: {
    settings: Settings; manager: boolean; saving: boolean; save: (b: Partial<Settings> & { reset_taxonomy?: boolean }) => Promise<unknown>;
}) {
    const { t } = useTranslation();
    const lang = useLang();
    const [editing, setEditing] = useState(false);
    const [text, setText] = useState('');
    const tax = settings.taxonomy;
    // A refused save keeps the window and what was written in it.
    const done = (p: Promise<unknown>) => void p.then(() => { setText(''); setEditing(false); }).catch(() => undefined);
    const submit = () => {
        let next: Taxonomy;
        try {
            next = JSON.parse(text) as Taxonomy;
        } catch {
            toast.error(t('nis2.set.taxonomy_json'));
            return;
        }
        done(save({ taxonomy: next }));
    };
    return (
        <SettingsCard title={<>{t('nis2.set.taxonomy')}{settings.taxonomy_custom && <Badge variant="outline" className="ml-2 align-middle">{t('nis2.set.custom')}</Badge>}</>}
            description={tax.name[lang]}
            actions={manager && <Button variant="outline" size="sm" onClick={() => setEditing(true)}>{t('nis2.set.taxonomy_edit')}</Button>}>
            <div className="space-y-4">
                <ul className="grid gap-x-8 text-sm sm:grid-cols-2 lg:grid-cols-3">
                    {tax.categories.map((c) => (
                        <li key={c.key} className="flex items-baseline justify-between gap-3 border-b py-1.5">
                            <span>{c.name[lang]}</span><span className="shrink-0 whitespace-nowrap text-muted-foreground">{t('nis2.set.types', { count: c.types.length })}</span>
                        </li>
                    ))}
                </ul>
                <p className="max-w-[80ch] text-xs text-muted-foreground">
                    {tax.source}{tax.source_url && <>. <a className="underline underline-offset-2" href={tax.source_url} target="_blank" rel="noreferrer">{t('nis2.set.taxonomy_source')}</a></>}
                </p>
            </div>
            {editing && (
                <Dialog open onOpenChange={setEditing}>
                    <DialogContent className="max-w-2xl">
                        <DialogHeader>
                            <DialogTitle>{t('nis2.set.taxonomy_edit')}</DialogTitle>
                            <DialogDescription>{t('nis2.set.taxonomy_edit_help')}</DialogDescription>
                        </DialogHeader>
                        <Field label={t('nis2.set.taxonomy_text')} htmlFor="tax-json"
                            action={<Button size="sm" variant="ghost" className="-my-1.5" onClick={() => setText(JSON.stringify(tax, null, 2))}>{t('nis2.set.taxonomy_load')}</Button>}>
                            <Textarea id="tax-json" rows={14} className="font-mono text-xs" value={text} onChange={(e) => setText(e.target.value)} placeholder={`${JSON.stringify(tax, null, 1).slice(0, 400)}…`} />
                        </Field>
                        <DialogFooter>
                            {settings.taxonomy_custom && <Button variant="outline" className="sm:mr-auto" disabled={saving} onClick={() => done(save({ reset_taxonomy: true }))}>{t('nis2.set.taxonomy_reset')}</Button>}
                            <Button variant="outline" onClick={() => setEditing(false)}>{t('common.cancel')}</Button>
                            <Button disabled={!text.trim() || saving} onClick={submit}>{t('nis2.set.taxonomy_save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </SettingsCard>
    );
}
