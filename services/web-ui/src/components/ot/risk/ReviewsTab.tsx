// The register over its reviews (docs/modules/OT_RISK.md): each review freezes
// the sums, so that one sees whether the treatment lowers the risk.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { riskApi } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtDay, fmtNum } from '@/lib/mesFormat';

export function ReviewsTab({ org, writer }: { org: number; writer: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [title, setTitle] = useState('');
    const data = useQuery({ queryKey: ['otrisk', 'reviews', org], queryFn: () => riskApi.reviews(org) });
    const create = useMutation({
        mutationFn: () => riskApi.createReview(org, title),
        onSuccess: () => { setTitle(''); void qc.invalidateQueries({ queryKey: ['otrisk'] }); showApiSuccess(t('otrisk.review_made')); },
        onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    // The newest on top, like every log: today's register first.
    const points = [
        ...(data.data ? [{ key: 'now', label: t('otrisk.now'), date: '', s: data.data.current }] : []),
        ...[...(data.data?.reviews ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at)).map((r) => ({ key: String(r.id), label: r.title || t('otrisk.review'), date: r.created_at, s: r.summary })),
    ];
    const max = Math.max(1, ...points.map((p) => p.s.inherent_total));
    const bar = (v: number) => ({ width: `${(100 * v) / max}%` });
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
                <p className="max-w-[72ch] text-sm text-muted-foreground">{t('otrisk.trend_help')}</p>
                {writer && (
                    <form className="flex flex-wrap gap-2 max-sm:w-full" onSubmit={(e) => { e.preventDefault(); create.mutate(); }}>
                        <Input className="w-64 max-sm:w-full" placeholder={t('otrisk.review_title')} aria-label={t('otrisk.review_title')} value={title} onChange={(e) => setTitle(e.target.value)} />
                        <Button variant="outline" type="submit" disabled={create.isPending}>{t('otrisk.make_review')}</Button>
                    </form>
                )}
            </div>
            <QueryState isLoading={data.isLoading} error={data.data ? undefined : data.error} onRetry={() => void data.refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card"><Table>
                    <TableHeader><TableRow>
                        <TableHead>{t('otrisk.review')}</TableHead><TableHead className="text-right">{t('otrisk.kpi.risks')}</TableHead>
                        <TableHead className="text-right"><span aria-hidden className="mr-1.5 inline-block size-2.5 rounded-[2px] bg-chart-1/35" />{t('otrisk.inherent_total')}</TableHead>
                        <TableHead className="text-right"><span aria-hidden className="mr-1.5 inline-block size-2.5 rounded-[2px] bg-chart-1" />{t('otrisk.residual_total')}</TableHead>
                        <TableHead className="w-[30%] max-sm:hidden"><span className="sr-only">{t('otrisk.tab.trend')}</span></TableHead>
                        <TableHead className="text-right">{t('otrisk.above_line')}</TableHead>
                    </TableRow></TableHeader>
                    <TableBody>{points.map((p) => (
                        <TableRow key={p.key}>
                            <TableCell><div><span className="font-medium">{p.label}</span>{p.date && <span className="block text-xs text-muted-foreground">{fmtDay(p.date)}</span>}</div></TableCell>
                            <TableCell className="text-right">{fmtNum(p.s.risks)}</TableCell>
                            <TableCell className="text-right">{fmtNum(p.s.inherent_total)}</TableCell>
                            <TableCell className="text-right font-semibold">{fmtNum(p.s.residual_total)}</TableCell>
                            <TableCell className="max-sm:hidden!"><div className="space-y-1" aria-hidden>
                                <div className="h-2 rounded-[2px] bg-chart-1/35" style={bar(p.s.inherent_total)} />
                                <div className="h-2 rounded-[2px] bg-chart-1" style={bar(p.s.residual_total)} />
                            </div></TableCell>
                            <TableCell className="text-right">{fmtNum(p.s.above_tolerable)}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table></div>
            </QueryState>
        </div>
    );
}
