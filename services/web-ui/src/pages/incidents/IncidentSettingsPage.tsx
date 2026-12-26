import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Plus, ShieldAlert, Trash2 } from 'lucide-react';
import { incidentsApi, type ServiceLevel, type Settings, type Taxonomy } from '@/api/incidents';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { OrgPicker } from '@/components/assessment/common';
import { RowsEditor } from '@/components/incidents/common';
import { useAssessmentOrg } from '@/hooks/useAssessmentOrg';
import { showApiError } from '@/lib/api-error-handler';

const SELECT = 'h-9 w-full rounded-md border border-input bg-background px-2 text-sm';

/**
 * Impostazioni › Moduli › Incidenti NIS2: the organization's identity as
 * the notifications carry it, who is warned before a deadline and how,
 * the thresholds that make an incident significant, the incident team, the
 * taxonomy.
 */
export default function IncidentSettingsPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const { org } = useAssessmentOrg();
    const me = useQuery({ queryKey: ['nis2', 'me', org], queryFn: () => incidentsApi.me(org as number), enabled: !!org, retry: false });
    const st = useQuery({ queryKey: ['nis2', 'settings', org], queryFn: () => incidentsApi.settings(org as number), enabled: !!org && !!me.data });
    const team = useQuery({ queryKey: ['nis2', 'team', org], queryFn: () => incidentsApi.team(org as number), enabled: !!org && !!me.data });
    const people = useQuery({ queryKey: ['nis2', 'people', org], queryFn: () => incidentsApi.people(org as number), enabled: !!org && !!me.data?.manager });
    // The form starts from the saved settings and starts again when they change.
    const [edit, setEdit] = useState<{ base?: string; form: Settings | null; hours: string }>({ form: null, hours: '' });
    const fresh = st.data && edit.base !== st.data.updated_at + JSON.stringify(st.data.alert_hours);
    const form = fresh ? st.data ?? null : edit.form;
    const hours = fresh ? (st.data?.alert_hours ?? []).join(', ') : edit.hours;
    const base = st.data ? st.data.updated_at + JSON.stringify(st.data.alert_hours) : undefined;
    const setForm = (fn: (f: Settings | null) => Settings | null) => setEdit({ base, form: fn(form), hours });
    const setHours = (h: string) => setEdit({ base, form, hours: h });
    const [taxText, setTaxText] = useState('');
    const [newMember, setNewMember] = useState(0);
    const invalidate = () => void qc.invalidateQueries({ queryKey: ['nis2'] });
    const save = useMutation({
        mutationFn: (body: Partial<Settings> & { reset_taxonomy?: boolean }) => incidentsApi.saveSettings(org as number, body),
        onSuccess: () => { toast.success(t('common.saved')); setTaxText(''); invalidate(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const setMember = useMutation({
        mutationFn: ({ uid, officer, contact }: { uid: number; officer: boolean; contact: boolean }) => incidentsApi.setTeam(org as number, uid, { officer, contact }),
        onSuccess: () => { setNewMember(0); invalidate(); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const removeMember = useMutation({
        mutationFn: (uid: number) => incidentsApi.removeTeam(org as number, uid),
        onSuccess: invalidate,
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('nis2.pick_org')}</p>;
    if (me.isError) return <EmptyState icon={ShieldAlert} title={t('nis2.no_access')} description={t('nis2.no_access_help')} />;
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
    const saveTaxonomy = () => {
        let tax: Taxonomy;
        try {
            tax = JSON.parse(taxText) as Taxonomy;
        } catch {
            toast.error(t('nis2.set.taxonomy_json'));
            return;
        }
        save.mutate({ taxonomy: tax });
    };
    const inTeam = new Set((team.data ?? []).map((m) => m.user_id));
    const input = (k: keyof Settings, label: string, opts: { type?: string; placeholder?: string } = {}) => (
        <div className="space-y-1">
            <Label htmlFor={`set-${k}`}>{label}</Label>
            <Input id={`set-${k}`} type={opts.type} placeholder={opts.placeholder} value={String(form?.[k] ?? '')} onChange={(e) => set(k, e.target.value as never)} />
        </div>
    );
    return (
        <div className="space-y-6">
            <PageHeader title={t('nis2.set.title')} icon={ShieldAlert} description={t('nis2.set.help')} secondaryActions={<OrgPicker />} />
            <QueryState isLoading={st.isLoading || me.isLoading} error={st.error} skeleton="form">
                {form && (
                    <form className="space-y-6" onSubmit={(e) => { e.preventDefault(); submit(); }}>
                        <fieldset disabled={!manager} className="grid gap-4 rounded-md border p-4 md:grid-cols-2">
                            <legend className="px-1 text-sm font-semibold">{t('nis2.set.identity')}</legend>
                            <p className="text-sm text-muted-foreground md:col-span-2">{t('nis2.set.identity_help')}</p>
                            {input('legal_name', t('nis2.set.legal_name'), { placeholder: form.org_name })}
                            <div className="space-y-1">
                                <Label htmlFor="set-entity">{t('nis2.set.entity_type')}</Label>
                                <select id="set-entity" className={SELECT} value={form.entity_type} onChange={(e) => set('entity_type', e.target.value as Settings['entity_type'])}>
                                    <option value="">—</option>
                                    {['essential', 'important', 'not_in_scope'].map((v) => <option key={v} value={v}>{t(`nis2.set.entity_${v}`)}</option>)}
                                </select>
                            </div>
                            {input('sector', t('nis2.set.sector'), { placeholder: t('nis2.set.sector_placeholder') })}
                            {input('subsector', t('nis2.set.subsector'))}
                            {input('acn_code', t('nis2.set.acn_code'))}
                            {input('vat_number', t('nis2.set.vat'))}
                            {input('contact_name', t('nis2.set.contact_name'))}
                            {input('contact_email', t('nis2.set.contact_email'), { type: 'email' })}
                            {input('contact_phone', t('nis2.set.contact_phone'), { type: 'tel' })}
                            <div className="space-y-1">
                                <Label htmlFor="set-lang">{t('nis2.set.language')}</Label>
                                <select id="set-lang" className={SELECT} value={form.language} onChange={(e) => set('language', e.target.value as 'it' | 'en')}>
                                    <option value="it">Italiano</option><option value="en">English</option>
                                </select>
                            </div>
                        </fieldset>
                        <fieldset disabled={!manager} className="grid gap-4 rounded-md border p-4 md:grid-cols-2">
                            <legend className="px-1 text-sm font-semibold">{t('nis2.set.csirt')}</legend>
                            <p className="text-sm text-muted-foreground md:col-span-2">{t('nis2.set.csirt_help')}</p>
                            {input('csirt_name', t('nis2.set.csirt_name'))}
                            {input('csirt_email', t('nis2.set.csirt_email'), { type: 'email' })}
                            {input('csirt_phone', t('nis2.set.csirt_phone'), { type: 'tel' })}
                            {input('csirt_substitutes', t('nis2.set.csirt_substitutes'), { placeholder: t('nis2.set.csirt_substitutes_placeholder') })}
                            {input('dpo_contact', t('nis2.set.dpo'), { placeholder: t('nis2.set.dpo_placeholder') })}
                        </fieldset>
                        <fieldset disabled={!manager} className="space-y-3 rounded-md border p-4">
                            <legend className="px-1 text-sm font-semibold">{t('nis2.set.levels')}</legend>
                            <p className="text-sm text-muted-foreground">{t('nis2.set.levels_help')}</p>
                            <RowsEditor<ServiceLevel> label={t('nis2.set.levels_list')} rows={form.service_levels ?? []} ro={!manager}
                                blank={{ kind: 'service', name: '', measure: '', threshold: '' }} onChange={(rows) => set('service_levels', rows)}
                                render={(l, upd) => (<>
                                    <select aria-label={t('nis2.set.level_kind')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={l.kind}
                                        onChange={(e) => upd({ ...l, kind: e.target.value as ServiceLevel['kind'] })}>
                                        {(['service', 'access'] as const).map((k) => <option key={k} value={k}>{t(`nis2.set.level_${k}`)}</option>)}
                                    </select>
                                    <Input aria-label={t('nis2.set.level_name')} className="min-w-48 flex-1" value={l.name} onChange={(e) => upd({ ...l, name: e.target.value })}
                                        placeholder={t(`nis2.set.level_name_${l.kind}`)} />
                                    <Input aria-label={t('nis2.set.level_measure')} className="min-w-40 flex-1" value={l.measure} onChange={(e) => upd({ ...l, measure: e.target.value })}
                                        placeholder={t(`nis2.set.level_measure_${l.kind}`)} />
                                    <Input aria-label={t('nis2.set.level_threshold')} className="min-w-40 flex-1" value={l.threshold} onChange={(e) => upd({ ...l, threshold: e.target.value })}
                                        placeholder={t(`nis2.set.level_threshold_${l.kind}`)} />
                                </>)} />
                        </fieldset>
                        <fieldset disabled={!manager} className="space-y-3 rounded-md border p-4">
                            <legend className="px-1 text-sm font-semibold">{t('nis2.set.alerts')}</legend>
                            <p className="text-sm text-muted-foreground">{t('nis2.set.alerts_help')}</p>
                            <div className="max-w-xs space-y-1">
                                <Label htmlFor="set-hours">{t('nis2.set.alert_hours')}</Label>
                                <Input id="set-hours" value={hours} onChange={(e) => setHours(e.target.value)} placeholder="6, 1" />
                            </div>
                            <div className="flex flex-wrap gap-3" role="group" aria-label={t('nis2.set.channels')}>
                                {['email', 'push', 'telegram', 'slack', 'teams', 'pagerduty'].map((c) => (
                                    <label key={c} className="flex items-center gap-2 text-sm">
                                        <input type="checkbox" checked={form.alert_channels.includes(c)} onChange={() => toggleChannel(c)} />{t(`nis2.set.channel_${c}`)}
                                    </label>
                                ))}
                            </div>
                            <label className="flex items-center gap-2 text-sm">
                                <input type="checkbox" checked={form.alert_overdue} onChange={(e) => set('alert_overdue', e.target.checked)} />{t('nis2.set.alert_overdue')}
                            </label>
                            <p className="text-xs text-muted-foreground">{t('nis2.set.channels_help')}</p>
                        </fieldset>
                        {manager && <div className="flex justify-end"><Button type="submit" disabled={save.isPending}>{t('common.save')}</Button></div>}
                    </form>
                )}
            </QueryState>
            <section className="space-y-3 rounded-md border p-4" aria-labelledby="nis2-team">
                <h2 id="nis2-team" className="text-sm font-semibold">{t('nis2.set.team')}</h2>
                <p className="text-sm text-muted-foreground">{t('nis2.set.team_help')}</p>
                <div className="overflow-x-auto">
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2.set.member')}</TableHead><TableHead>{t('nis2.set.officer')}</TableHead><TableHead>{t('nis2.set.contact')}</TableHead><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {(team.data ?? []).map((m) => (
                                <TableRow key={m.user_id}>
                                    <TableCell className="text-sm">{m.full_name || m.username} <span className="text-xs text-muted-foreground">{m.email}</span>
                                        {m.external && <StatusBadge tone="info" className="ml-2" dot={false}>{t('nis2.set.external')}</StatusBadge>}
                                    </TableCell>
                                    <TableCell><input type="checkbox" aria-label={t('nis2.set.officer')} disabled={!manager} checked={m.officer}
                                        onChange={(e) => setMember.mutate({ uid: m.user_id, officer: e.target.checked, contact: m.contact })} /></TableCell>
                                    <TableCell><input type="checkbox" aria-label={t('nis2.set.contact')} disabled={!manager} checked={m.contact}
                                        onChange={(e) => setMember.mutate({ uid: m.user_id, officer: m.officer, contact: e.target.checked })} /></TableCell>
                                    <TableCell className="text-right">{manager && (
                                        <Button variant="ghost" size="sm" aria-label={t('common.delete')} onClick={() => removeMember.mutate(m.user_id)}><Trash2 className="size-4" aria-hidden /></Button>
                                    )}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
                {(team.data ?? []).length === 0 && <p className="text-sm text-status-warning">{t('nis2.set.team_empty')}</p>}
                {manager && (
                    <form className="flex flex-wrap gap-2" onSubmit={(e) => { e.preventDefault(); if (newMember) setMember.mutate({ uid: newMember, officer: true, contact: true }); }}>
                        <select aria-label={t('nis2.set.member')} className="h-9 min-w-64 rounded-md border border-input bg-background px-2 text-sm" value={newMember}
                            onChange={(e) => setNewMember(Number(e.target.value))}>
                            <option value={0}>{t('nis2.set.pick_member')}</option>
                            {(people.data ?? []).filter((p) => !inTeam.has(p.id)).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                        </select>
                        <Button type="submit" disabled={!newMember}><Plus className="mr-1 size-4" aria-hidden />{t('common.add')}</Button>
                    </form>
                )}
                <p className="text-xs text-muted-foreground">{t('nis2.set.team_assessor')}</p>
            </section>
            {st.data && (
                <section className="space-y-3 rounded-md border p-4" aria-labelledby="nis2-tax">
                    <h2 id="nis2-tax" className="text-sm font-semibold">{t('nis2.set.taxonomy')}: {st.data.taxonomy.name[lang]}
                        {st.data.taxonomy_custom && <StatusBadge tone="info" className="ml-2" dot={false}>{t('nis2.set.custom')}</StatusBadge>}
                    </h2>
                    <p className="text-sm text-muted-foreground">{st.data.taxonomy.note[lang]}</p>
                    <p className="text-xs text-muted-foreground">{st.data.taxonomy.source}{st.data.taxonomy.source_url && <> — <a className="underline" href={st.data.taxonomy.source_url} target="_blank" rel="noreferrer">{st.data.taxonomy.source_url}</a></>}</p>
                    <ul className="grid gap-1 text-sm sm:grid-cols-2 lg:grid-cols-3">
                        {st.data.taxonomy.categories.map((c) => <li key={c.key}><strong>{c.name[lang]}</strong> <span className="text-xs text-muted-foreground">({c.types.length})</span></li>)}
                    </ul>
                    {manager && (
                        <details className="text-sm">
                            <summary className="cursor-pointer">{t('nis2.set.taxonomy_edit')}</summary>
                            <p className="my-2 text-xs text-muted-foreground">{t('nis2.set.taxonomy_edit_help')}</p>
                            <Textarea rows={8} className="font-mono text-xs" value={taxText} aria-label={t('nis2.set.taxonomy')}
                                onChange={(e) => setTaxText(e.target.value)} placeholder={JSON.stringify(st.data.taxonomy, null, 1).slice(0, 400) + '…'} />
                            <div className="mt-2 flex gap-2">
                                <Button size="sm" variant="outline" onClick={() => setTaxText(JSON.stringify(st.data.taxonomy, null, 2))}>{t('nis2.set.taxonomy_load')}</Button>
                                <Button size="sm" disabled={!taxText.trim() || save.isPending} onClick={saveTaxonomy}>{t('common.save')}</Button>
                                {st.data.taxonomy_custom && <Button size="sm" variant="ghost" onClick={() => save.mutate({ reset_taxonomy: true })}>{t('nis2.set.taxonomy_reset')}</Button>}
                            </div>
                        </details>
                    )}
                </section>
            )}
        </div>
    );
}
