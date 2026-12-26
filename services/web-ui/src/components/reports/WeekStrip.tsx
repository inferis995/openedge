import { useMemo } from 'react';
import type { Calendar } from '@/api/reports';
import { bandColor, gridFromCalendar } from '@/lib/bandCalendar';

/** The week of a calendar, seven lines of twenty-four hours: enough to tell one from another in a list. */
export default function WeekStrip({ calendar }: { calendar: Calendar }) {
    const grid = useMemo(() => gridFromCalendar(calendar), [calendar]);
    return (
        <div aria-hidden className="grid w-24 shrink-0 gap-px">
            {grid.map((row, d) => (
                <div key={d} className="flex h-1.5">
                    {row.map((band, h) => <span key={h} className="flex-1" style={{ background: bandColor(calendar, band) }} />)}
                </div>
            ))}
        </div>
    );
}
