import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { assessmentApi, type Assessment, type Delta } from '@/api/assessment';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { fmtPct, tx } from '@/lib/assessment';
import { cn } from '@/lib/utils';
import { LevelBar } from './Levels';

type Changed = Delta['improved'][number];

function ChangedAnswers({ title, rows }: { title: string; rows: Changed[] }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const word = (v: string) => t(`asm.value.${v || 'none'}`);
    return (
        <Section title={title}>
            <div className="overflow-hidden rounded-lg border bg-card">
                <Table>
                    <TableHeader><TableRow><TableHead>{t('asm.question')}</TableHead><TableHead className="w-40">{t('asm.delta.before_short')}</TableHead><TableHead className="w-40">{t('asm.delta.after')}</TableHead></TableRow></TableHeader>
                    <TableBody>{rows.map((x) => (
                        <TableRow key={x.framework + x.question_id + (x.zone ?? '')}>
                            <TableCell className="max-sm:block! max-sm:text-left! max-sm:before:hidden">{tx(x.text, lang)}<span className="block text-xs text-muted-foreground">{[x.question_id, x.zone].filter(Boolean).join(', ')}</span></TableCell>
                            <TableCell className="text-muted-foreground">{word(x.before)}</TableCell>
                            {/* A maturity can move without the word changing: then the levels say by how much. */}
                            <TableCell className="font-medium">{word(x.after)}{x.before === x.after && t('asm.delta.levels', { count: Math.round(Math.abs(x.change) * 5), sign: x.change > 0 ? '+' : '−' })}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table>
            </div>
        </Section>
    );
}

/** What changed since the assessment this one re-does. */
export function DeltaTab({ org, a }: { org: number; a: Assessment }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const q = useQuery({ queryKey: ['asm', 'delta', org, a.id], queryFn: () => assessmentApi.delta(org, a.id) });
    const d = q.data;
    const sign = (v: number | null | undefined) => (v == null ? '–' : `${v > 0 ? '+' : ''}${fmtPct(v, lang)}`);
    // The server sends null for a list with nothing in it.
    const domains = d?.domains ?? [];
    const improved = d?.improved ?? [];
    const worsened = d?.worsened ?? [];
    return (
        <QueryState isLoading={q.isLoading} error={d ? undefined : q.error} onRetry={() => void q.refetch()}>
            {d && (
                <div className="space-y-6">
                    <KpiGrid className="md:grid-cols-2 lg:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('asm.delta.before', { number: d.previous_number })} value={fmtPct(d.before, lang)} unit={d.before == null ? undefined : '%'} />
                        <KpiTile label={t('asm.delta.after')} value={fmtPct(d.after, lang)} unit={d.after == null ? undefined : '%'} />
                        <KpiTile label={t('asm.delta.change')} value={sign(d.change)} unit={d.change == null ? undefined : t('asm.delta.points')} tone={d.change != null && d.change < 0 ? 'warning' : undefined} />
                        <KpiTile label={t('asm.delta.gaps')} value={d.gaps_after} period={t('asm.delta.gaps_before', { count: d.gaps_before })} />
                    </KpiGrid>
                    {domains.length > 0 && <Section title={t('asm.delta.by_domain')}>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('asm.domain')}</TableHead><TableHead className="w-[30%] max-sm:hidden" aria-label={t('asm.kpi.compliance')} /><TableHead className="text-right">{t('asm.delta.before_pct')}</TableHead>
                                    <TableHead className="text-right">{t('asm.delta.after_pct')}</TableHead><TableHead className="text-right">{t('asm.delta.change')}</TableHead></TableRow></TableHeader>
                                <TableBody>{domains.map((x) => (
                                    <TableRow key={x.framework + x.domain}>
                                        <TableCell>{tx(x.name, lang)}</TableCell>
                                        <TableCell className="max-sm:hidden!"><LevelBar value={x.after} notch={x.before} /></TableCell>
                                        <TableCell className="text-right text-muted-foreground">{fmtPct(x.before, lang)}</TableCell><TableCell className="text-right font-semibold">{fmtPct(x.after, lang)}</TableCell>
                                        <TableCell className={cn('text-right', x.change != null && x.change < 0 && 'font-medium text-status-warning')}>{sign(x.change)}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table>
                        </div>
                        <p className="text-xs text-muted-foreground max-sm:hidden">{t('asm.delta.notch')}</p>
                    </Section>}
                    {improved.length > 0 && <ChangedAnswers title={t('asm.delta.improved', { count: improved.length })} rows={improved} />}
                    {worsened.length > 0 && <ChangedAnswers title={t('asm.delta.worsened', { count: worsened.length })} rows={worsened} />}
                </div>
            )}
        </QueryState>
    );
}
