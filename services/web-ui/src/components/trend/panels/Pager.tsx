import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronLeft, ChevronRight } from '@/components/icons';
import { Button } from '@/components/ui/button';

/** Under a table of readings: which ones are shown, and the page before and after. */
export function Pager({ label, tip, previous, next, busy, newest }: {
    label: string;
    /** Beside the label: how to read the table. */
    tip?: ReactNode;
    previous?: () => void;
    next?: () => void;
    busy?: boolean;
    /** The newest come first: the next page has older ones. */
    newest: boolean;
}) {
    const { t } = useTranslation();
    const words = newest ? (['newer', 'older'] as const) : (['older', 'newer'] as const);
    return (
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
            <span className="flex min-w-0 items-center gap-1"><span aria-live="polite">{label}</span>{tip}</span>
            {(previous || next || busy) && (
                <div className="flex gap-2">
                    <Button type="button" variant="outline" size="sm" className="max-sm:h-11" disabled={!previous || busy} onClick={previous}>
                        <ChevronLeft size={16} aria-hidden /> {t(`historyTools.readings.${words[0]}`)}
                    </Button>
                    <Button type="button" variant="outline" size="sm" className="max-sm:h-11" disabled={!next || busy} onClick={next}>
                        {t(`historyTools.readings.${words[1]}`)} <ChevronRight size={16} aria-hidden />
                    </Button>
                </div>
            )}
        </div>
    );
}
