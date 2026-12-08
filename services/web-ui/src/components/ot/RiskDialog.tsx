import { useMemo, useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BadgeCheck, ListPlus, Plus, Trash2, Undo2, X } from 'lucide-react';
import { riskApi, type Countermeasure, type Risk, type RiskInput, type Scales, type Threat } from '@/api/otIdsRisk';
import { otApi } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { StatusBadge } from '@/components/ui/status-badge';
import { Textarea } from '@/components/ui/textarea';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { bandTone, level4, preview } from '@/lib/otIdsRisk';

const sel = 'h-9 w-full rounded-md border border-input bg-background px-2 text-sm';

/**
 * A risk of a zone or a conduit: the threat it comes from, likelihood and
 * impacts on the organization's scales, the countermeasures (each says
 * whether it counts now and why), inherent and residual risk, treatment;
 * for a writer, the acceptance (signed when the organization asks for a
 * signature), treatment actions, deletion.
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
        countermeasures: cms.map(({ effective: _e, credit: _c, reason: _r, ...c }) => c), treatment, owner_id: owner || 0 });
    const save = useMutation({
        mutationFn: () => riskApi.save(org, risk?.id ?? null, body()),
        onSuccess: (r) => { showApiSuccess(t('otrisk.saved')); onSaved(r); }, onError: (e) => showApiError(e, t('otrisk.save_failed')),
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
    const name = (x: { it: string; en: string }) => x[lang] || x.it;
    const band = (score: number) => level4(scales, score);
    const addCm = (c: Countermeasure) => setCms((l) => [...l, c]);
    const ro = !writer;
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-h-[92vh] max-w-4xl overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{risk ? `${risk.number} — ${risk.title}` : t('otrisk.new')}</DialogTitle>
                    <DialogDescription>{t('otrisk.dialog_help')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-1"><Label htmlFor="rk-where">{t('otrisk.where')}</Label>
                        <select id="rk-where" className={sel} value={where} disabled={ro} onChange={(e) => setWhere(e.target.value)}>
                            <option value="">—</option>
                            <optgroup label={t('otrisk.zones')}>{(options.data?.zones ?? []).map((z) => <option key={z.id} value={`z${z.id}`}>{z.name}</option>)}</optgroup>
                            <optgroup label={t('otrisk.conduits')}>{(conduits.data ?? []).map((c) => <option key={c.id} value={`c${c.id}`}>{c.name} ({c.zone_a_name} ↔ {c.zone_b_name})</option>)}</optgroup>
                        </select></div>
                    <div className="space-y-1"><Label htmlFor="rk-threat">{t('otrisk.threat')}</Label>
                        <select id="rk-threat" className={sel} value={threat} disabled={ro} onChange={(e) => pickThreat(e.target.value)}>
                            <option value="">{t('otrisk.no_threat')}</option>
                            {threats.map((x) => <option key={x.key} value={x.key}>{x.key} — {name(x.name)}</option>)}
                        </select>
                        {th && <p className="text-xs text-muted-foreground">{t('otrisk.attacker', { sl: th.attacker_sl })} · {th.frs.join(', ')}</p>}</div>
                    <div className="space-y-1 sm:col-span-2"><Label htmlFor="rk-title">{t('otrisk.title_label')}</Label>
                        <Input id="rk-title" value={title} disabled={ro} onChange={(e) => setTitle(e.target.value)} /></div>
                    <div className="space-y-1"><Label htmlFor="rk-sc">{t('otrisk.scenario')}</Label>
                        <Textarea id="rk-sc" rows={3} value={scenario} disabled={ro} onChange={(e) => setScenario(e.target.value)} /></div>
                    <div className="space-y-1"><Label htmlFor="rk-co">{t('otrisk.consequences')}</Label>
                        <Textarea id="rk-co" rows={3} value={consequences} disabled={ro} onChange={(e) => setConsequences(e.target.value)} /></div>
                </div>

                <div className="grid gap-3 sm:grid-cols-3">
                    <div className="space-y-1"><Label htmlFor="rk-l">{t('otrisk.likelihood')}</Label>
                        <select id="rk-l" className={sel} value={likelihood} disabled={ro} onChange={(e) => setLikelihood(Number(e.target.value))}>
                            {scales.likelihood.map((l) => <option key={l.level} value={l.level}>{l.level} — {name(l.name)}</option>)}
                        </select>
                        <p className="text-xs text-muted-foreground">{name(scales.likelihood[likelihood - 1]?.description ?? { it: '', en: '' })}</p>
                        {r && r.suggested_likelihood !== likelihood && (
                            <p className="text-xs text-amber-700 dark:text-amber-400">{t('otrisk.suggested_l', { l: r.suggested_likelihood })}
                                {(r.factors ?? []).map((f) => <span key={f.kind} className="block">{f.reason}</span>)}</p>
                        )}
                    </div>
                    {scales.impacts.map((c) => (
                        <div key={c.key} className="space-y-1"><Label htmlFor={`rk-i-${c.key}`}>{name(c.name)}</Label>
                            <select id={`rk-i-${c.key}`} className={sel} value={impacts[c.key] ?? 0} disabled={ro}
                                onChange={(e) => setImpacts((m) => { const n = { ...m }; const v = Number(e.target.value); if (v) n[c.key] = v; else delete n[c.key]; return n; })}>
                                <option value={0}>—</option>
                                {c.levels.map((l) => <option key={l.level} value={l.level} title={name(l.description)}>{l.level} — {name(l.name)}</option>)}
                            </select></div>
                    ))}
                </div>

                <section className="space-y-2">
                    <h3 className="text-sm font-semibold">{t('otrisk.countermeasures')}</h3>
                    {cms.length === 0 && <p className="text-xs text-muted-foreground">{t('otrisk.no_cm')}</p>}
                    {cms.map((c, i) => (
                        <div key={c.id ?? i} className="flex flex-wrap items-center gap-2 rounded-md border p-2 text-sm">
                            <span className="rounded bg-muted px-1.5 text-xs">{t(`otrisk.cmkind.${c.kind}`)}</span>
                            <span className="min-w-40 flex-1">{c.label}{c.reason && <span className="block text-xs text-muted-foreground">{c.reason}</span>}</span>
                            <select aria-label={t('otrisk.reduces')} className="h-8 rounded-md border border-input bg-background px-1 text-xs" value={c.reduces} disabled={ro}
                                onChange={(e) => setCms((l) => l.map((x, j) => (j === i ? { ...x, reduces: e.target.value as Countermeasure['reduces'] } : x)))}>
                                <option value="likelihood">{t('otrisk.reduces_l')}</option><option value="impact">{t('otrisk.reduces_i')}</option></select>
                            <select aria-label={t('otrisk.levels')} className="h-8 rounded-md border border-input bg-background px-1 text-xs" value={c.levels} disabled={ro}
                                onChange={(e) => setCms((l) => l.map((x, j) => (j === i ? { ...x, levels: Number(e.target.value) } : x)))}>
                                <option value={1}>−1</option><option value={2}>−2</option></select>
                            {c.effective !== undefined && <StatusBadge tone={c.effective ? 'good' : 'neutral'}>{c.effective ? t('otrisk.in_effect', { n: c.credit }) : t('otrisk.not_in_effect')}</StatusBadge>}
                            {!ro && <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => setCms((l) => l.filter((_, j) => j !== i))}><X className="size-4" /></Button>}
                        </div>
                    ))}
                    {!ro && (
                        <div className="flex flex-wrap gap-2">
                            <select aria-label={t('otrisk.link_cm')} className="h-9 max-w-md flex-1 rounded-md border border-input bg-background px-2 text-sm" value=""
                                onChange={(e) => {
                                    const o = (opts.data ?? [])[Number(e.target.value)];
                                    if (o) addCm({ kind: o.kind, ref: o.ref, label: o.kind === 'ids' ? t('otrisk.ids_label', { zone: o.label }) : o.label, reduces: 'likelihood', levels: 1 });
                                }}>
                                <option value="">{t('otrisk.link_cm')}</option>
                                {(opts.data ?? []).map((o, i) => <option key={`${o.kind}${o.ref}`} value={i}>{t(`otrisk.cmkind.${o.kind}`)}: {o.label} {o.detail ? `(${o.detail})` : ''} · {o.status}</option>)}
                            </select>
                            <Input className="h-9 w-64" placeholder={t('otrisk.manual_cm')} aria-label={t('otrisk.manual_cm')} value={newCm} onChange={(e) => setNewCm(e.target.value)} />
                            <Button size="sm" variant="outline" disabled={!newCm.trim()} onClick={() => { addCm({ kind: 'manual', label: newCm.trim(), reduces: 'likelihood', levels: 1 }); setNewCm(''); }}>
                                <Plus className="mr-1 size-4" aria-hidden />{t('common.add')}</Button>
                        </div>
                    )}
                    {!ro && th && th.countermeasures.length > 0 && (
                        <div className="flex flex-wrap gap-1 text-xs"><span className="text-muted-foreground">{t('otrisk.typical')}</span>
                            {th.countermeasures.map((c) => <button key={c.it} type="button" className="rounded border px-1.5 py-0.5 hover:bg-muted"
                                onClick={() => addCm({ kind: 'manual', label: name(c), reduces: 'likelihood', levels: 1 })}>+ {name(c)}</button>)}</div>
                    )}
                </section>

                <div className="grid gap-2 rounded-md border p-3 text-sm sm:grid-cols-2">
                    <div>{t('otrisk.inherent')}: <StatusBadge tone={bandTone(band(live.inherent))}>{likelihood} × {live.impact} = {live.inherent}</StatusBadge></div>
                    <div>{t('otrisk.residual')}: <StatusBadge tone={bandTone(band(r ? r.residual : live.residual))}>
                        {r ? `${r.residual_likelihood} × ${r.residual_impact} = ${r.residual}` : `${live.residualLikelihood} × ${live.residualImpact} = ${live.residual}`}</StatusBadge>
                        <span className="ml-2 text-xs text-muted-foreground">{t('otrisk.tolerable', { n: scales.tolerable })}</span></div>
                    {risk && <p className="text-xs text-muted-foreground sm:col-span-2">{t('otrisk.saved_note')}</p>}
                </div>

                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-1"><Label htmlFor="rk-tr">{t('otrisk.treatment')}</Label>
                        <select id="rk-tr" className={sel} value={treatment} disabled={ro} onChange={(e) => setTreatment(e.target.value as Risk['treatment'])}>
                            <option value="">—</option>{['reduce', 'accept', 'transfer', 'avoid'].map((x) => <option key={x} value={x}>{t(`otrisk.tr.${x}`)}</option>)}</select></div>
                    <div className="space-y-1"><Label htmlFor="rk-ow">{t('otrisk.owner')}</Label>
                        <select id="rk-ow" className={sel} value={owner} disabled={ro} onChange={(e) => setOwner(Number(e.target.value))}>
                            <option value={0}>—</option>{(options.data?.people ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}</select></div>
                </div>

                {risk && (
                    <section className="space-y-2 rounded-md border p-3 text-sm">
                        <h3 className="font-semibold">{t('otrisk.decision')}</h3>
                        {risk.acceptance ? (
                            <p>{risk.acceptance_valid ? t('otrisk.accepted_by', { name: risk.acceptance.name, until: risk.accept_until ?? '—' })
                                : t('otrisk.lapsed', { name: risk.acceptance.name, was: risk.accepted_residual ?? '—', now: risk.result.residual })}
                                {risk.acceptance.kind === 'signature' && <span className="ml-1 text-xs text-muted-foreground">({t('otrisk.signed')})</span>}
                                {risk.acceptance.note && <span className="block text-xs text-muted-foreground">{risk.acceptance.note}</span>}</p>
                        ) : <p className="text-muted-foreground">{risk.needs_decision ? t('otrisk.needs_decision') : t('otrisk.no_acceptance')}</p>}
                        {writer && (
                            <div className="flex flex-wrap items-center gap-2">
                                <Input className="h-8 min-w-60 flex-1" placeholder={t('otrisk.accept_note')} aria-label={t('otrisk.accept_note')} value={note} onChange={(e) => setNote(e.target.value)} />
                                <Button size="sm" variant="outline" disabled={accept.isPending} onClick={() => void (async () => {
                                    if (await confirmAction({ title: t('otrisk.accept_q', { residual: risk.result.residual }), description: t('otrisk.accept_help') })) accept.mutate();
                                })()}><BadgeCheck className="mr-1 size-4" aria-hidden />{t('otrisk.accept')}</Button>
                                {risk.acceptance && <Button size="sm" variant="ghost" onClick={() => revoke.mutate()}><Undo2 className="mr-1 size-4" aria-hidden />{t('otrisk.revoke')}</Button>}
                            </div>
                        )}
                        <h3 className="pt-2 font-semibold">{t('otrisk.actions')}</h3>
                        {risk.actions.length === 0 ? <p className="text-muted-foreground">{t('otrisk.no_actions')}</p> : (
                            <ul className="list-disc pl-5">{risk.actions.map((a) => <li key={a.id}>{a.title} — {t(`otrisk.ast.${a.status}`, { defaultValue: a.status })}{a.owner_name && `, ${a.owner_name}`}{a.due_at && `, ${a.due_at}`}</li>)}</ul>
                        )}
                        {writer && <Button size="sm" variant="outline" onClick={() => action.mutate()} disabled={action.isPending}><ListPlus className="mr-1 size-4" aria-hidden />{t('otrisk.add_action')}</Button>}
                        {(risk.result.explanation ?? []).length > 0 && (
                            <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t('otrisk.how')}</summary>
                                <ul className="mt-1 list-disc pl-5">{risk.result.explanation.map((x) => <li key={x}>{x}</li>)}</ul></details>
                        )}
                    </section>
                )}

                <DialogFooter className="flex-wrap gap-2">
                    {writer && risk && <Button variant="ghost" className="mr-auto text-destructive" onClick={() => void (async () => {
                        if (!(await confirmAction({ title: t('otrisk.delete_q'), destructive: true }))) return;
                        try { await riskApi.remove(org, risk.id); onSaved(null); } catch (e) { showApiError(e, t('otrisk.save_failed')); }
                    })()}><Trash2 className="mr-1 size-4" aria-hidden />{t('common.delete')}</Button>}
                    <Button variant="outline" onClick={onClose}>{t('common.close')}</Button>
                    {writer && <Button disabled={!where || !title.trim() || Object.keys(impacts).length === 0 || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
