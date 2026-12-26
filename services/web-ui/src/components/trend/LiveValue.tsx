import { useTranslation } from 'react-i18next';
import { NONE } from '@/lib/trendFormat';
import { cn } from '@/lib/utils';
import { readPen } from './chart/reading';
import type { ChartPen, ChartSpec, Scene } from './chart/scene';
import type { Stage } from './chart/stage';
import { useStage } from './chart/useStage';
import { drawnScale, scaleText } from './penFigures';

/** A pen's value where the cursor is, or the last one. */
export function LiveValue({ pen, stage, spec }: { pen: ChartPen; stage: Stage; spec: ChartSpec }) {
    const { t } = useTranslation();
    useStage(stage);
    const r = readPen(stage, pen, stage.cursor?.at ?? null, spec, t);
    return (
        <span title={r.note}>
            <span className={cn(r.text === NONE && 'font-normal text-muted-foreground', r.note === t('trendPage.read_uncertain') && 'underline decoration-dotted underline-offset-4')}>{r.text}</span>
            {r.unit && <span className="font-normal text-muted-foreground"> {r.unit}</span>}
            {r.other !== undefined && <span className="block text-xs font-normal text-muted-foreground" title={t('trendPage.other_period')}>{r.other}</span>}
        </span>
    );
}

/** The ends of a pen's scale, which follow what comes. Later than the drawing, that decides them. */
export function LiveScale({ pen, stage, scales, lang }: { pen: ChartPen; stage: Stage; scales: () => Scene | null; lang: string }) {
    useStage(stage, false, 1000);
    const text = scaleText(drawnScale(scales(), pen.id), lang);
    return <span className={cn(text === NONE && 'text-muted-foreground')}>{text}</span>;
}
