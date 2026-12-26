import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { HistoryReport } from '@/api/history';
import { Button } from '@/components/ui/button';
import { ColumnVisibilityMenu } from '@/components/ui/data-table';
import { InfoTip } from '@/components/verticals/kit';
import { copyText } from '@/lib/copyText';
import { statistic, toTabs } from '@/lib/historyAnalysis';
import { formatInstant } from '@/lib/historyFormat';
import type { StatFigures } from './useStatFigures';

/** Which figures the statistics have, what they mean, and the table for a spreadsheet. */
export function StatsTools({ report, tz, figures: { shown, choice } }: { report: HistoryReport; tz: string; figures: StatFigures }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const hours = t('historyTools.analysis.hours');
    const copy = async () => {
        const head = [t('historyTools.analysis.tag'), t('historyTools.analysis.unit'),
            ...shown.flatMap((id) => [t(`historyTools.analysis.stat.${id}.name`), ...(id === 'min' || id === 'max' ? [t(`historyTools.analysis.${id}_at`)] : [])])];
        const rows = report.tags.map((a) => [a.name, a.unit, ...shown.flatMap((id) => {
            const c = statistic(id, a, lang, hours);
            return id === 'min' || id === 'max' ? [c.text, formatInstant(c.at, tz, lang, 'second')] : [c.text];
        })]);
        if (await copyText(toTabs([head, ...rows]))) toast.success(t('historyTools.analysis.copied'));
        else toast.error(t('historyTools.analysis.not_copied'));
    };
    return (
        <>
            <InfoTip label={t('historyTools.analysis.meaning')} className="size-9 max-sm:size-11">
                <dl className="grid gap-2">
                    {shown.map((id) => (
                        <div key={id}>
                            <dt className="font-medium">{t(`historyTools.analysis.stat.${id}.name`)}</dt>
                            <dd className="text-muted-foreground">{t(`historyTools.analysis.stat.${id}.help`)}</dd>
                        </div>
                    ))}
                </dl>
            </InfoTip>
            <ColumnVisibilityMenu {...choice} />
            <Button variant="outline" onClick={() => void copy()}>{t('historyTools.analysis.copy')}</Button>
        </>
    );
}
