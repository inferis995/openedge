import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { HistoryAnalysis } from '@/api/history';
import { saveBlob } from '@/lib/download';
import { serverNow } from '@/lib/serverClock';
import { formatInstant, formatWindow, zoneOf } from '@/lib/trendFormat';
import { toWall } from '@/lib/trendPeriod';
import type { ChartSpec } from './chart/scene';
import type { Stage } from './chart/stage';
import type { Mark } from './chart/types';
import { drawPicture, printPicture, toBlob } from './picture';

/** The chart as a picture to keep, or on paper. */
export function usePicture({ spec, stage, marks, stats, title, paths }: {
    spec: ChartSpec; stage: Stage; marks: Mark[]; stats: () => Promise<ReadonlyMap<number, HistoryAnalysis> | undefined>; title: string; paths: (id: number) => string;
}) {
    const { t } = useTranslation();
    const { tz, lang } = spec;
    /** Its figures are waited for: a picture is looked at when there is nobody left to ask. */
    const draw = async () => {
        const waiting = toast.loading(t('trendPage.picture_making'));
        const figures = await stats().finally(() => toast.dismiss(waiting));
        const { from, to } = stage.window;
        const { under } = stage;
        const compared = under ? `, ${t('trendPage.compared_with', { time: formatWindow(under(from), under(to), tz, lang) })}` : '';
        return drawPicture(spec, stage, marks.filter(m => m.kind === 'note' && m.to !== null).map(m => ({ from: m.from, to: m.to ?? m.from })), figures, {
            title, paths, subtitle: `${formatWindow(from, to, tz, lang)}, ${tz} (${zoneOf(to, tz, lang)})${compared}`,
            made: t('trendPage.made_at', { time: formatInstant(serverNow(), tz, lang, 'minute') }),
            columns: { min: t('trendPage.col_min'), average: t('trendPage.col_average'), max: t('trendPage.col_max') },
        });
    };
    const failed = () => { toast.error(t('trendPage.picture_failed')); };
    return {
        save: async () => {
            try {
                const { year, month, day, hour, minute } = toWall(stage.window.to, tz);
                const until = [year, month, day, hour, minute].map(n => String(n).padStart(2, '0')).join('-');
                saveBlob(await toBlob(await draw()), `${title.replace(/[^\p{L}\p{N}]+/gu, '-').toLowerCase()}-${until}.png`);
            } catch { failed(); }
        },
        print: async () => { try { printPicture(await draw(), title); } catch { failed(); } },
    };
}
