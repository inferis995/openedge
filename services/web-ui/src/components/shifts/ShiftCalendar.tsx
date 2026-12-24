import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { Shift } from '@/api/shifts';
import { cn } from '@/lib/utils';

// Monday first: a plant's week starts on Monday.
const DAYS = [1, 2, 3, 4, 5, 6, 0];
const HOURS = [0, 3, 6, 9, 12, 15, 18, 21, 24];
const DAY_MIN = 24 * 60;
const LANE = 30; // px

const minutes = (hhmm: string) => {
    const [h, m] = hhmm.split(':').map(Number);
    return (h || 0) * 60 + (m || 0);
};
const at = (min: number) => `${(min / DAY_MIN) * 100}%`;

interface Block {
    shift: Shift;
    from: number; // minutes into the day
    to: number;
    lane: number; // shifts that overlap stand one under the other
}

/** Gives each block the first lane that is free at its start. */
function lanes(blocks: Omit<Block, 'lane'>[]): Block[] {
    const ends: number[] = [];
    return [...blocks].sort((a, b) => a.from - b.from || b.to - a.to).map((b) => {
        const free = ends.findIndex((e) => e <= b.from);
        const lane = free === -1 ? ends.length : free;
        ends[lane] = b.to;
        return { ...b, lane };
    });
}

/**
 * The week at a glance: a line per day, the hours from left to right, every
 * active shift as a bar on the days it runs. The one on now is lit.
 *
 * The table lists "22:00–06:00, Mon–Fri" and leaves the reader to work out
 * that Friday night runs into Saturday morning, that nobody covers Sunday,
 * and where two shifts overlap. Drawn, each of those is visible at once. A
 * night shift is split at midnight and its morning half drawn on the next day.
 */
export default function ShiftCalendar({ shifts, onSelect }: { shifts: Shift[]; onSelect?: (s: Shift) => void }) {
    const { t } = useTranslation();
    const [now, setNow] = useState(() => new Date());
    useEffect(() => {
        const id = setInterval(() => setNow(new Date()), 60_000);
        return () => clearInterval(id);
    }, []);

    const byDay = new Map<number, Omit<Block, 'lane'>[]>(DAYS.map((d) => [d, []]));
    shifts.filter((s) => s.active).forEach((s) => {
        const a = minutes(s.start_time);
        const b = minutes(s.end_time);
        for (const d of s.weekdays) {
            if (a < b) {
                byDay.get(d)?.push({ shift: s, from: a, to: b });
            } else {
                byDay.get(d)?.push({ shift: s, from: a, to: DAY_MIN });
                if (b > 0) byDay.get((d + 1) % 7)?.push({ shift: s, from: 0, to: b });
            }
        }
    });

    const today = now.getDay();
    const nowMin = now.getHours() * 60 + now.getMinutes();
    const uncovered = DAYS.filter((d) => (byDay.get(d) ?? []).length === 0);

    return (
        <div className="space-y-2 rounded-lg border bg-card p-4 max-sm:px-3">
            <div className="grid grid-cols-[2.5rem_minmax(0,1fr)] gap-x-2 text-sm">
                <div />
                <div className="relative h-5 text-xs text-muted-foreground">
                    {HOURS.map((h) => (
                        <span key={h} style={{ left: at(h * 60) }}
                            className={cn('absolute', h === 0 ? '' : h === 24 ? '-translate-x-full' : '-translate-x-1/2', h % 6 !== 0 && 'max-sm:hidden')}>
                            {String(h).padStart(2, '0')}
                        </span>
                    ))}
                </div>

                {DAYS.map((d) => {
                    const blocks = lanes(byDay.get(d) ?? []);
                    const rows = Math.max(1, ...blocks.map((b) => b.lane + 1));
                    return (
                        <div key={d} className="col-span-2 grid grid-cols-subgrid border-t">
                            <div className={cn('self-center', d === today ? 'font-semibold' : 'text-muted-foreground')}>{t(`shiftsPage.wd_${d}`)}</div>
                            <div className="relative" style={{ height: rows * LANE + 8 }}>
                                {HOURS.slice(1, -1).map((h) => (
                                    <div key={h} aria-hidden className="absolute inset-y-0 border-l border-border/70" style={{ left: at(h * 60) }} />
                                ))}
                                {d === today && (
                                    <div className="absolute inset-y-0 w-0.5 bg-foreground" style={{ left: at(nowMin) }}
                                        title={t('shiftsPage.now')} />
                                )}
                                {blocks.map((b, i) => {
                                    const on = d === today && nowMin >= b.from && nowMin < b.to;
                                    const hours = `${b.shift.start_time}–${b.shift.end_time}`;
                                    return (
                                        <button
                                            key={`${b.shift.id}-${i}`}
                                            type="button"
                                            onClick={() => onSelect?.(b.shift)}
                                            title={`${b.shift.name} ${hours}`}
                                            style={{ left: at(b.from), width: `calc(${at(b.to - b.from)} - 2px)`, top: 4 + b.lane * LANE, height: LANE - 2 }}
                                            className={cn('absolute flex items-center gap-2 overflow-hidden whitespace-nowrap rounded-[3px] border px-2 text-left max-sm:px-1.5',
                                                on ? 'border-primary bg-primary font-medium text-primary-foreground' : 'border-input/70 bg-secondary hover:bg-accent')}
                                        >
                                            <span className="truncate">{b.to - b.from >= 180 ? b.shift.name : ''}</span>
                                            {b.to - b.from >= 300 && (
                                                <span className={cn('text-xs max-md:hidden', on ? '' : 'text-muted-foreground')}>{hours}</span>
                                            )}
                                        </button>
                                    );
                                })}
                            </div>
                        </div>
                    );
                })}
            </div>
            {uncovered.length > 0 && shifts.length > 0 && (
                <p className="border-t pt-2 text-sm text-muted-foreground">
                    {t('shiftsPage.uncovered', { days: uncovered.map((d) => t(`shiftsPage.wd_${d}`)).join(', ') })}
                </p>
            )}
        </div>
    );
}
