import { useState, type KeyboardEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { ChevronDown } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { MonthCalendar } from '@/components/trend/panels/MonthCalendar';
import { usePhone } from '@/hooks/usePhone';
import { browserZone, formatDay, formatDuration, periodLabel, periodWords, zoneDiffers } from '@/lib/historyFormat';
import { CALENDAR, resolvePeriod, ROLLING, toWall, type PeriodPreset, type RollingPreset, type TrendPeriod } from '@/lib/trendPeriod';
import {
    readClock, readDay, readPeriod, typedClock, typedDay, typePeriod, type Day, type TypedError, type TypedField, type TypedPeriod,
} from '@/lib/typedTime';
import { cn } from '@/lib/utils';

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
export function PeriodPicker({ value, onChange, tz, since, className }: PeriodPickerProps) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const phone = usePhone();
    const [open, setOpen] = useState(false);
    const [arrived] = useState(() => Date.now());
    const choose = (p: TrendPeriod) => {
        setOpen(false);
        onChange(p);
    };

    const label = periodLabel(value, tz, lang, t);
    // The zone is part of the period where the reader's clock shows another time.
    const elsewhere = zoneDiffers(tz, 'preset' in value ? arrived : value.to);
    const trigger = (
        <Button variant="outline" className={cn('max-w-full justify-between gap-2', className)} aria-haspopup="dialog"
            aria-label={`${t('historyTools.period.title')}: ${label}`}>
            <span className="truncate">{label}</span>
            {elsewhere && <span className="truncate font-normal text-muted-foreground max-sm:hidden">{tz}</span>}
            <ChevronDown size={16} className="text-muted-foreground" aria-hidden />
        </Button>
    );
    const form = <PeriodForm value={value} tz={tz} since={since} onChoose={choose} phone={phone} />;

    if (phone) {
        return (
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogTrigger asChild>{trigger}</DialogTrigger>
                {/* No field takes the focus by itself: the keyboard would cover the presets. */}
                <DialogContent onOpenAutoFocus={(e) => e.preventDefault()}>
                    <DialogHeader>
                        <DialogTitle>{t('historyTools.period.title')}</DialogTitle>
                        <DialogDescription className="sr-only">{t('historyTools.period.hint')}</DialogDescription>
                    </DialogHeader>
                    {form}
                </DialogContent>
            </Dialog>
        );
    }
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>{trigger}</PopoverTrigger>
            <PopoverContent align="start" collisionPadding={8} aria-label={t('historyTools.period.title')}
                className="max-h-[var(--radix-popover-content-available-height)] w-[48rem] overflow-y-auto p-0">
                {form}
            </PopoverContent>
        </Popover>
    );
}

/** The presets of a group: one stop of the Tab key, the arrows go from one to the next. */
function Presets({ title, items, current, columns, onChoose }: {
    title: string;
    items: { id: PeriodPreset; label: string; name: string }[];
    current?: PeriodPreset;
    columns: string;
    onChoose: (id: PeriodPreset) => void;
}) {
    const move = (e: KeyboardEvent<HTMLDivElement>) => {
        const by = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
        if (!by) return;
        e.preventDefault();
        const all = [...e.currentTarget.querySelectorAll<HTMLButtonElement>('button')];
        const i = all.indexOf(document.activeElement as HTMLButtonElement);
        all[(i + by + all.length) % all.length]?.focus();
    };
    const stop = items.some((p) => p.id === current) ? current : items[0].id;
    return (
        <div role="group" aria-label={title} onKeyDown={move}>
            <p className="mb-1.5 text-xs font-semibold text-muted-foreground" aria-hidden>{title}</p>
            <div className={cn('grid gap-1.5', columns)}>
                {items.map((p) => (
                    <button key={p.id} type="button" aria-pressed={p.id === current} aria-label={p.name} tabIndex={p.id === stop ? 0 : -1}
                        onClick={() => onChoose(p.id)}
                        className={cn('h-8 truncate rounded-md border px-1.5 text-sm transition-colors max-sm:h-11',
                            p.id === current ? 'border-primary bg-primary/10 font-medium text-primary' : 'border-border hover:bg-accent')}>
                        {p.label}
                    </button>
                ))}
            </div>
        </div>
    );
}

function PeriodForm({ value, tz, since, onChoose, phone }: {
    value: TrendPeriod;
    tz: string;
    since?: number | null;
    onChoose: (p: TrendPeriod) => void;
    phone: boolean;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    // What is on screen when the form opens: it does not move while someone types.
    const [now] = useState(() => Date.now());
    const [shown] = useState(() => resolvePeriod(value, now, tz));
    const [typed, setTyped] = useState<TypedPeriod>(() => typePeriod(shown, tz));
    const [active, setActive] = useState<'start' | 'end'>('start');
    const [tried, setTried] = useState(false);

    const today: Day = toWall(now, tz);
    const read = readPeriod(typed, shown, now, tz);
    const errors: Partial<Record<TypedField, TypedError>> = 'errors' in read ? read.errors : {};
    const preset = 'preset' in value ? value.preset : undefined;

    const set = (f: TypedField, text: string) => setTyped((v) => ({ ...v, [f]: text }));
    /** Writes what was understood ("8" becomes 08:00), so that it can be checked. */
    const tidy = (f: TypedField) => {
        if (f === 'startDay' || f === 'endDay') {
            const d = readDay(typed[f], today);
            if (d) set(f, typedDay(d));
        } else {
            const c = readClock(typed[f]);
            if (c) set(f, typedClock(c));
        }
    };
    /** The first day is the start and the second the end; one before the start begins again. */
    const pick = (d: Day) => {
        const text = typedDay(d);
        const start = readDay(typed.startDay, today);
        const before = start && Date.UTC(d.year, d.month - 1, d.day) < Date.UTC(start.year, start.month - 1, start.day);
        if (active === 'start' || before) {
            setTyped((v) => {
                const until = readDay(v.endDay, today);
                const past = !until || Date.UTC(until.year, until.month - 1, until.day) < Date.UTC(d.year, d.month - 1, d.day);
                return { ...v, startDay: text, endDay: past ? text : v.endDay };
            });
            setActive('end');
        } else {
            set('endDay', text);
        }
    };
    const apply = () => {
        setTried(true);
        if ('errors' in read) return;
        const same = read.period.from === shown.from && read.period.to === shown.to;
        onChoose(same ? value : read.period); // a preset that was not touched stays one
    };

    const field = (which: 'start' | 'end') => {
        const day: TypedField = `${which}Day`, clock: TypedField = `${which}Clock`;
        const error = errors[day] ?? errors[clock];
        // An end before the start is said at once; the rest only once the field was left or "apply" pressed.
        const show = error && (tried || error === 'end_before_start');
        const name = t(`historyTools.period.${which}`);
        const input = (f: TypedField, label: string, placeholder: string, width: string): ReactNode => (
            <Input value={typed[f]} onChange={(e) => set(f, e.target.value)} onFocus={(e) => { setActive(which); e.target.select(); }} onBlur={() => tidy(f)}
                inputMode="numeric" autoComplete="off" aria-label={`${name}, ${label}`} placeholder={placeholder}
                aria-invalid={!!(show && errors[f])} aria-describedby={show ? `period-${which}-error` : undefined}
                className={cn(width, show && errors[f] && 'border-status-critical')} />
        );
        return (
            <fieldset className="grid content-start gap-1.5">
                <legend className={cn('mb-1.5 text-sm font-medium', active === which && 'text-primary')}>{name}</legend>
                <div className="flex gap-2">
                    {input(day, t('historyTools.period.day'), t('historyTools.period.day_format'), 'min-w-0 flex-1')}
                    {input(clock, t('historyTools.period.clock'), t('historyTools.period.clock_format'), 'w-[4.75rem] shrink-0')}
                </div>
                {show && <p id={`period-${which}-error`} role="alert" className="text-xs font-medium text-status-critical">{t(`historyTools.period.error.${error}`)}</p>}
            </fieldset>
        );
    };

    const rolling = (Object.keys(ROLLING) as RollingPreset[]).map((id) => ({
        id, label: t(`historyTools.period.short.${id}`), name: t(`historyTools.period.preset.${id}`),
    }));
    const calendar = CALENDAR.map((id) => ({ id, label: t(`historyTools.period.preset.${id}`), name: t(`historyTools.period.preset.${id}`) }));
    const length = 'period' in read ? formatDuration((read.period.to - read.period.from) / 1000, lang) : undefined;
    const elsewhere = zoneDiffers(tz, now);
    const applyButton = <Button type="submit">{t('historyTools.period.apply')}</Button>;

    return (
        <form onSubmit={(e) => { e.preventDefault(); e.stopPropagation(); apply(); }} className="grid gap-5 sm:grid-cols-[19.5rem_minmax(0,1fr)] sm:gap-0">
            <div className="grid content-start gap-4 sm:border-r sm:p-4">
                <Presets title={t('historyTools.period.last')} items={rolling} current={preset} columns="grid-cols-4 sm:grid-cols-3" onChoose={(p) => onChoose({ preset: p })} />
                <Presets title={t('historyTools.period.calendar')} items={calendar} current={preset} columns="grid-cols-2" onChoose={(p) => onChoose({ preset: p })} />
                {since != null && since < now && (
                    <Button type="button" variant="outline" className="h-auto min-h-9 justify-start whitespace-normal py-1.5 text-left font-normal"
                        onClick={() => onChoose({ from: since, to: now })}>
                        {t('historyTools.period.since', { day: formatDay(since, tz, lang) })}
                    </Button>
                )}
            </div>
            <div className="grid content-start gap-4 sm:p-4">
                <div className="grid gap-4 sm:grid-cols-2">
                    {field('start')}
                    {field('end')}
                </div>
                <MonthCalendar from={readDay(typed.startDay, today)} to={readDay(typed.endDay, today)} today={today}
                    first={Math.min(today.year - 5, since ? toWall(since, tz).year : today.year)} lang={lang} onPick={pick} />
                {elsewhere && (
                    <p className="text-xs text-muted-foreground">{t('historyTools.period.zone', { zone: tz, mine: browserZone() })}</p>
                )}
                {phone ? (
                    <DialogFooter className="mt-0">{applyButton}</DialogFooter>
                ) : (
                    <div className="flex items-center justify-between gap-3">
                        <p className="text-sm text-muted-foreground" aria-live="polite"
                            title={'period' in read ? periodWords(read.period, tz, lang, t) : undefined}>
                            {length && t('historyTools.period.length', { length })}
                        </p>
                        {applyButton}
                    </div>
                )}
            </div>
        </form>
    );
}
