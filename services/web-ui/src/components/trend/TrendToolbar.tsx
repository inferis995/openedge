import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight, Hand, Pause, Play, Redo, Ruler, Undo, ZoomIn, ZoomOut } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { IconButton } from '@/components/ui/icon-button';
import { cn } from '@/lib/utils';
import type { TrendAction } from '@/lib/trendState';
import type { TrendPeriod } from '@/lib/trendPeriod';
import { PeriodPicker } from './PeriodPicker';

/** Which period, and the one before and after it. */
export function PeriodTools({ period, tz, since, atNow, dispatch, onStep, className }: {
    period: TrendPeriod;
    tz: string;
    since?: number | null;
    /** The window ends now: there is nothing after it. */
    atNow: boolean;
    dispatch: (a: TrendAction) => void;
    onStep: (by: -1 | 1) => void;
    className?: string;
}) {
    const { t } = useTranslation();
    return (
        <div className={cn('flex min-w-0 items-center', className)}>
            <IconButton icon={ChevronLeft} label={t('trendPage.step_back')} onClick={() => onStep(-1)} className="max-sm:size-11 pointer-coarse:size-11" />
            <PeriodPicker value={period} onChange={p => dispatch({ type: 'period', period: p })} tz={tz} since={since} className="min-w-0 max-sm:h-11 pointer-coarse:h-11 max-sm:flex-1" />
            <IconButton icon={ChevronRight} label={t('trendPage.step_forward')} disabled={atNow} onClick={() => onStep(1)} className="max-sm:size-11 pointer-coarse:size-11" />
        </div>
    );
}

/** Whether the chart follows the clock, and whether values are arriving. */
export function LiveSwitch({ live, connected, onLive }: {
    live: boolean;
    /** Values are arriving; when they are not, live is not what it says. */
    connected: boolean;
    onLive: () => void;
}) {
    const { t } = useTranslation();
    return (
        <Button variant="outline" aria-pressed={live} onClick={onLive} title={t(live ? 'trendPage.live_stop' : 'trendPage.live_start')} className="shrink-0 max-sm:h-11 pointer-coarse:h-11">
            <span className={cn('size-2 rounded-full', live ? (connected ? 'bg-signal-good' : 'bg-signal-warning') : 'bg-signal-neutral')} />
            {t(live ? 'trendPage.live_on' : 'trendPage.live_off')}
            {live ? <Pause size={16} className="text-muted-foreground max-sm:hidden" /> : <Play size={16} className="text-muted-foreground max-sm:hidden" />}
        </Button>
    );
}

/** The tools of the hand: views gone through, zoom, moving, measuring. */
export function HandTools({ canBack, canForward, hand, measuring, dispatch, onZoom, onHand, onMeasure }: {
    canBack: boolean;
    canForward: boolean;
    hand: boolean;
    measuring: boolean;
    dispatch: (a: TrendAction) => void;
    onZoom: (factor: number) => void;
    onHand: () => void;
    onMeasure: () => void;
}) {
    const { t } = useTranslation();
    const on = 'bg-accent text-primary';
    return (
        <div className="flex items-center max-sm:[&>button]:size-11 pointer-coarse:[&>button]:size-11" role="group" aria-label={t('trendPage.toolbar')}>
            <IconButton icon={Undo} label={t('trendPage.view_back')} disabled={!canBack} onClick={() => dispatch({ type: 'back' })} />
            <IconButton icon={Redo} label={t('trendPage.view_forward')} disabled={!canForward} onClick={() => dispatch({ type: 'forward' })} />
            <IconButton icon={ZoomIn} label={t('trendPage.zoom_in')} onClick={() => onZoom(0.5)} />
            <IconButton icon={ZoomOut} label={t('trendPage.zoom_out')} onClick={() => onZoom(2)} />
            <IconButton icon={Hand} label={t('trendPage.hand')} aria-pressed={hand} onClick={onHand} className={cn('max-sm:hidden', hand && on)} />
            <IconButton icon={Ruler} label={t(measuring ? 'trendPage.measure_off' : 'trendPage.measure')} aria-pressed={measuring} onClick={onMeasure} className={cn(measuring && on)} />
        </div>
    );
}
