// The security level (SL-T) each zone's risks call for, IEC 62443-3-2
// (docs/modules/OT_RISK.md): a proposal, taken with one button.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { ShieldCheck } from '@/components/icons';
import { riskApi, type ZoneSL } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';

const none = <span className="text-muted-foreground">–</span>;

function Verdict({ z }: { z: ZoneSL }) {
    const { t } = useTranslation();
    const word = t(`otrisk.sl_status.${z.status}`);
    if (z.status === 'raise') return <StatusBadge tone="warning">{word}</StatusBadge>;
    return <span className={z.status === 'no_risks' ? 'text-muted-foreground' : undefined}>{word}</span>;
}

export function ZoneLevels({ org, writer, lang }: { org: number; writer: boolean; lang: string }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const sl = useQuery({ queryKey: ['otrisk', 'sl', org, lang], queryFn: () => riskApi.sl(org, lang) });
    const apply = useMutation({
        mutationFn: (zone: number) => riskApi.applySL(org, zone),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['otrisk'] }); void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('otrisk.sl_applied')); },
        onError: (e) => showApiError(e, t('otrisk.save_failed')),
    });
    const rows = sl.data ?? [];
    return (
        <div className="space-y-4">
            <div className="flex max-w-[90ch] items-start gap-1 text-sm text-muted-foreground"><p>{t('otrisk.sl_help')}</p><InfoTip className="-mt-0.5">{t('otrisk.sl_rule')}</InfoTip></div>
            <QueryState isLoading={sl.isLoading} error={sl.data ? undefined : sl.error} onRetry={() => void sl.refetch()}>
                {rows.length === 0 ? (
                    <div className="rounded-lg border bg-card"><EmptyState icon={ShieldCheck} title={t('otids.no_zones')} description={t('otrisk.no_zones_help')}
                        action={<Button variant="outline" asChild><Link to="/ot/zones">{t('otids.to_zones')}</Link></Button>} /></div>
                ) : (
                    <div className="overflow-hidden rounded-lg border bg-card"><Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('otrisk.zone')}</TableHead><TableHead className="text-right">{t('otrisk.sl_current')}</TableHead><TableHead className="text-right">{t('otrisk.sl_suggested')}</TableHead>
                            <TableHead>{t('otrisk.sl_outcome')}</TableHead><TableHead>{t('otrisk.sl_driver')}</TableHead>{writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((z) => (
                            <TableRow key={z.zone_id}>
                                <TableCell className="font-medium">{z.zone_name}</TableCell>
                                <TableCell className="text-right">{z.current || none}</TableCell>
                                <TableCell className="text-right font-semibold">{z.risks ? z.suggested : none}</TableCell>
                                <TableCell><Verdict z={z} /></TableCell>
                                <TableCell>{z.risks ? (
                                    <div className="inline-flex items-center gap-1"><span>{z.driver}</span>
                                        <InfoTip label={t('otrisk.sl_why')}><ul className="space-y-2">{z.explanation.map((x) => <li key={x}>{x}</li>)}</ul></InfoTip></div>
                                ) : none}</TableCell>
                                {writer && <TableCell className={cn('text-right', !(z.risks > 0 && z.suggested !== z.current) && 'max-sm:hidden!')}>{z.risks > 0 && z.suggested !== z.current &&
                                    <Button size="sm" variant="outline" onClick={() => apply.mutate(z.zone_id)} disabled={apply.isPending}>{t('otrisk.sl_apply', { sl: z.suggested })}</Button>}</TableCell>}
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                )}
            </QueryState>
        </div>
    );
}
