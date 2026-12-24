import type { TrendPeriod } from '@/lib/trendPeriod';

export interface PeriodPickerProps {
    value: TrendPeriod;
    onChange: (p: TrendPeriod) => void;
    /** The plant's time zone: what is typed and shown is its clock. */
    tz: string;
    /** Since when there are readings, for "all the history". */
    since?: number | null;
    className?: string;
}

/** Chooses a period: a preset, or two instants typed or picked on a calendar. */
export function PeriodPicker(_: PeriodPickerProps) {
    return null;
}
