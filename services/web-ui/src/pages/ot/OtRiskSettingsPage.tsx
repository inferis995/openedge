import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { riskApi, type HeatCell, type Level, type Scales, type Text } from '@/api/otIdsRisk';
import { RiskMatrix } from '@/components/ot/risk/RiskMatrix';
import { ThreatCatalog } from '@/components/ot/risk/ThreatCatalog';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { Section } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { HEAT_CLASS, level4 } from '@/lib/otIdsRisk';
import { cn } from '@/lib/utils';

type Lang = 'it' | 'en';

/** The five levels of a scale: number, name, what it means here. */
function LevelRows({ of, levels, disabled, lang, onChange }: { of: string; levels: Level[]; disabled: boolean; lang: Lang; onChange: (i: number, l: Level) => void }) {
    const { t } = useTranslation();
    const txt = (x: Text) => x[lang] || x.it;
    return (
        <div className="space-y-2 max-sm:space-y-5">
            <div aria-hidden className="grid grid-cols-[1.5rem_12rem_minmax(0,1fr)] gap-2 text-xs font-medium text-muted-foreground max-sm:hidden">
                <span /><span>{t('otrisk.set.level_name')}</span><span>{t('otrisk.set.description')}</span>
            </div>
            {levels.map((l, i) => (
                <div key={l.level} className="grid grid-cols-[1.5rem_minmax(0,1fr)] items-center gap-2 sm:grid-cols-[1.5rem_12rem_minmax(0,1fr)]">
                    <span className="font-semibold">{l.level}</span>
                    <Input aria-label={`${of} ${l.level}`} value={txt(l.name)} disabled={disabled} onChange={(e) => onChange(i, { ...l, name: { ...l.name, [lang]: e.target.value } })} />
                    {/* One line where there is room, as many as it takes on a phone. */}
                    <Textarea rows={1} className="min-h-9 resize-none py-1.5 field-sizing-content max-sm:col-start-2" aria-label={`${of} ${l.level} ${t('otrisk.set.description')}`} value={txt(l.description)} disabled={disabled}
                        onChange={(e) => onChange(i, { ...l, description: { ...l.description, [lang]: e.target.value.replace(/\n/g, ' ') } })} />
                </div>
            ))}
        </div>
    );
}

/**
 * Impostazioni › Moduli › Analisi del rischio OT: the organization's
 * likelihood and impact scales in its own words, the bands of the score and
 * the tolerable level with the matrix they make, the review period; the
 * threat catalog and the organization's own threats.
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
    const blank = useMemo((): HeatCell[][] => [5, 4, 3, 2, 1].map((l) => [1, 2, 3, 4, 5].map((i) => ({ likelihood: l, impact: i, score: l * i, band: '', count: 0, risks: [] }))), []);
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const txt = (x: Text) => x[lang] || x.it;
    const swap = (levels: Level[], i: number, l: Level) => levels.map((x, j) => (j === i ? l : x));
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('otrisk.set.title')} description={t('otrisk.set.help')} secondaryActions={<OrgPicker />} />
            <QueryState skeleton="form" isLoading={scales.isLoading} error={s ? undefined : scales.error} onRetry={() => void scales.refetch()}>
                {s && (
                    <form className="space-y-6" onSubmit={(e) => { e.preventDefault(); save.mutate(s); }}>
                        <Section title={t('otrisk.set.scales')} description={t('otrisk.set.scales_help')}>
                            <Tabs defaultValue="likelihood" className="rounded-lg border bg-card">
                                <TabsList className="px-2">
                                    <TabsTrigger value="likelihood">{t('otrisk.likelihood')}</TabsTrigger>
                                    {s.impacts.map((c) => <TabsTrigger key={c.key} value={c.key}>{txt(c.name)}</TabsTrigger>)}
                                </TabsList>
                                <TabsContent value="likelihood" className="mt-0 p-4">
                                    <LevelRows of={t('otrisk.likelihood')} levels={s.likelihood} disabled={!writer} lang={lang} onChange={(i, l) => setS({ ...s, likelihood: swap(s.likelihood, i, l) })} />
                                </TabsContent>
                                {s.impacts.map((c, ci) => (
                                    <TabsContent key={c.key} value={c.key} className="mt-0 p-4">
                                        <LevelRows of={txt(c.name)} levels={c.levels} disabled={!writer} lang={lang}
                                            onChange={(i, l) => setS({ ...s, impacts: s.impacts.map((x, j) => (j !== ci ? x : { ...x, levels: swap(x.levels, i, l) })) })} />
                                    </TabsContent>
                                ))}
                            </Tabs>
                        </Section>
                        <Section title={t('otrisk.set.bands')} description={t('otrisk.set.bands_help')}>
                            <div className="grid gap-x-10 gap-y-6 rounded-lg border bg-card p-4 lg:grid-cols-2">
                                <div className="space-y-6">
                                    <div className="space-y-2">
                                        <div aria-hidden className="grid grid-cols-[1.25rem_minmax(0,1fr)_5rem_5rem] gap-2 text-xs font-medium text-muted-foreground">
                                            <span /><span>{t('otrisk.set.band_name')}</span><span className="text-right">{t('otrisk.set.from')}</span><span>{t('otrisk.set.up_to')}</span>
                                        </div>
                                        {s.bands.map((b, i) => (
                                            <div key={b.key} className="grid grid-cols-[1.25rem_minmax(0,1fr)_5rem_5rem] items-center gap-2">
                                                <span aria-hidden className={cn('size-4 rounded-[2px] border', HEAT_CLASS[level4(s, b.max)])} />
                                                <Input aria-label={t('otrisk.set.band_name')} value={txt(b.name)} disabled={!writer}
                                                    onChange={(e) => setS({ ...s, bands: s.bands.map((x, j) => (j === i ? { ...x, name: { ...x.name, [lang]: e.target.value } } : x)) })} />
                                                <span className="text-right text-sm text-muted-foreground">{i === 0 ? 1 : s.bands[i - 1].max + 1}</span>
                                                <Input aria-label={`${txt(b.name)} ${t('otrisk.set.up_to')}`} type="number" min={1} max={25} value={b.max} disabled={!writer || i === s.bands.length - 1}
                                                    onChange={(e) => setS({ ...s, bands: s.bands.map((x, j) => (j === i ? { ...x, max: Number(e.target.value) } : x)) })} />
                                            </div>
                                        ))}
                                    </div>
                                    <div className="grid gap-4 border-t pt-5 sm:grid-cols-2">
                                        <Field label={t('otrisk.set.tolerable')} htmlFor="tol" hint={t('otrisk.set.tolerable_help')}>
                                            <Input id="tol" type="number" min={1} max={25} className="w-24" value={s.tolerable} disabled={!writer} onChange={(e) => setS({ ...s, tolerable: Number(e.target.value) })} /></Field>
                                        <Field label={t('otrisk.set.review_months')} htmlFor="rev" hint={t('otrisk.set.review_help')}>
                                            <div className="flex items-center gap-2 text-sm"><Input id="rev" type="number" min={1} max={60} className="w-24" value={s.review_months} disabled={!writer} onChange={(e) => setS({ ...s, review_months: Number(e.target.value) })} />
                                                <span className="text-muted-foreground">{t('otrisk.set.months')}</span></div></Field>
                                    </div>
                                </div>
                                <RiskMatrix view="residual" cells={blank} scales={s} title={t('otrisk.set.preview')} picked={null} onPick={() => { /* an example: there is nothing in the cells */ }} />
                            </div>
                        </Section>
                        {writer && <div className="flex flex-wrap items-center justify-end gap-2">
                            {draft && <Button type="button" variant="outline" onClick={() => setS(null)}>{t('common.cancel')}</Button>}
                            <Button type="submit" disabled={!draft || save.isPending}>{t('otrisk.set.save')}</Button>
                        </div>}
                    </form>
                )}
            </QueryState>
            {s && <QueryState isLoading={threats.isLoading} error={threats.data ? undefined : threats.error} onRetry={() => void threats.refetch()}>
                <ThreatCatalog org={org} writer={writer} threats={threats.data ?? []} scales={s} lang={lang} />
            </QueryState>}
        </div>
    );
}
