import { useMemo, useState, type ReactNode } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Trash2, X } from '@/components/icons';
import { riskApi, type CmKind, type CmOption, type Countermeasure, type Risk, type RiskInput, type Scales, type Text, type Threat } from '@/api/otIdsRisk';
import { otApi } from '@/api/otAssets';
import { RiskScore } from '@/components/ot/risk/RiskMatrix';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtDay } from '@/lib/mesFormat';
import { preview } from '@/lib/otIdsRisk';

const LINKED: CmKind[] = ['assessment', 'vulnerability', 'ids'];

function Part({ title, children }: { title: string; children: ReactNode }) {
    return (
        <section className="space-y-3 border-t pt-5 first:border-t-0 first:pt-0">
            <h3 className="text-base font-semibold">{title}</h3>
            {children}
        </section>
    );
}

/**
 * A risk of a zone or a conduit: the threat it comes from, likelihood and
 * impacts on the organization's scales, the countermeasures (each says
 * whether it counts now and why), the treatment; beside the form, always in
 * sight, inherent and residual risk and, for a saved risk, the acceptance
 * (signed when the organization asks for a signature) and the treatment
 * actions.
 */
export function RiskDialog({ org, risk, scales, threats, writer, onClose, onSaved }: {
    org: number; risk: Risk | null; scales: Scales; threats: Threat[]; writer: boolean; onClose: () => void; onSaved: (r: Risk | null) => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const options = useQuery({ queryKey: ['ota', 'options', org], queryFn: () => otApi.options(org) });
    const conduits = useQuery({ queryKey: ['ota', 'conduits', org], queryFn: () => otApi.conduits(org) });
    const [where, setWhere] = useState<string>(risk ? (risk.conduit_id ? `c${risk.conduit_id}` : `z${risk.zone_id}`) : '');
    const [threat, setThreat] = useState(risk?.threat_key ?? '');
    const [title, setTitle] = useState(risk?.title ?? '');
    const [scenario, setScenario] = useState(risk?.scenario ?? '');
    const [consequences, setConsequences] = useState(risk?.consequences ?? '');
    const [likelihood, setLikelihood] = useState(risk?.likelihood ?? 3);
    const [impacts, setImpacts] = useState<Record<string, number>>(risk?.impacts ?? {});
    const [cms, setCms] = useState<Countermeasure[]>(risk?.countermeasures ?? []);
    const [treatment, setTreatment] = useState<Risk['treatment']>(risk?.treatment ?? '');
    const [owner, setOwner] = useState<number>(risk?.owner_id ?? 0);
    const [newCm, setNewCm] = useState('');
    const [note, setNote] = useState('');
    const zoneId = where.startsWith('z') ? Number(where.slice(1)) : 0;
    const conduitId = where.startsWith('c') ? Number(where.slice(1)) : 0;
    const opts = useQuery({ queryKey: ['otrisk', 'opts', org, zoneId, conduitId, lang], enabled: !!(zoneId || conduitId),
        queryFn: () => riskApi.options(org, { zone_id: zoneId, conduit_id: conduitId, lang }) });
    const th = threats.find((x) => x.key === threat);
    const pickThreat = (key: string) => {
        setThreat(key);
        const x = threats.find((y) => y.key === key);
        if (!x) return;
        if (!title || threats.some((y) => y.name[lang] === title || y.name.it === title)) setTitle(x.name[lang]);
        if (!scenario || threats.some((y) => y.description[lang] === scenario || y.description.it === scenario)) setScenario(x.description[lang]);
        setLikelihood(x.likelihood);
        setImpacts({ ...x.impacts });
    };
    const live = useMemo(() => preview(likelihood, impacts, cms, scales.tolerable), [likelihood, impacts, cms, scales.tolerable]);
    const body = (): RiskInput => ({ zone_id: zoneId || 0, conduit_id: conduitId || 0, threat_key: threat, title, scenario, consequences, likelihood, impacts,
        countermeasures: cms.map(({ effective: _e, credit: _c, reason: _r, reason_code: _k, reason_args: _a, ...c }) => c), treatment, owner_id: owner || 0 });
    const save = useMutation({
        mutationFn: () => riskApi.save(org, risk?.id ?? null, body()),
        // The server says which countermeasures count: the form shows it at once.
        onSuccess: (r) => { showApiSuccess(t('otrisk.saved')); setCms(r.countermeasures ?? []); onSaved(r); }, onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    const accept = useMutation({
        mutationFn: () => riskApi.accept(org, risk?.id as number, note),
        onSuccess: (r) => { showApiSuccess(t('otrisk.accepted')); onSaved(r); }, onError: (e) => showApiError(e, t('otrisk.accept_failed')),
    });
    const revoke = useMutation({
        mutationFn: () => riskApi.revoke(org, risk?.id as number),
        onSuccess: (r) => onSaved(r), onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    const action = useMutation({
        mutationFn: () => riskApi.action(org, risk?.id as number, owner ? { owner_id: owner } : {}),
        onSuccess: () => { showApiSuccess(t('otrisk.action_made')); void riskApi.get(org, risk?.id as number).then(onSaved); },
        onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    const r = risk?.result;
    const name = (x?: Text) => (x ? x[lang] || x.it : '');
    const addCm = (c: Countermeasure) => setCms((l) => [...l, c]);
    const editCm = (i: number, p: Partial<Countermeasure>) => setCms((l) => l.map((x, j) => (j === i ? { ...x, ...p } : x)));
    const ro = !writer;
    const counted = cms.filter((c) => c.effective && c.credit);
    const residual = r ? { l: r.residual_likelihood, i: r.residual_impact, score: r.residual } : { l: live.residualLikelihood, i: live.residualImpact, score: live.residual };
    const plain = (l: Countermeasure[]) => JSON.stringify(l.map((c) => [c.kind, c.ref, c.label, c.reduces, c.levels]));
    const changed = !!risk && (likelihood !== risk.likelihood || JSON.stringify(impacts) !== JSON.stringify(risk.impacts) || plain(cms) !== plain(risk.countermeasures));
    const missing = [!where && t('otrisk.need.where'), !title.trim() && t('otrisk.need.title'), Object.keys(impacts).length === 0 && t('otrisk.need.impact')].filter(Boolean);
    const conduitName = (c: { name: string; zone_a_name: string; zone_b_name: string }) => {
        const ends = t('otrisk.between', { a: c.zone_a_name, b: c.zone_b_name });
        return c.name ? `${c.name} (${ends})` : ends;
    };
    const optionStatus = (o: CmOption) => (o.kind === 'assessment' ? t(`asm.value.${o.status}`, { defaultValue: o.status })
        : o.kind === 'ids' ? t(`otids.${o.status}`, { defaultValue: o.status })
            : o.status.split(' / ').map((s, i) => t(i === 0 ? `ota.vuln.st.${s}` : `asm.action_status.${s}`, { defaultValue: s })).join(', '));
    // Why it counts or not, in the reader's language.
    const cmReason = (c: Countermeasure) => {
        const a = c.reason_args ?? {};
        switch (c.reason_code) {
            case 'answer': return t('otrisk.why.answer', { ...a, value: t(`asm.value.${a.value}`, { defaultValue: a.value }) });
            case 'vulnerability': return t('otrisk.why.vulnerability', { cve: a.cve, status: a.status === 'done' ? t('otrisk.why.remediated') : t(`ota.vuln.st.${a.status}`, { defaultValue: a.status }) });
            case 'ids_seen': return t('otrisk.why.ids_seen', a);
            case 'answer_missing': case 'vulnerability_missing': case 'ids_off': case 'ids_blind': return t(`otrisk.why.${c.reason_code}`);
            default: return null;
        }
    };
    const typical = th?.countermeasures ?? [];
    const pickCm = (v: string) => {
        if (v.startsWith('t')) { const c = typical[Number(v.slice(1))]; if (c) addCm({ kind: 'manual', label: name(c), reduces: 'likelihood', levels: 1 }); return; }
        const o = (opts.data ?? [])[Number(v.slice(1))];
        if (o) addCm({ kind: o.kind, ref: o.ref, label: o.kind === 'ids' ? t('otrisk.ids_label', { zone: o.label }) : o.label, reduces: 'likelihood', levels: 1 });
    };
    const addTyped = () => { if (newCm.trim()) { addCm({ kind: 'manual', label: newCm.trim(), reduces: 'likelihood', levels: 1 }); setNewCm(''); } };
    const askDelete = async () => {
        if (!risk || !(await confirmAction({ title: t('otrisk.delete_q'), description: t('otrisk.delete_help'), confirmLabel: t('otrisk.delete'), destructive: true }))) return;
        try { await riskApi.remove(org, risk.id); onSaved(null); } catch (e) { showApiError(e, t('otrisk.save_failed')); }
    };
    const askAccept = async () => {
        if (risk && await confirmAction({ title: t('otrisk.accept_q', { residual: risk.result.residual }), description: t('otrisk.accept_help'), confirmLabel: t('otrisk.accept') })) accept.mutate();
    };
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-5xl">
                <DialogHeader>
                    <DialogTitle>{risk ? risk.title : t('otrisk.new')}</DialogTitle>
                    <DialogDescription>{risk ? t('otrisk.dialog_of', { number: risk.number }) : t('otrisk.dialog_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-x-8 gap-y-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
                    <div className="min-w-0 space-y-5">
                        <Part title={t('otrisk.part.what')}>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={t('otrisk.where')} htmlFor="rk-where">
                                    <NativeSelect id="rk-where" className="w-full" value={where} disabled={ro} onChange={(e) => setWhere(e.target.value)}>
                                        <option value="">{t('otrisk.pick')}</option>
                                        <optgroup label={t('otrisk.zones')}>{(options.data?.zones ?? []).map((z) => <option key={z.id} value={`z${z.id}`}>{z.name}</option>)}</optgroup>
                                        <optgroup label={t('otrisk.conduits')}>{(conduits.data ?? []).map((c) => <option key={c.id} value={`c${c.id}`}>{conduitName(c)}</option>)}</optgroup>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('otrisk.threat')} htmlFor="rk-threat" hint={th && t('otrisk.attacker', { sl: th.attacker_sl, frs: th.frs.join(', ') })}>
                                    <NativeSelect id="rk-threat" className="w-full" value={threat} disabled={ro} onChange={(e) => pickThreat(e.target.value)}>
                                        <option value="">{t('otrisk.no_threat')}</option>
                                        {threats.map((x) => <option key={x.key} value={x.key}>{x.key} {name(x.name)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field className="sm:col-span-2" label={t('otrisk.title_label')} htmlFor="rk-title"><Input id="rk-title" value={title} disabled={ro} onChange={(e) => setTitle(e.target.value)} /></Field>
                                <Field label={t('otrisk.scenario')} htmlFor="rk-sc"><Textarea id="rk-sc" rows={4} value={scenario} disabled={ro} onChange={(e) => setScenario(e.target.value)} /></Field>
                                <Field label={t('otrisk.consequences')} htmlFor="rk-co"><Textarea id="rk-co" rows={4} value={consequences} disabled={ro} onChange={(e) => setConsequences(e.target.value)} /></Field>
                            </div>
                        </Part>

                        <Part title={t('otrisk.part.before')}>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={t('otrisk.likelihood')} htmlFor="rk-l" hint={<>
                                    {name(scales.likelihood[likelihood - 1]?.description)}
                                    {r && r.suggested_likelihood !== likelihood && (
                                        <span className="mt-1 block text-foreground">{t('otrisk.suggested_l', { l: r.suggested_likelihood })}
                                            {(r.factors ?? []).map((f) => <span key={f.kind} className="block text-muted-foreground">{t('otrisk.factor', { count: f.open, kev: f.kev, critical: f.critical })}</span>)}</span>
                                    )}
                                </>}>
                                    <NativeSelect id="rk-l" className="w-full" value={likelihood} disabled={ro} onChange={(e) => setLikelihood(Number(e.target.value))}>
                                        {scales.likelihood.map((l) => <option key={l.level} value={l.level}>{l.level} {name(l.name)}</option>)}
                                    </NativeSelect>
                                </Field>
                                {scales.impacts.map((c) => (
                                    <Field key={c.key} label={t('otrisk.impact_on', { on: name(c.name) })} htmlFor={`rk-i-${c.key}`} hint={name(c.levels.find((l) => l.level === impacts[c.key])?.description)}>
                                        <NativeSelect id={`rk-i-${c.key}`} className="w-full" value={impacts[c.key] ?? 0} disabled={ro}
                                            onChange={(e) => setImpacts((m) => { const n = { ...m }; const v = Number(e.target.value); if (v) n[c.key] = v; else delete n[c.key]; return n; })}>
                                            <option value={0}>{t('otrisk.not_rated')}</option>
                                            {c.levels.map((l) => <option key={l.level} value={l.level} title={name(l.description)}>{l.level} {name(l.name)}</option>)}
                                        </NativeSelect>
                                    </Field>
                                ))}
                            </div>
                        </Part>

                        <Part title={t('otrisk.countermeasures')}>
                            {cms.length === 0 ? <p className="text-sm text-muted-foreground">{t('otrisk.no_cm')}</p> : (
                                <ul className="divide-y border-y text-sm">{cms.map((c, i) => (
                                    <li key={c.id ?? i} className="flex flex-wrap items-center gap-x-3 gap-y-2 py-2.5">
                                        <div className="min-w-0 flex-1 basis-56">
                                            <span className="font-medium">{c.label}</span>
                                            <span className="block text-xs text-muted-foreground">{cmReason(c) ?? t(`otrisk.cmkind.${c.kind}`)}</span>
                                            {c.effective !== undefined && <span className="mt-0.5 block text-xs">{c.effective ? t('otrisk.in_effect', { count: c.credit ?? 0 }) : <StatusBadge tone="warning">{t('otrisk.not_in_effect')}</StatusBadge>}</span>}
                                        </div>
                                        <div className="flex items-center gap-2">
                                            <NativeSelect aria-label={t('otrisk.reduces')} value={c.reduces} disabled={ro} onChange={(e) => editCm(i, { reduces: e.target.value as Countermeasure['reduces'] })}>
                                                <option value="likelihood">{t('otrisk.reduces_l')}</option><option value="impact">{t('otrisk.reduces_i')}</option>
                                            </NativeSelect>
                                            <NativeSelect aria-label={t('otrisk.levels')} value={c.levels} disabled={ro} onChange={(e) => editCm(i, { levels: Number(e.target.value) })}>
                                                <option value={1}>{t('otrisk.by_levels', { count: 1 })}</option><option value={2}>{t('otrisk.by_levels', { count: 2 })}</option>
                                            </NativeSelect>
                                            {!ro && <IconButton icon={X} label={t('otrisk.remove_cm')} onClick={() => setCms((l) => l.filter((_, j) => j !== i))} />}
                                        </div>
                                    </li>
                                ))}</ul>
                            )}
                            {!ro && (
                                <div className="grid gap-3 sm:grid-cols-2">
                                    <NativeSelect aria-label={t('otrisk.link_cm')} className="w-full" value="" onChange={(e) => pickCm(e.target.value)}>
                                        <option value="">{t('otrisk.link_cm')}</option>
                                        {typical.length > 0 && <optgroup label={t('otrisk.typical')}>{typical.map((c, i) => <option key={c.it} value={`t${i}`}>{name(c)}</option>)}</optgroup>}
                                        {LINKED.map((k) => {
                                            const list = (opts.data ?? []).map((o, i) => ({ o, i })).filter((x) => x.o.kind === k);
                                            return list.length > 0 && <optgroup key={k} label={t(`otrisk.cmkind.${k}`)}>{list.map(({ o, i }) => <option key={o.ref} value={`o${i}`}>{o.label} ({[o.detail, optionStatus(o)].filter(Boolean).join(', ')})</option>)}</optgroup>;
                                        })}
                                    </NativeSelect>
                                    <div className="flex gap-2">
                                        <Input className="min-w-0 flex-1" placeholder={t('otrisk.manual_cm')} aria-label={t('otrisk.manual_cm')} value={newCm} onChange={(e) => setNewCm(e.target.value)}
                                            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addTyped(); } }} />
                                        <Button variant="outline" disabled={!newCm.trim()} onClick={addTyped}>{t('common.add')}</Button>
                                    </div>
                                </div>
                            )}
                        </Part>

                        <Part title={t('otrisk.treatment')}>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={t('otrisk.choice')} htmlFor="rk-tr">
                                    <NativeSelect id="rk-tr" className="w-full" value={treatment} disabled={ro} onChange={(e) => setTreatment(e.target.value as Risk['treatment'])}>
                                        <option value="">{t('otrisk.undecided')}</option>{['reduce', 'accept', 'transfer', 'avoid'].map((x) => <option key={x} value={x}>{t(`otrisk.tr.${x}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('otrisk.owner')} htmlFor="rk-ow">
                                    <NativeSelect id="rk-ow" className="w-full" value={owner} disabled={ro} onChange={(e) => setOwner(Number(e.target.value))}>
                                        <option value={0}>{t('otrisk.nobody')}</option>{(options.data?.people ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                    </NativeSelect>
                                </Field>
                            </div>
                        </Part>
                    </div>

                    <aside className="min-w-0 space-y-5 border-t pt-5 text-sm lg:border-l lg:border-t-0 lg:pl-6 lg:pt-0">
                        <section className="space-y-3">
                            <h3 className="text-base font-semibold">{t('otrisk.outcome')}</h3>
                            <DetailList>
                                <DetailItem label={t('otrisk.inherent')}><RiskScore score={live.inherent} scales={scales} /><span className="block text-xs font-normal text-muted-foreground">{t('otrisk.formula', { l: likelihood, i: live.impact })}</span></DetailItem>
                                <DetailItem label={t('otrisk.residual')}><RiskScore score={residual.score} scales={scales} /><span className="block text-xs font-normal text-muted-foreground">{t('otrisk.formula', { l: residual.l, i: residual.i })}</span></DetailItem>
                                <DetailItem label={t('otrisk.set.tolerable')}>{scales.tolerable}</DetailItem>
                            </DetailList>
                            {changed ? <p className="text-xs text-muted-foreground">{t('otrisk.saved_note')}</p>
                                : <p>{t(residual.score > scales.tolerable ? 'otrisk.is_above' : 'otrisk.is_within')}</p>}
                            {!changed && counted.length > 0 && (
                                <div>
                                    <p className="font-medium">{t('otrisk.how')}</p>
                                    <ul className="mt-1 space-y-1 text-muted-foreground">{counted.map((c, i) => (
                                        <li key={c.id ?? i}>{t(c.reduces === 'impact' ? 'otrisk.lowers_i' : 'otrisk.lowers_l', { count: c.credit ?? 0, by: c.label })}</li>
                                    ))}</ul>
                                </div>
                            )}
                        </section>
                        {risk && (
                            <section className="space-y-3 border-t pt-5">
                                <h3 className="text-base font-semibold">{t('otrisk.decision')}</h3>
                                {risk.acceptance ? (
                                    <div>
                                        {!risk.acceptance_valid && <StatusBadge tone="warning" className="mb-1">{t('otrisk.st.lapsed')}</StatusBadge>}
                                        <p>{risk.acceptance_valid ? t('otrisk.accepted_by', { name: risk.acceptance.name, until: fmtDay(risk.accept_until) })
                                            : t('otrisk.lapsed', { name: risk.acceptance.name, was: risk.accepted_residual ?? '–', now: risk.result.residual })}
                                        {risk.acceptance.kind === 'signature' && <span className="text-muted-foreground"> {t('otrisk.signed')}</span>}</p>
                                        {risk.acceptance.note && <p className="mt-1 text-muted-foreground">{risk.acceptance.note}</p>}
                                    </div>
                                ) : <p className={risk.needs_decision ? undefined : 'text-muted-foreground'}>{t(risk.needs_decision ? 'otrisk.needs_decision' : 'otrisk.no_acceptance')}</p>}
                                {writer && (
                                    <div className="space-y-3">
                                        <Field label={t('otrisk.accept_note')} htmlFor="rk-note" optional><Textarea id="rk-note" rows={2} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
                                        <div className="flex flex-wrap gap-2">
                                            <Button size="sm" variant="outline" disabled={accept.isPending} onClick={() => void askAccept()}>{t('otrisk.accept')}</Button>
                                            {risk.acceptance && <Button size="sm" variant="ghost" disabled={revoke.isPending} onClick={() => revoke.mutate()}>{t('otrisk.revoke')}</Button>}
                                        </div>
                                    </div>
                                )}
                            </section>
                        )}
                        {risk && (
                            <section className="space-y-3 border-t pt-5">
                                <h3 className="text-base font-semibold">{t('otrisk.actions')}</h3>
                                {risk.actions.length === 0 ? <p className="text-muted-foreground">{t('otrisk.no_actions')}</p> : (
                                    <ul className="space-y-2">{risk.actions.map((a) => (
                                        <li key={a.id}>{a.title}<span className="block text-xs text-muted-foreground">{[t(`asm.action_status.${a.status}`, { defaultValue: a.status }), a.owner_name, a.due_at && t('otrisk.due', { day: fmtDay(a.due_at) })].filter(Boolean).join(', ')}</span></li>
                                    ))}</ul>
                                )}
                                {writer && <Button size="sm" variant="outline" onClick={() => action.mutate()} disabled={action.isPending}>{t('otrisk.add_action')}</Button>}
                            </section>
                        )}
                    </aside>
                </div>

                <DialogFooter className="sm:items-center">
                    {writer && risk && <Button variant="ghost" className="text-destructive hover:text-destructive sm:mr-auto" onClick={() => void askDelete()}><Trash2 className="size-4" aria-hidden />{t('otrisk.delete')}</Button>}
                    {writer && missing.length > 0 && <p id="rk-missing" className="text-sm text-muted-foreground sm:mr-auto">{t('otrisk.missing', { what: missing.join(', ') })}</p>}
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    {writer && <Button disabled={missing.length > 0 || save.isPending} aria-describedby={missing.length > 0 ? 'rk-missing' : undefined} onClick={() => save.mutate()}>{t(risk ? 'otrisk.save' : 'otrisk.create')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
