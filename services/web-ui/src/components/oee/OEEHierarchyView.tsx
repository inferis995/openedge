import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Network } from '@/components/icons';

import { oeeApi, OEEHierarchyNode, OEESource } from '@/api/dashboard';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { Factor, oeeTone, Pct } from './shared';

// Site, area, profile, each with the OEE of what is under it. Read only: the
// structure is edited in the Sites and Areas pages.

interface Line { node: OEEHierarchyNode; depth: number }

const flatten = (node: OEEHierarchyNode, depth = 0): Line[] =>
    [{ node, depth }, ...(node.children ?? []).flatMap((c) => flatten(c, depth + 1))];

const FACTORS = ['availability', 'performance', 'quality'] as const;

/** The average of factors nobody measures is not a measure: the server sends 100 for it. */
const sourceOf = (node: OEEHierarchyNode, f: typeof FACTORS[number]): OEESource => {
    const own = node.snapshot[`${f}_source`];
    const below = node.children ?? [];
    return own !== 'none' && below.length > 0 && below.every((c) => sourceOf(c, f) === 'none') ? 'none' : own;
};

export const OEEHierarchyView = () => {
    const { t } = useTranslation();
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['oee-hierarchy'],
        queryFn: oeeApi.hierarchy,
        refetchInterval: 60_000,
    });

    if (isLoading) return <PageSkeleton variant="table" rows={4} />;
    if (error && !data) return <ErrorState error={error} onRetry={() => void refetch()} />;
    if (!data || ((data.sites?.length ?? 0) === 0 && !data.unassigned)) {
        return <Card><EmptyState icon={Network} title={t('oee.hierarchy_empty_title')} description={t('oee.hierarchy_empty')} /></Card>;
    }
    const lines = [
        ...(data.sites ?? []).flatMap((s) => flatten(s)),
        ...(data.unassigned ? flatten({ ...data.unassigned, name: t('oee.hierarchy_unassigned') }) : []),
    ];

    return (
        <Card className="overflow-hidden">
            <div className="max-sm:hidden">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('oee.hierarchy_place')}</TableHead>
                            <TableHead className="text-right">OEE</TableHead>
                            <TableHead className="w-[28%] max-sm:hidden" aria-hidden />
                            {FACTORS.map((f) => <TableHead key={f} className="text-right">{t(`oee.${f}`)}</TableHead>)}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {lines.map(({ node, depth }, i) => {
                            const s = node.snapshot;
                            return (
                                <TableRow key={`${i}-${node.node_type}-${node.id}`}>
                                    <TableCell className={depth === 0 ? 'font-semibold' : depth === 1 ? 'font-medium' : undefined}>
                                        <span style={{ paddingLeft: depth * 20 }}>{node.name}</span>
                                    </TableCell>
                                    {s.unplanned ? (
                                        <TableCell colSpan={5} className="text-muted-foreground">{t('dashboardPage.off_shift')}</TableCell>
                                    ) : (
                                        <>
                                            <TableCell className={cn('whitespace-nowrap text-right font-semibold', depth === 0 && 'text-lg')}><Pct value={s.oee} digits={1} /></TableCell>
                                            <TableCell className="max-sm:hidden"><RangeBar value={s.oee} target={s.target || undefined} tone={oeeTone(s.oee, s.target)} label={`OEE ${node.name}`} /></TableCell>
                                            {FACTORS.map((f) => (
                                                <TableCell key={f} className="text-right"><Factor value={s[f]} source={sourceOf(node, f)} /></TableCell>
                                            ))}
                                        </>
                                    )}
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </div>
            <ul className="divide-y sm:hidden">
                {lines.map(({ node, depth }, i) => {
                    const s = node.snapshot;
                    return (
                        <li key={`${i}-${node.node_type}-${node.id}`} className="space-y-2 py-3 pr-4" style={{ paddingLeft: 16 + depth * 14 }}>
                            <div className={cn('flex items-baseline justify-between gap-3', depth === 0 && 'text-lg')}>
                                <span className={cn('min-w-0', depth === 0 ? 'font-semibold' : 'font-medium')}>{node.name}</span>
                                {s.unplanned
                                    ? <span className="text-sm text-muted-foreground">{t('dashboardPage.off_shift')}</span>
                                    : <span className="font-semibold"><Pct value={s.oee} digits={1} /></span>}
                            </div>
                            {!s.unplanned && (
                                <>
                                    <RangeBar value={s.oee} target={s.target || undefined} tone={oeeTone(s.oee, s.target)} />
                                    <dl className="grid grid-cols-3 gap-2 text-sm">
                                        {FACTORS.map((f) => (
                                            <div key={f}>
                                                <dt className="text-xs text-muted-foreground">{t(`oee.${f}`)}</dt>
                                                <dd><Factor value={s[f]} source={sourceOf(node, f)} /></dd>
                                            </div>
                                        ))}
                                    </dl>
                                </>
                            )}
                        </li>
                    );
                })}
            </ul>
        </Card>
    );
};
