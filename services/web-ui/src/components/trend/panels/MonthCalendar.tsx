import { DayPicker } from 'react-day-picker';
import { enGB, it } from 'date-fns/locale';
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp } from '@/components/icons';
import type { Day } from '@/lib/typedTime';
import { cn } from '@/lib/utils';

/** The calendar works with Date in the browser's zone: here it only carries a day. */
const asDate = (d: Day) => new Date(d.year, d.month - 1, d.day);
const asDay = (d: Date): Day => ({ year: d.getFullYear(), month: d.getMonth() + 1, day: d.getDate() });

const ICONS = { left: ChevronLeft, right: ChevronRight, up: ChevronUp, down: ChevronDown };

const step = 'grid size-9 place-items-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground disabled:opacity-40 aria-disabled:opacity-40 max-sm:size-11';

/** A month with a range in it: whoever uses it says what a click does. */
export function MonthCalendar({ from, to, today, first, lang, onPick, className }: {
    from: Day | null;
    to: Day | null;
    today: Day;
    /** The year the list of years begins with. */
    first: number;
    lang: string;
    onPick: (d: Day) => void;
    className?: string;
}) {
    const a = from ? asDate(from) : undefined, b = to ? asDate(to) : undefined;
    const range = a && b && a <= b ? { from: a, to: b } : a ? { from: a, to: a } : undefined;
    return (
        <DayPicker
            mode="range"
            selected={range}
            onSelect={(_, day) => onPick(asDay(day))}
            defaultMonth={b ?? a}
            today={asDate(today)}
            disabled={{ after: asDate(today) }}
            startMonth={new Date(first, 0)}
            endMonth={asDate(today)}
            captionLayout="dropdown"
            weekStartsOn={1}
            fixedWeeks
            showOutsideDays
            locale={lang.startsWith('it') ? it : enGB}
            className={cn('relative', className)}
            components={{ Chevron: ({ orientation = 'down' }) => { const I = ICONS[orientation]; return <I size={16} aria-hidden />; } }}
            classNames={{
                months: 'relative',
                month: 'space-y-1',
                nav: 'absolute inset-x-0 top-0 z-10 flex justify-between pointer-events-none *:pointer-events-auto',
                button_previous: step,
                button_next: step,
                month_caption: 'flex h-9 items-center justify-center max-sm:h-11',
                dropdowns: 'flex items-center gap-1',
                dropdown_root: 'relative inline-flex h-8 items-center rounded-md hover:bg-accent has-focus-visible:outline-2 has-focus-visible:outline-ring max-sm:h-11',
                dropdown: 'absolute inset-0 z-20 cursor-pointer opacity-0',
                caption_label: 'inline-flex items-center gap-1 px-1.5 text-sm font-medium first-letter:capitalize',
                month_grid: 'w-full border-collapse',
                weekday: 'h-7 w-9 text-xs font-normal text-muted-foreground',
                day: 'p-0 text-center',
                day_button: 'grid h-9 w-full min-w-9 place-items-center rounded-md text-sm hover:bg-accent disabled:cursor-default disabled:hover:bg-transparent max-sm:h-11',
                today: '[&>button]:font-semibold [&>button]:underline [&>button]:underline-offset-4',
                outside: 'text-muted-foreground',
                disabled: 'opacity-40',
                range_start: 'rounded-l-md bg-primary/12 [&>button]:bg-primary [&>button]:text-primary-foreground [&>button]:hover:bg-primary',
                range_end: 'rounded-r-md bg-primary/12 [&>button]:bg-primary [&>button]:text-primary-foreground [&>button]:hover:bg-primary',
                range_middle: 'bg-primary/12',
            }}
        />
    );
}
