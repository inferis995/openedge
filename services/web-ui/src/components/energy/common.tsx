import { useTranslation } from 'react-i18next';
import { Card, CardContent } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Button } from '@/components/ui/button';
import { monthPeriod, type Period } from '@/api/energy';
import type { Site } from '@/types';
import { selectClass } from '@/lib/energyFormat';

export function Tile({ label, value, unit, hint }: { label: string; value: string; unit?: string; hint?: string }) {
    return (
        <Card>
            <CardContent className="p-4">
                <div className="text-xs text-muted-foreground">{label}</div>
                <div className="text-2xl font-semibold tabular-nums mt-1">
                    {value}
                    {unit && <span className="text-sm font-normal text-muted-foreground ml-1">{unit}</span>}
                </div>
                {hint && <div className="text-[11px] text-muted-foreground mt-0.5">{hint}</div>}
            </CardContent>
        </Card>
    );
}

/** The period and the site of a page: this month, last month or any days. */
export function PeriodPicker({ period, onPeriod, sites, siteId, onSite }: {
    period: Period;
    onPeriod: (p: Period) => void;
    sites?: Site[];
    siteId?: number;
    onSite?: (id: number) => void;
}) {
    const { t } = useTranslation();
    return (
        <div className="flex flex-wrap items-end gap-2">
            <Button variant="outline" size="sm" onClick={() => onPeriod(monthPeriod(new Date()))}>{t('energy.this_month')}</Button>
            <Button variant="outline" size="sm" onClick={() => onPeriod(monthPeriod(new Date(), -1))}>{t('energy.last_month')}</Button>
            <label className="grid gap-1 text-xs text-muted-foreground">
                {t('energy.from')}
                <Input type="date" className="h-9 w-40" value={period.from} onChange={(e) => e.target.value && onPeriod({ ...period, from: e.target.value })} />
            </label>
            <label className="grid gap-1 text-xs text-muted-foreground">
                {t('energy.to')}
                <Input type="date" className="h-9 w-40" value={period.to} onChange={(e) => e.target.value && onPeriod({ ...period, to: e.target.value })} />
            </label>
            {sites && onSite && (
                <label className="grid gap-1 text-xs text-muted-foreground">
                    {t('energy.site')}
                    <select className={selectClass} value={siteId ?? 0} onChange={(e) => onSite(Number(e.target.value))}>
                        <option value={0}>{t('energy.all_sites')}</option>
                        {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                    </select>
                </label>
            )}
        </div>
    );
}
