import { useMemo, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { incidentsApi, type Asset, type IOC, type Impact, type Incident, type IncidentInput, type Meta, type Severity } from '@/api/incidents';
import { FormPart, InfoField, RowsEditor } from '@/components/incidents/common';
import { SEVERITIES, useLang } from '@/components/incidents/shared';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Textarea } from '@/components/ui/textarea';
import { fromLocalInput, toLocalInput } from '@/lib/incidents';
import { cn } from '@/lib/utils';

const WIDE = 'sm:col-span-2';

const WithUnit = ({ unit, children }: { unit: string; children: ReactNode }) => (
    <div className="flex items-center gap-2">{children}<span className="text-sm text-muted-foreground">{unit}</span></div>
);

/** The record of the incident: what the reports are filled from. */
export function DetailsForm({ org, x, meta, manager, onSave, saving }: {
    org: number; x: Incident; meta: Meta; manager: boolean; onSave: (b: IncidentInput) => void; saving: boolean;
}) {
    const { t } = useTranslation();
    const lang = useLang();
    const people = useQuery({ queryKey: ['nis2', 'people', org], queryFn: () => incidentsApi.people(org), enabled: manager });
    const init = useMemo(() => ({
        title: x.title, description: x.description, severity: x.severity, category: x.category, subcategory: x.subcategory, root_cause: x.root_cause,
        occurred: toLocalInput(x.occurred_at), detected: toLocalInput(x.detected_at), aware: toLocalInput(x.aware_at), resolved: toLocalInput(x.resolved_at),
        handler: x.handler_user_id ?? 0, services: x.affected.services ?? '', affectedDesc: x.affected.description ?? '', impact: { ...x.impact } as Impact,
        assets: x.assets.map((a) => ({ ...a })) as Asset[], iocs: x.iocs.map((i) => ({ ...i })) as IOC[], states: (x.impact.cross_border_states ?? []).join(', '),
        breachAware: toLocalInput(x.impact.personal_data_aware_at),
    }), [x]);
    const [f, setF] = useState(init);
    const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((s) => ({ ...s, [k]: v }));
    const setImpact = <K extends keyof Impact>(k: K, v: Impact[K]) => setF((s) => ({ ...s, impact: { ...s.impact, [k]: v } }));
    const cat = meta.taxonomy.categories.find((c) => c.key === f.category);
    const ro = !manager;
    const dirty = JSON.stringify(f) !== JSON.stringify(init);
    // The clock of a report already sent does not move.
    const clockLocked = (x.reports ?? []).length > 0;
    const breachNotified = (x.reports ?? []).some((r) => r.stage === 'gdpr');
    const breach = f.impact.personal_data ?? '';
    const sameTime = (k: 'detected' | 'aware' | 'breachAware') => f[k] === init[k];
    const num = (v: string) => (v === '' ? undefined : Number(v));
    const save = () => {
        const impact: Impact = { ...f.impact, cross_border_states: f.states.split(',').map((s) => s.trim()).filter(Boolean),
            personal_data_aware_at: sameTime('breachAware') ? x.impact.personal_data_aware_at : fromLocalInput(f.breachAware) };
        const body: IncidentInput = {
            title: f.title, description: f.description, severity: f.severity, category: f.category, subcategory: f.subcategory, root_cause: f.root_cause,
            affected: { services: f.services, description: f.affectedDesc }, impact,
            assets: f.assets.filter((a) => a.label.trim()), iocs: f.iocs.filter((i) => i.value.trim()), handler_user_id: f.handler,
        };
        // The fields hold minutes: a time nobody touched keeps its seconds, and
        // two that show the same minute are the same time.
        const together = f.aware === f.detected;
        if (!sameTime('detected')) body.detected_at = together && sameTime('aware') ? x.aware_at : fromLocalInput(f.detected);
        if (!sameTime('aware') && !clockLocked) body.aware_at = together && sameTime('detected') ? x.detected_at : fromLocalInput(f.aware);
        if (f.occurred) body.occurred_at = fromLocalInput(f.occurred);
        if (f.resolved) body.resolved_at = fromLocalInput(f.resolved);
        onSave(body);
    };
    return (
        <form className="rounded-lg border bg-card" onSubmit={(e) => { e.preventDefault(); save(); }}>
            <fieldset disabled={ro} className="min-w-0 divide-y">
                <FormPart title={t('nis2.incident')}>
                    <Field label={t('nis2.f.title')} htmlFor="d-title" className={WIDE}><Input id="d-title" required value={f.title} onChange={(e) => set('title', e.target.value)} /></Field>
                    <Field label={t('nis2.f.description')} htmlFor="d-desc" className={WIDE}>
                        <Textarea id="d-desc" rows={4} value={f.description} onChange={(e) => set('description', e.target.value)} />
                    </Field>
                    <Field label={t('nis2.severity_label')} htmlFor="d-sev">
                        <NativeSelect id="d-sev" className="w-full" value={f.severity} onChange={(e) => set('severity', e.target.value as Severity)}>
                            {SEVERITIES.map((s) => <option key={s} value={s}>{t(`nis2.severity.${s}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.f.handler')} htmlFor="d-handler">
                        <NativeSelect id="d-handler" className="w-full" value={f.handler} onChange={(e) => set('handler', Number(e.target.value))}>
                            <option value={0}>{t('nis2.act.nobody')}</option>
                            {(people.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                            {!people.data && x.handler_user_id && <option value={x.handler_user_id}>{x.handler}</option>}
                        </NativeSelect>
                    </Field>
                </FormPart>
                <FormPart title={t('nis2.f.times')}>
                    <Field label={t('nis2.occurred_at')} htmlFor="d-occ"><Input id="d-occ" type="datetime-local" value={f.occurred} onChange={(e) => set('occurred', e.target.value)} /></Field>
                    <Field label={t('nis2.detected_at')} htmlFor="d-det"><Input id="d-det" type="datetime-local" value={f.detected} onChange={(e) => set('detected', e.target.value)} /></Field>
                    <InfoField id="d-aware" label={t('nis2.aware_at')} help={t('nis2.aware_help')}>
                        <Input id="d-aware" type="datetime-local" value={f.aware} onChange={(e) => set('aware', e.target.value)} disabled={ro || clockLocked} />
                    </InfoField>
                    <InfoField id="d-res" label={t('nis2.resolved_at')} help={t('nis2.resolved_help')}>
                        <Input id="d-res" type="datetime-local" value={f.resolved} onChange={(e) => set('resolved', e.target.value)} />
                    </InfoField>
                </FormPart>
                <FormPart title={t('nis2.f.classification')}>
                    <InfoField id="d-cat" label={t('nis2.f.category')} help={meta.taxonomy.note[lang]}>
                        <NativeSelect id="d-cat" className="w-full" value={f.category} onChange={(e) => setF((s) => ({ ...s, category: e.target.value, subcategory: '' }))}>
                            <option value="">{t('nis2.f.category_unknown')}</option>
                            {meta.taxonomy.categories.map((c) => <option key={c.key} value={c.key}>{c.name[lang]}</option>)}
                        </NativeSelect>
                    </InfoField>
                    <Field label={t('nis2.f.subcategory')} htmlFor="d-sub">
                        <NativeSelect id="d-sub" className="w-full" value={f.subcategory} onChange={(e) => set('subcategory', e.target.value)} disabled={ro || !cat}>
                            <option value="">–</option>
                            {(cat?.types ?? []).map((ty) => <option key={ty.key} value={ty.key}>{ty.name[lang]}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.f.root_cause')} htmlFor="d-root">
                        <NativeSelect id="d-root" className="w-full" value={f.root_cause} onChange={(e) => set('root_cause', e.target.value)}>
                            <option value="">{t('nis2.f.root_unknown')}</option>
                            {meta.taxonomy.root_causes.map((r) => <option key={r.key} value={r.key}>{r.name[lang]}</option>)}
                        </NativeSelect>
                    </Field>
                    <InfoField id="d-acn" label={t('nis2.f.acn_class')} help={t('nis2.f.acn_class_help')}>
                        <Input id="d-acn" value={f.impact.acn_class ?? ''} onChange={(e) => setImpact('acn_class', e.target.value)} />
                    </InfoField>
                </FormPart>
                <FormPart title={t('nis2.impact')}>
                    <Field label={t('nis2.i.services')} htmlFor="i-svc" className={WIDE}>
                        <Input id="i-svc" value={f.impact.services_disrupted ?? ''} onChange={(e) => setImpact('services_disrupted', e.target.value)} />
                    </Field>
                    <Field label={t('nis2.i.malicious')} htmlFor="i-mal">
                        <NativeSelect id="i-mal" className="w-full" value={f.impact.malicious ?? ''} onChange={(e) => setImpact('malicious', e.target.value as Impact['malicious'])}>
                            <option value="">{t('nis2.pd.unanswered')}</option>
                            {(['yes', 'no', 'unknown'] as const).map((v) => <option key={v} value={v}>{t(`nis2.answer.${v}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.i.cross_border')} htmlFor="i-cb">
                        <NativeSelect id="i-cb" className="w-full" value={f.impact.cross_border === undefined ? '' : String(f.impact.cross_border)}
                            onChange={(e) => setImpact('cross_border', e.target.value === '' ? undefined : e.target.value === 'true')}>
                            <option value="">{t('nis2.pd.unanswered')}</option>
                            <option value="false">{t('common.no')}</option>
                            <option value="true">{t('common.yes')}</option>
                        </NativeSelect>
                    </Field>
                    {f.impact.cross_border && (
                        <Field label={t('nis2.i.states')} htmlFor="i-states" className={WIDE}><Input id="i-states" value={f.states} onChange={(e) => set('states', e.target.value)} placeholder="DE, FR" /></Field>
                    )}
                    <Field label={t('nis2.i.geo')} htmlFor="i-geo">
                        <NativeSelect id="i-geo" className="w-full" value={f.impact.geographic_spread ?? ''} onChange={(e) => setImpact('geographic_spread', e.target.value as Impact['geographic_spread'])}>
                            <option value="">–</option>
                            {['local', 'regional', 'national', 'cross_border'].map((g) => <option key={g} value={g}>{t(`nis2.i.geo_${g}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.i.safety')} htmlFor="i-safety">
                        <NativeSelect id="i-safety" className="w-full" value={f.impact.safety ?? ''} onChange={(e) => setImpact('safety', e.target.value as Impact['safety'])}>
                            <option value="">–</option>
                            {['none', 'potential', 'actual'].map((v) => <option key={v} value={v}>{t(`nis2.i.safety_${v}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <div className={cn('grid gap-4 sm:grid-cols-3', WIDE)}>
                        <Field label={t('nis2.i.users')} htmlFor="i-users"><Input id="i-users" type="number" min={0} value={f.impact.users_affected ?? ''} onChange={(e) => setImpact('users_affected', num(e.target.value))} /></Field>
                        <Field label={t('nis2.i.duration')} htmlFor="i-dur">
                            <WithUnit unit="min"><Input id="i-dur" type="number" min={0} value={f.impact.duration_minutes ?? ''} onChange={(e) => setImpact('duration_minutes', num(e.target.value))} /></WithUnit>
                        </Field>
                        <Field label={t('nis2.i.financial')} htmlFor="i-fin">
                            <WithUnit unit="€"><Input id="i-fin" type="number" min={0} value={f.impact.financial_eur ?? ''} onChange={(e) => setImpact('financial_eur', num(e.target.value))} /></WithUnit>
                        </Field>
                    </div>
                    <Field label={t('nis2.i.notes')} htmlFor="i-notes" className={WIDE}>
                        <Textarea id="i-notes" rows={2} value={f.impact.notes ?? ''} onChange={(e) => setImpact('notes', e.target.value)} />
                    </Field>
                </FormPart>
                <FormPart title={t('nis2.pd.title')}>
                    <InfoField id="p-pd" label={t('nis2.pd.question')} help={t('nis2.pd.help')}>
                        <NativeSelect id="p-pd" className="w-full" value={breach} disabled={ro || breachNotified} onChange={(e) => setImpact('personal_data', e.target.value as Impact['personal_data'])}>
                            <option value="">{t('nis2.pd.unanswered')}</option>
                            {(['yes', 'no_risk', 'no', 'unknown'] as const).map((v) => <option key={v} value={v}>{t(`nis2.pd.${v}`)}</option>)}
                        </NativeSelect>
                    </InfoField>
                    {(breach === 'yes' || breach === 'unknown') ? (
                        <InfoField id="p-aware" label={t('nis2.pd.aware_at')} help={t('nis2.pd.aware_help')}>
                            <Input id="p-aware" type="datetime-local" value={f.breachAware} onChange={(e) => set('breachAware', e.target.value)} disabled={ro || breachNotified} />
                        </InfoField>
                    ) : <div className="hidden sm:block" />}
                    {(breach === 'yes' || breach === 'no_risk') && (
                        <Field label={t(breach === 'no_risk' ? 'nis2.pd.why_no_risk' : 'nis2.pd.note')} htmlFor="p-note" className={WIDE}>
                            <Textarea id="p-note" rows={2} required={breach === 'no_risk'} value={f.impact.personal_data_note ?? ''} onChange={(e) => setImpact('personal_data_note', e.target.value)} />
                        </Field>
                    )}
                    {breach === 'yes' && (<>
                        <Field label={t('nis2.pd.consequences')} htmlFor="p-cons">
                            <Textarea id="p-cons" rows={2} value={f.impact.personal_data_consequences ?? ''} onChange={(e) => setImpact('personal_data_consequences', e.target.value)} />
                        </Field>
                        <InfoField id="p-delay" label={t('nis2.pd.delay')} help={t('nis2.pd.delay_help')}>
                            <Textarea id="p-delay" rows={2} value={f.impact.personal_data_delay ?? ''} onChange={(e) => setImpact('personal_data_delay', e.target.value)} />
                        </InfoField>
                    </>)}
                    <InfoField id="r-notice" label={t('nis2.rcp.question')} help={t('nis2.rcp.help')}>
                        <NativeSelect id="r-notice" className="w-full" value={f.impact.recipients_notice ?? ''} onChange={(e) => setImpact('recipients_notice', e.target.value as Impact['recipients_notice'])}>
                            <option value="">{t('nis2.pd.unanswered')}</option>
                            {(['yes', 'no', 'unknown'] as const).map((v) => <option key={v} value={v}>{t(`nis2.answer.${v}`)}</option>)}
                        </NativeSelect>
                    </InfoField>
                    {f.impact.recipients_notice === 'yes' && (<>
                        <Field label={t('nis2.rcp.who')} htmlFor="r-who"><Input id="r-who" value={f.impact.recipients_who ?? ''} onChange={(e) => setImpact('recipients_who', e.target.value)} /></Field>
                        <Field label={t('nis2.rcp.advice')} htmlFor="r-advice" className={WIDE}>
                            <Textarea id="r-advice" rows={2} value={f.impact.recipients_advice ?? ''} onChange={(e) => setImpact('recipients_advice', e.target.value)} />
                        </Field>
                    </>)}
                </FormPart>
                <FormPart title={t('nis2.affected')}>
                    <Field label={t('nis2.a.services')} htmlFor="a-svc" className={WIDE}><Input id="a-svc" value={f.services} onChange={(e) => set('services', e.target.value)} /></Field>
                    <Field label={t('nis2.a.description')} htmlFor="a-desc" className={WIDE}><Textarea id="a-desc" rows={2} value={f.affectedDesc} onChange={(e) => set('affectedDesc', e.target.value)} /></Field>
                    <RowsEditor label={t('nis2.a.assets')} help={t('nis2.a.assets_help')} rows={f.assets} ro={ro} className={WIDE} addLabel={t('nis2.a.add')}
                        onChange={(rows) => set('assets', rows)} blank={{ kind: 'asset', label: '' }}
                        render={(a, upd) => (<>
                            <NativeSelect aria-label={t('nis2.a.kind')} className="w-32" value={a.kind} onChange={(e) => upd({ ...a, kind: e.target.value as Asset['kind'] })}>
                                {['asset', 'system', 'service', 'site'].map((k) => <option key={k} value={k}>{t(`nis2.a.kind_${k}`)}</option>)}
                            </NativeSelect>
                            <Input aria-label={t('nis2.a.label')} value={a.label} onChange={(e) => upd({ ...a, label: e.target.value })} placeholder={t('nis2.a.label')} className="min-w-40 flex-1" />
                        </>)} />
                    <RowsEditor label={t('nis2.iocs')} help={t('nis2.iocs_help')} rows={f.iocs} ro={ro} className={WIDE} addLabel={t('nis2.ioc_add')}
                        onChange={(rows) => set('iocs', rows)} blank={{ type: 'ip', value: '' }}
                        render={(i, upd) => (<>
                            <NativeSelect aria-label={t('nis2.ioc_type')} className="w-32" value={i.type} onChange={(e) => upd({ ...i, type: e.target.value })}>
                                {meta.ioc_types.map((k) => <option key={k} value={k}>{t(`nis2.ioc_types.${k}`, { defaultValue: k })}</option>)}
                            </NativeSelect>
                            <Input aria-label={t('nis2.ioc_value')} value={i.value} onChange={(e) => upd({ ...i, value: e.target.value })} placeholder={t('nis2.ioc_value')} className="min-w-40 flex-1 font-mono" />
                            <Input aria-label={t('nis2.note')} value={i.note ?? ''} onChange={(e) => upd({ ...i, note: e.target.value })} className="min-w-40 flex-1" placeholder={t('nis2.note')} />
                        </>)} />
                </FormPart>
            </fieldset>
            {manager && (
                <div className={cn('flex flex-wrap items-center justify-end gap-3 rounded-b-lg border-t bg-card px-4 py-3 sm:px-5', dirty && 'sticky bottom-0 z-10')}>
                    {dirty && <p className="mr-auto text-sm text-muted-foreground">{t('shell.form.unsaved')}</p>}
                    {dirty && <Button type="button" variant="outline" onClick={() => setF(init)} disabled={saving}>{t('shell.form.discard')}</Button>}
                    <Button type="submit" disabled={saving}>{t('common.save')}</Button>
                </div>
            )}
        </form>
    );
}
