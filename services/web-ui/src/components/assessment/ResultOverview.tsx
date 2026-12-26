import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { assessmentApi, type Assessment, type GapRow, type Score } from '@/api/assessment';
import { Button } from '@/components/ui/button';
import { QueryState } from '@/components/ui/page-state';
import { Section } from '@/components/verticals/kit';
import { fmtPct, tx } from '@/lib/assessment';
import { ActionLine, ScoreNote } from './common';
import { splitName } from './format';
import { DomainTable, RequirementsMet, ZoneLevelsTable } from './Levels';

const HEAVIEST = 5;

/** The result as a report: the levels per requirement group, and beside them what weighs most and who is on it. */
export function ResultOverview({ org, a, score, onGaps }: { org: number; a: Assessment; score: Score; onGaps: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const gaps = useQuery({ queryKey: ['asm', 'gaps', org, a.id], queryFn: () => assessmentApi.gaps(org, a.id) });
    const rows: GapRow[] = gaps.data?.gaps ?? [];
    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-x-8 gap-y-8 xl:grid-cols-[minmax(0,1fr)_21rem]">
            <div className="min-w-0 space-y-8">
                {score.frameworks.map((f) => {
                    const name = splitName(f.name, lang);
                    return (
                        <Section key={f.key} title={name.short} description={name.rest || undefined}>
                            {score.frameworks.length > 1 && <p className="text-sm">{t('asm.fw_figures', { compliance: fmtPct(f.compliance, lang), coverage: fmtPct(f.coverage, lang) })}</p>}
                            {f.requirements && <RequirementsMet r={f.requirements} id={`requirements-${f.key}`} />}
                            {f.zones && f.zones.length > 0 ? <ZoneLevelsTable zones={f.zones} /> : <DomainTable framework={f} />}
                            <ScoreNote note={a.frameworks.find((k) => k.key === f.key)?.score_note} lang={lang} />
                        </Section>
                    );
                })}
            </div>
            <Section title={t('asm.heaviest')} className="min-w-0">
                <QueryState isLoading={gaps.isLoading} error={gaps.data ? undefined : gaps.error} onRetry={() => void gaps.refetch()}>
                    {rows.length === 0 ? <p className="text-sm text-muted-foreground">{t('asm.no_gaps')}</p> : (
                        <>
                            <ol className="divide-y rounded-lg border bg-card">{rows.slice(0, HEAVIEST).map((g) => (
                                <li key={g.key} className="space-y-1 px-4 py-3 text-sm">
                                    <p className="line-clamp-3">{tx(g.text, lang)}</p>
                                    <p className="text-xs text-muted-foreground">{t('asm.risk_line', { risk: fmtPct(g.risk, lang), level: t(`asm.level.${g.level}`) })}{g.zone && `, ${g.zone}`}</p>
                                    <ActionLine action={g.action} className="block text-xs" />
                                </li>
                            ))}</ol>
                            <div className="flex flex-wrap gap-2">
                                <Button size="sm" variant="outline" onClick={onGaps}>{t('asm.all_gaps', { count: rows.length })}</Button>
                                <Button size="sm" variant="ghost" asChild><Link to={`/assessments/actions?assessment=${a.id}`}>{t('asm.nav.actions')}</Link></Button>
                            </div>
                        </>
                    )}
                </QueryState>
            </Section>
        </div>
    );
}
