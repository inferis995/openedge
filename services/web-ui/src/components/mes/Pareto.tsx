// The Pareto of the stops as a ranked table: what weighs most first, with a
// bar as long as its time. The rows that make the first 80 % stand out.
import { useTranslation } from 'react-i18next';

import type { ParetoBar } from '@/api/mes';
import { formatDuration } from '@/lib/mes';
import { fmtNum, pct } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';

const FEW = 80;

export function Pareto({ bars, label, by }: { bars: ParetoBar[]; label: (b: ParetoBar) => string; by: string }) {
    const { t } = useTranslation();
    const longest = Math.max(1, ...bars.map((b) => b.seconds));
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    <TableHead>{by}</TableHead>
                    <TableHead className="w-2/5 max-sm:hidden" aria-hidden />
                    <TableHead className="text-right">{t('mes.downtime.duration')}</TableHead>
                    <TableHead className="text-right">{t('mes.downtime.stops')}</TableHead>
                    <TableHead className="text-right">{t('vx.downtime.share')}</TableHead>
                    <TableHead className="text-right">{t('vx.downtime.cumulative')}</TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {bars.map((b, i) => {
                    const matters = i === 0 || bars[i - 1].cumulative < FEW;
                    return (
                        <TableRow key={b.key}>
                            <TableCell className={cn(matters && 'font-medium')}>{label(b)}</TableCell>
                            <TableCell aria-hidden data-label="" className="max-sm:!block">
                                <div className={cn('h-4 min-w-0.5 rounded-[2px]', matters ? 'bg-chart-1' : 'bg-signal-neutral/60')} style={{ width: `${(b.seconds / longest) * 100}%` }} />
                            </TableCell>
                            <TableCell className={cn('whitespace-nowrap text-right', matters && 'font-medium')}>{formatDuration(b.seconds)}</TableCell>
                            <TableCell className="text-right">{fmtNum(b.count)}</TableCell>
                            <TableCell className="whitespace-nowrap text-right">{pct(b.share)} %</TableCell>
                            <TableCell className="whitespace-nowrap text-right text-muted-foreground">{pct(b.cumulative)} %</TableCell>
                        </TableRow>
                    );
                })}
            </TableBody>
        </Table>
    );
}
