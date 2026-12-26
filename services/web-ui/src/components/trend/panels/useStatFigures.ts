import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis } from '@/api/history';
import { useColumnVisibility } from '@/hooks/useDataTable';
import { STATISTICS, usefulStatistics } from '@/lib/historyAnalysis';

export type StatFigures = ReturnType<typeof useStatFigures>;

/** The figures that say something about these tags, and those among them that are not hidden. */
export function useStatFigures(tags: HistoryAnalysis[]) {
    const { t, i18n } = useTranslation();
    const useful = usefulStatistics(tags, i18n.language);
    const all = useColumnVisibility('history-statistics', STATISTICS.map((id) => ({ id, label: t(`historyTools.analysis.stat.${id}.name`) })));
    return {
        shown: useful.filter((id) => all.isVisible(id)),
        choice: { ...all, columns: all.columns.filter((c) => (useful as string[]).includes(c.id)) },
    };
}
