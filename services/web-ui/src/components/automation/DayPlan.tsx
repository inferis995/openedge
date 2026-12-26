// Days as rows of 24 hours, filled like the dial of a time switch.
import { useTranslation } from 'react-i18next';

import type { ProgramEvent, ProgramValue } from '@/api/automation';
import { type Block, clock, sameDays, valueClass, WEEKDAYS } from '@/lib/automation';
import { cn } from '@/lib/utils';

export interface PlanRow {
    key: string;
    label: string;
    /** Under the day: the name of its exception, what is wrong with it. */
    note?: string;
    bad?: boolean;
    blocks: Block[];
    /** The minute it is now, on today's row. */
    now?: number;
}

const HOURS = [0, 3, 6, 9, 12, 15, 18, 21, 24];
const at = (minutes: number) => `${(100 * minutes) / 1440}%`;

export function DayPlan({ rows, values, format, selected, onSelect }: {
    rows: PlanRow[];
    values: ProgramValue[];
    format: (v: ProgramValue | null) => string;
    selected?: string;
    /** In an editor: a row is pressed to work on its day. */
    onSelect?: (key: string) => void;
}) {
    const { t } = useTranslation();
    const cols = 'grid grid-cols-[4.75rem_minmax(0,1fr)] sm:grid-cols-[8rem_minmax(0,1fr)]';
    return (
        <div>
            <div className={cols} aria-hidden>
                <div className="relative col-start-2 h-5 text-xs text-muted-foreground">
                    {HOURS.map((h) => (
                        <span key={h} className={cn('absolute top-0 -translate-x-1/2', h === 0 && 'translate-x-0', h === 24 && '-translate-x-full', h % 6 !== 0 && 'max-sm:hidden')}
                            style={{ left: at(h * 60) }}>{h}</span>
                    ))}
                </div>
            </div>
            <div className="relative grid gap-1">
                {rows.map((r) => {
                    const on = selected === r.key;
                    const body = (
                        <>
                            <span className={cn('flex min-w-0 flex-col justify-center pr-2 text-left text-sm leading-tight', (r.now !== undefined || on) && 'font-semibold')}>
                                <span className="first-letter:uppercase">{r.label}</span>
                                {r.note && <span className={cn('text-xs font-normal', r.bad ? 'text-status-critical' : 'text-muted-foreground')}>{r.note}</span>}
                            </span>
                            <span className={cn('relative block h-10 rounded-sm bg-muted/40', on && 'ring-2 ring-ring')}>
                                {r.blocks.map((b) => (
                                    <span key={b.from} title={`${clock(b.from)} – ${b.to === 1440 ? '24:00' : clock(b.to)}, ${format(b.value)}`}
                                        className={cn('absolute inset-y-0 flex flex-wrap overflow-hidden border-l-2 border-card text-left first:border-l-0', valueClass(b.value, values))}
                                        style={{ left: at(b.from), width: at(b.to - b.from) }}>
                                        {/* The empty first item keeps the first line: a text too wide for its block drops below it, out of sight. */}
                                        <span className="h-10 w-px" />
                                        <span className="flex h-10 flex-col justify-center whitespace-nowrap px-1.5 text-xs leading-4">
                                            <span className="font-semibold">{format(b.value)}</span>
                                            {b.from > 0 && <span>{clock(b.from)}</span>}
                                        </span>
                                    </span>
                                ))}
                                {r.now !== undefined && (
                                    <span title={t('auto.now_at', { at: clock(r.now) })} className="absolute -inset-y-1 z-10 w-0.5 -translate-x-1/2 bg-foreground ring-1 ring-card" style={{ left: at(r.now) }} />
                                )}
                            </span>
                        </>
                    );
                    return onSelect
                        ? <button key={r.key} type="button" aria-pressed={on} onClick={() => onSelect(r.key)} className={cn(cols, 'min-h-10 rounded-sm hover:bg-accent')}>{body}</button>
                        : <div key={r.key} className={cn(cols, 'min-h-10')} aria-hidden>{body}</div>;
                })}
            </div>
        </div>
    );
}

/** The week in words: which days, at what time, which value. Under the plan on a phone, for a screen reader everywhere. */
export function WeekInWords({ weekly, format, className }: { weekly: ProgramEvent[][]; format: (v: ProgramValue) => string; className?: string }) {
    const { t } = useTranslation();
    const name = (d: number) => t(`auto.day_${WEEKDAYS[d]}`);
    const daysOf = (days: number[]) => {
        const run = days.length > 2 && days[days.length - 1] - days[0] === days.length - 1;
        return run ? `${name(days[0])} – ${name(days[days.length - 1])}` : days.map(name).join(', ');
    };
    return (
        <dl className={cn('divide-y text-sm', className)}>
            {sameDays(weekly).map((g) => (
                <div key={g.days[0]} className="flex gap-3 py-2">
                    <dt className="w-24 shrink-0 text-muted-foreground">{daysOf(g.days)}</dt>
                    <dd className="flex min-w-0 flex-wrap gap-x-4 gap-y-1">
                        {g.events.length === 0 && <span className="text-muted-foreground">{t('auto.day_no_events')}</span>}
                        {g.events.map((e) => <span key={e.time} className="whitespace-nowrap">{e.time} <span className="font-medium">{format(e.value)}</span></span>)}
                    </dd>
                </div>
            ))}
        </dl>
    );
}
