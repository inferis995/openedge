import { useTranslation } from 'react-i18next';
import { cn } from '@/lib/utils';
import { readPen } from './chart/reading';
import type { ChartPen, ChartSpec } from './chart/scene';
import type { Stage } from './chart/stage';
import { useStage } from './chart/useStage';

/** A pen's value where the cursor is, or the last one. */
export function LiveValue({ pen, stage, spec }: { pen: ChartPen; stage: Stage; spec: ChartSpec }) {
    const { t } = useTranslation();
    useStage(stage);
    const r = readPen(stage, pen, stage.cursor?.at ?? null, spec, t);
    return (
        <span title={r.note}>
            <span className={cn(r.note === t('trendPage.read_uncertain') && 'underline decoration-dotted underline-offset-4')}>{r.text}</span>
            {r.unit && <span className="font-normal text-muted-foreground"> {r.unit}</span>}
            {r.other !== undefined && <span className="block text-xs font-normal text-muted-foreground" title={t('trendPage.other_period')}>{r.other}</span>}
        </span>
    );
}
