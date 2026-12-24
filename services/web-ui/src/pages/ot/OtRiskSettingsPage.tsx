import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Flame, Plus, Trash2 } from '@/components/icons';
import { riskApi, type Scales, type Text, type Threat } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { OrgPicker } from '@/components/assessment/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';

type Lang = 'it' | 'en';

/**
 * Impostazioni › Moduli › Analisi del rischio OT: the organization's
 * likelihood and impact scales in its own words, the bands of the score,
 * the tolerable level, the review period; the threat catalog and the
 * organization's own threats.
 */
export default function OtRiskSettingsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const lang: Lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const scales = useQuery({ queryKey: ['otrisk', 'scales', org], queryFn: () => riskApi.settings(org as number), enabled: !!org });
    const threats = useQuery({ queryKey: ['otrisk', 'threats', org], queryFn: () => riskApi.threats(org as number), enabled: !!org });
    const [draft, setS] = useState<Scales | null>(null);
    const s = draft ?? scales.data ?? null;
    const save = useMutation({
        mutationFn: (x: Scales) => riskApi.saveSettings(org as number, x),
        onSuccess: () => { setS(null); void qc.invalidateQueries({ queryKey: ['otrisk'] }); showApiSuccess(t('otrisk.set.saved')); },
        onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const txt = (x: Text) => x[lang] || x.it;
    const put = (x: Text, v: string): Text => ({ ...x, [lang]: v });
    return (
        <div className="space-y-6">
            <PageHeader title={t('otrisk.set.title')} icon={Flame} description={t('otrisk.set.help')} secondaryActions={<OrgPicker />} />
            <QueryState isLoading={scales.isLoading} error={scales.error} onRetry={() => void scales.refetch()}>
                {s && (
                    <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); save.mutate(s); }}>
                        <section className="space-y-2">
                            <h2 className="text-base font-semibold">{t('otrisk.likelihood')}</h2>
                            {s.likelihood.map((l, i) => (
                                <div key={l.level} className="grid gap-2 sm:grid-cols-[2rem_12rem_1fr]">
                                    <span className="self-center font-semibold tabular-nums">{l.level}</span>
                                    <Input aria-label={`${t('otrisk.likelihood')} ${l.level}`} value={txt(l.name)} disabled={!writer}
                                        onChange={(e) => setS({ ...s, likelihood: s.likelihood.map((x, j) => (j === i ? { ...x, name: put(x.name, e.target.value) } : x)) })} />
                                    <Input aria-label={`${t('otrisk.set.description')} ${l.level}`} value={txt(l.description)} disabled={!writer}
                                        onChange={(e) => setS({ ...s, likelihood: s.likelihood.map((x, j) => (j === i ? { ...x, description: put(x.description, e.target.value) } : x)) })} />
                                </div>
                            ))}
                        </section>
                        <section className="space-y-2">
                            <h2 className="text-base font-semibold">{t('otrisk.set.impacts')}</h2>
                            {s.impacts.map((c, ci) => (
                                <details key={c.key} className="rounded-md border p-2">
                                    <summary className="cursor-pointer text-sm font-medium">{txt(c.name)}</summary>
                                    <div className="mt-2 space-y-1">{c.levels.map((l, li) => (
                                        <div key={l.level} className="grid gap-2 sm:grid-cols-[2rem_12rem_1fr]">
                                            <span className="self-center tabular-nums">{l.level}</span>
                                            <Input aria-label={`${txt(c.name)} ${l.level}`} value={txt(l.name)} disabled={!writer} onChange={(e) => setS({
                                                ...s, impacts: s.impacts.map((x, j) => (j !== ci ? x : { ...x, levels: x.levels.map((y, k) => (k === li ? { ...y, name: put(y.name, e.target.value) } : y)) })),
                                            })} />
                                            <Input aria-label={`${txt(c.name)} ${l.level} ${t('otrisk.set.description')}`} value={txt(l.description)} disabled={!writer} onChange={(e) => setS({
                                                ...s, impacts: s.impacts.map((x, j) => (j !== ci ? x : { ...x, levels: x.levels.map((y, k) => (k === li ? { ...y, description: put(y.description, e.target.value) } : y)) })),
                                            })} />
                                        </div>
                                    ))}</div>
                                </details>
                            ))}
                        </section>
                        <section className="space-y-2">
                            <h2 className="text-base font-semibold">{t('otrisk.set.bands')}</h2>
                            <p className="text-sm text-muted-foreground">{t('otrisk.set.bands_help')}</p>
                            {s.bands.map((b, i) => (
                                <div key={b.key} className="flex flex-wrap items-center gap-2">
                                    <Input className="w-48" aria-label={t('otrisk.set.band_name')} value={txt(b.name)} disabled={!writer}
                                        onChange={(e) => setS({ ...s, bands: s.bands.map((x, j) => (j === i ? { ...x, name: put(x.name, e.target.value) } : x)) })} />
                                    <Label htmlFor={`bmax-${i}`} className="text-xs">{t('otrisk.set.up_to')}</Label>
                                    <Input id={`bmax-${i}`} type="number" min={1} max={25} className="w-20" value={b.max} disabled={!writer || i === s.bands.length - 1}
                                        onChange={(e) => setS({ ...s, bands: s.bands.map((x, j) => (j === i ? { ...x, max: Number(e.target.value) } : x)) })} />
                                </div>
                            ))}
                            <div className="flex flex-wrap items-center gap-4">
                                <Label htmlFor="tol">{t('otrisk.set.tolerable')}</Label>
                                <Input id="tol" type="number" min={1} max={25} className="w-20" value={s.tolerable} disabled={!writer} onChange={(e) => setS({ ...s, tolerable: Number(e.target.value) })} />
                                <Label htmlFor="rev">{t('otrisk.set.review_months')}</Label>
                                <Input id="rev" type="number" min={1} max={60} className="w-20" value={s.review_months} disabled={!writer} onChange={(e) => setS({ ...s, review_months: Number(e.target.value) })} />
                            </div>
                        </section>
                        {writer && <Button type="submit" disabled={save.isPending}>{t('common.save')}</Button>}
                    </form>
                )}
            </QueryState>
            <ThreatsSection org={org} writer={writer} threats={threats.data ?? []} impacts={s?.impacts.map((c) => ({ key: c.key, name: txt(c.name) })) ?? []} lang={lang} />
        </div>
    );
}

function ThreatsSection({ org, writer, threats, impacts, lang }: { org: number; writer: boolean; threats: Threat[]; impacts: { key: string; name: string }[]; lang: Lang }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const empty = { name: '', description: '', likelihood: 3, attacker_sl: 2, impacts: {} as Record<string, number>, countermeasures: '', detectable: true };
    const [f, setF] = useState(empty);
    const save = useMutation({
        mutationFn: () => riskApi.saveThreat(org, null, { ...f, countermeasures: f.countermeasures.split('\n').map((x) => x.trim()).filter(Boolean) }),
        onSuccess: () => { setF(empty); void qc.invalidateQueries({ queryKey: ['otrisk'] }); }, onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    return (
        <section className="space-y-2">
            <h2 className="text-base font-semibold">{t('otrisk.set.threats')}</h2>
            <p className="text-sm text-muted-foreground">{t('otrisk.set.threats_help')}</p>
            <div className="overflow-x-auto rounded-md border"><Table>
                <TableHeader><TableRow><TableHead>{t('otrisk.set.key')}</TableHead><TableHead>{t('otrisk.threat')}</TableHead><TableHead className="text-center">P</TableHead>
                    <TableHead>{t('otrisk.set.impacts')}</TableHead><TableHead className="text-center">{t('otrisk.set.attacker')}</TableHead><TableHead>FR</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>{threats.map((x) => (
                    <TableRow key={x.key}>
                        <TableCell className="font-mono text-xs">{x.key}</TableCell>
                        <TableCell className="max-w-lg text-sm">{x.name[lang] || x.name.it}<div className="text-xs text-muted-foreground">{x.description[lang] || x.description.it}</div></TableCell>
                        <TableCell className="text-center tabular-nums">{x.likelihood}</TableCell>
                        <TableCell className="text-xs">{Object.entries(x.impacts ?? {}).map(([k, v]) => `${impacts.find((c) => c.key === k)?.name ?? k} ${v}`).join(', ')}</TableCell>
                        <TableCell className="text-center tabular-nums">{x.attacker_sl}</TableCell>
                        <TableCell className="text-xs">{(x.frs ?? []).join(', ')}</TableCell>
                        <TableCell>{writer && x.custom && x.id && <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void (async () => {
                            if (!(await confirmAction({ title: t('otrisk.set.threat_delete_q'), destructive: true }))) return;
                            try { await riskApi.removeThreat(org, x.id as number); void qc.invalidateQueries({ queryKey: ['otrisk'] }); } catch (e) { showApiError(e, t('otrisk.save_failed')); }
                        })()}><Trash2 className="size-4" /></Button>}</TableCell>
                    </TableRow>
                ))}</TableBody>
            </Table></div>
            {writer && (
                <form className="grid max-w-3xl gap-2 rounded-md border p-3 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (f.name.trim()) save.mutate(); }}>
                    <h3 className="text-sm font-semibold sm:col-span-2">{t('otrisk.set.add_threat')}</h3>
                    <Input className="sm:col-span-2" placeholder={t('otrisk.set.threat_name')} aria-label={t('otrisk.set.threat_name')} value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} />
                    <Textarea className="sm:col-span-2" rows={2} placeholder={t('otrisk.scenario')} aria-label={t('otrisk.scenario')} value={f.description} onChange={(e) => setF({ ...f, description: e.target.value })} />
                    <label className="text-sm">{t('otrisk.likelihood')} <Input type="number" min={1} max={5} value={f.likelihood} onChange={(e) => setF({ ...f, likelihood: Number(e.target.value) })} /></label>
                    <label className="text-sm">{t('otrisk.set.attacker')} <Input type="number" min={1} max={4} value={f.attacker_sl} onChange={(e) => setF({ ...f, attacker_sl: Number(e.target.value) })} /></label>
                    {impacts.map((c) => (
                        <label key={c.key} className="text-sm">{c.name} <Input type="number" min={0} max={5} value={f.impacts[c.key] ?? 0}
                            onChange={(e) => { const v = Number(e.target.value); const m = { ...f.impacts }; if (v) m[c.key] = v; else delete m[c.key]; setF({ ...f, impacts: m }); }} /></label>
                    ))}
                    <Textarea className="sm:col-span-2" rows={2} placeholder={t('otrisk.set.cm_lines')} aria-label={t('otrisk.set.cm_lines')} value={f.countermeasures} onChange={(e) => setF({ ...f, countermeasures: e.target.value })} />
                    <div className="sm:col-span-2"><Button size="sm" type="submit" disabled={!f.name.trim() || save.isPending}><Plus className="mr-1 size-4" aria-hidden />{t('common.add')}</Button></div>
                </form>
            )}
        </section>
    );
}
