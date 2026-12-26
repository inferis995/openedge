import { useTranslation } from 'react-i18next';
import type { ProcessValue } from '@/api/mes';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { fmtNum } from '@/lib/mesFormat';

/** The process while an order ran: each tag's minimum, mean and maximum. `order` adds whose they are. */
export function ProcessValues({ rows }: { rows: (ProcessValue & { order?: string })[] }) {
    const { t } = useTranslation();
    const orders = rows.some((p) => p.order);
    return (
        <Table>
            <TableHeader>
                <TableRow>
                    {orders && <TableHead>{t('mes.trace.order')}</TableHead>}
                    <TableHead>{t('vx.orders.tag')}</TableHead>
                    <TableHead className="text-right">{t('vx.orders.min')}</TableHead>
                    <TableHead className="text-right">{t('vx.orders.avg')}</TableHead>
                    <TableHead className="text-right">{t('vx.orders.max')}</TableHead>
                    <TableHead className="text-right">{t('vx.orders.samples')}</TableHead>
                </TableRow>
            </TableHeader>
            <TableBody>
                {rows.map((p) => (
                    <TableRow key={`${p.order ?? ''}${p.tag_id}`}>
                        {orders && <TableCell className="whitespace-nowrap">{p.order}</TableCell>}
                        <TableCell><span>{p.alias}{p.unit && <span className="text-muted-foreground"> ({p.unit})</span>}</span></TableCell>
                        <TableCell className="text-right">{fmtNum(p.min, 2)}</TableCell>
                        <TableCell className="text-right font-medium">{fmtNum(p.avg, 2)}</TableCell>
                        <TableCell className="text-right">{fmtNum(p.max, 2)}</TableCell>
                        <TableCell className="text-right text-muted-foreground">{fmtNum(p.samples)}</TableCell>
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
}
