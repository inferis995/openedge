import { useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Plus, Trash2, X } from '@/components/icons';
import type { Calendar } from '@/api/reports';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import {
    DAYS, HOURS, bandColor, calendarWithGrid, gridCompatible, gridFromCalendar, hoursByBand, parseHoliday, type BandGrid,
} from '@/lib/bandCalendar';
import { cn } from '@/lib/utils';

/** The Italian national holidays (Easter Monday is the movable one). */
const IT_HOLIDAYS = ['01-01', '01-06', '04-25', '05-01', '06-02', '08-15', '11-01', '12-08', '12-25', '12-26'];

function weekdayNames(lang: string): string[] {
    // 1 January 2024 was a Monday.
    return DAYS.map((d) => new Date(2024, 0, d).toLocaleDateString(lang, { weekday: 'short' }));
}

/**
 * The band calendar as a week to paint: pick a band, drag over the hours.
 * The bands, the default band and the holidays are a form; the JSON the
 * server stores stays one click away ("Avanzate") and is what this edits.
 */
export default function BandCalendarEditor({ value, onChange }: { value: Calendar; onChange: (c: Calendar) => void }) {
    const { t, i18n } = useTranslation();
    const names = useMemo(() => weekdayNames(i18n.language), [i18n.language]);
    const compatible = gridCompatible(value);
    const grid = useMemo(() => gridFromCalendar(value), [value]);
    const hours = useMemo(() => hoursByBand(grid), [grid]);
    const [brush, setBrush] = useState(value.bands[0]?.key ?? '');
    const [advanced, setAdvanced] = useState(false);
    const [json, setJson] = useState('');
    const [jsonError, setJsonError] = useState('');
    const [holiday, setHoliday] = useState('');
    const [holidayError, setHolidayError] = useState(false);
    const painting = useRef<BandGrid | null>(null);
    const activeBrush = value.bands.some((b) => b.key === brush) ? brush : value.bands[0]?.key ?? '';

    const paint = (d: number, h: number) => {
        const g = painting.current;
        if (!g || !activeBrush || g[d][h] === activeBrush) return;
        g[d][h] = activeBrush;
        onChange(calendarWithGrid(value, g.map((row) => [...row])));
    };
    const start = (d: number, h: number) => {
        if (!compatible) return;
        painting.current = grid.map((row) => [...row]);
        paint(d, h);
    };
    const stop = () => { painting.current = null; };
    const move = (e: React.PointerEvent) => {
        if (!painting.current) return;
        const el = document.elementFromPoint(e.clientX, e.clientY) as HTMLElement | null;
        const d = el?.dataset.day;
        const h = el?.dataset.hour;
        if (d !== undefined && h !== undefined) paint(Number(d), Number(h));
    };
    const fillDays = (days: number[], band: string) => {
        const g = grid.map((row, di) => (days.includes(di + 1) ? row.map(() => band) : [...row]));
        onChange(calendarWithGrid(value, g));
    };

    const setBand = (i: number, patch: Partial<Calendar['bands'][number]>) => {
        const bands = value.bands.map((b, j) => (j === i ? { ...b, ...patch } : b));
        const old = value.bands[i].key;
        const key = bands[i].key;
        // A renamed key follows into the rules and the default and holiday bands.
        const rename = (k: string | undefined) => (k === old ? key : k);
        onChange({
            ...value, bands,
            rules: value.rules.map((r) => ({ ...r, band: rename(r.band) as string })),
            default_band: rename(value.default_band) as string,
            holiday_band: rename(value.holiday_band),
        });
    };
    const addBand = () => {
        let n = value.bands.length + 1;
        while (value.bands.some((b) => b.key === `F${n}`)) n++;
        onChange({ ...value, bands: [...value.bands, { key: `F${n}`, name: '' }] });
    };
    const removeBand = (i: number) => {
        const key = value.bands[i].key;
        const bands = value.bands.filter((_, j) => j !== i);
        const fallback = bands[0]?.key ?? '';
        const def = value.default_band === key ? fallback : value.default_band;
        onChange({
            ...value, bands, default_band: def,
            holiday_band: value.holiday_band === key ? '' : value.holiday_band,
            rules: value.rules.filter((r) => r.band !== key),
        });
    };

    const fixed = value.holidays?.fixed ?? [];
    const dates = value.holidays?.dates ?? [];
    const setHolidays = (h: Partial<Calendar['holidays']>) => onChange({ ...value, holidays: { ...value.holidays, ...h } });
    const addHoliday = () => {
        const p = parseHoliday(holiday);
        if (!p) { setHolidayError(true); return; }
        setHolidayError(false);
        const list = p.kind === 'fixed' ? fixed : dates;
        if (!list.includes(p.value)) setHolidays({ [p.kind]: [...list, p.value].sort() });
        setHoliday('');
    };

    const openAdvanced = () => {
        setJson(JSON.stringify(value, null, 2));
        setJsonError('');
        setAdvanced(true);
    };
    const editJson = (text: string) => {
        setJson(text);
        try {
            const parsed = JSON.parse(text) as Calendar;
            if (!Array.isArray(parsed.bands) || !Array.isArray(parsed.rules)) throw new Error(t('vx.cal.json_shape'));
            setJsonError('');
            onChange({ ...parsed, holidays: parsed.holidays ?? {} });
        } catch (e) {
            setJsonError(e instanceof Error ? e.message : String(e));
        }
    };

    if (advanced) {
        return (
            <div className="space-y-3" data-testid="band-calendar-json">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <p className="text-sm text-muted-foreground">{t('vx.advanced_hint')}</p>
                    <Button variant="outline" size="sm" type="button" onClick={() => setAdvanced(false)} disabled={!!jsonError}>{t('vx.show_form')}</Button>
                </div>
                <Textarea rows={18} className="font-mono text-xs" value={json} onChange={(e) => editJson(e.target.value)} aria-label="JSON" />
                {jsonError && <p className="text-sm font-medium text-status-critical" role="alert">{t('vx.json_invalid', { error: jsonError })}</p>}
            </div>
        );
    }

    const clock = (h: number) => `${String(h).padStart(2, '0')}:00`;
    const holidays = [...fixed.map((v) => ({ v, kind: 'fixed' as const })), ...dates.map((v) => ({ v, kind: 'dates' as const }))];

    return (
        <div className="space-y-6" data-testid="band-calendar-editor">
            <section className="space-y-3">
                <div className="flex items-center justify-between gap-3">
                    <h3 className="text-base font-semibold">{t('vx.cal.week')}</h3>
                    <Button type="button" variant="ghost" size="sm" onClick={openAdvanced}>{t('vx.advanced')}</Button>
                </div>
                {!compatible ? (
                    <Alert variant="warning">
                        <AlertTriangle aria-hidden />
                        <AlertDescription>{t('vx.cal.not_hourly')}</AlertDescription>
                    </Alert>
                ) : (
                    <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                        <div className="flex flex-wrap gap-2" role="radiogroup" aria-label={t('vx.cal.brush')}>
                            {value.bands.map((b) => {
                                const on = activeBrush === b.key;
                                return (
                                    <button key={b.key} type="button" role="radio" aria-checked={on} title={b.name || undefined} onClick={() => setBrush(b.key)}
                                        className={cn('inline-flex h-9 items-center gap-2 rounded-md border bg-card px-3 text-sm max-sm:h-11',
                                            on ? 'border-foreground font-semibold outline-1 outline-foreground' : 'hover:bg-accent')}>
                                        <span className="size-3.5 rounded-[2px]" style={{ background: bandColor(value, b.key) }} aria-hidden />
                                        {b.key}
                                    </button>
                                );
                            })}
                        </div>
                        <p className="min-w-0 flex-1 basis-56 text-sm text-muted-foreground">{t('vx.cal.paint_hint')}</p>
                        <div className="flex flex-wrap gap-2">
                            <Button type="button" variant="outline" size="sm" onClick={() => fillDays([1, 2, 3, 4, 5], activeBrush)}>{t('vx.cal.fill_weekdays')}</Button>
                            <Button type="button" variant="outline" size="sm" onClick={() => fillDays([6, 7], activeBrush)}>{t('vx.cal.fill_weekend')}</Button>
                        </div>
                    </div>
                )}
                {/* A time switch on paper: a line a day, a tick an hour, the band written where it begins. */}
                <div className="overflow-x-auto pb-1">
                    <div className="grid min-w-[44rem] select-none gap-y-1" style={{ gridTemplateColumns: '3rem repeat(24, minmax(0, 1fr))', touchAction: compatible ? 'none' : 'auto' }}
                        onPointerMove={move} onPointerUp={stop} onPointerLeave={stop} onPointerCancel={stop} data-testid="band-grid">
                        <span />
                        {HOURS.map((h) => <span key={h} className="border-l border-input pl-0.5 text-xs leading-4 text-muted-foreground">{h}</span>)}
                        {grid.map((row, d) => (
                            <div key={d} className="contents">
                                <span className="self-center text-sm font-medium first-letter:uppercase">{names[d]}</span>
                                {row.map((band, h) => {
                                    const color = bandColor(value, band);
                                    const begins = h === 0 || row[h - 1] !== band;
                                    let run = 1;
                                    if (begins) while (h + run < 24 && row[h + run] === band) run++;
                                    const name = `${names[d]} ${clock(h)}–${clock(h + 1)}: ${band}`;
                                    return (
                                        <button key={h} type="button" data-day={d} data-hour={h} disabled={!compatible} aria-label={name} title={name}
                                            className={cn('relative h-9 border-l text-left hover:brightness-95 focus-visible:z-20 focus-visible:-outline-offset-2 disabled:cursor-not-allowed',
                                                begins ? 'border-card' : h % 6 === 0 ? 'border-foreground/35' : 'border-foreground/10')}
                                            style={{ background: `color-mix(in srgb, ${color} 30%, transparent)`, boxShadow: `inset 0 -5px ${color}` }}
                                            onPointerDown={(e) => { e.preventDefault(); start(d, h); }}
                                            onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); start(d, h); stop(); } }}>
                                            {begins && (
                                                <span className="pointer-events-none absolute left-0 top-1 z-10 truncate px-1 text-xs font-semibold text-foreground" style={{ width: `${run * 100}%` }}>{band}</span>
                                            )}
                                        </button>
                                    );
                                })}
                            </div>
                        ))}
                    </div>
                </div>
            </section>

            <div className="grid gap-x-10 gap-y-6 border-t pt-5 lg:grid-cols-2">
                <section className="space-y-3">
                    <h3 className="text-base font-semibold">{t('vx.cal.bands')}</h3>
                    <ul className="space-y-2">
                        {value.bands.map((b, i) => (
                            <li key={i} className="flex items-center gap-2">
                                <input type="color" aria-label={t('vx.cal.color', { band: b.key })} className="h-9 w-10 shrink-0 cursor-pointer rounded-md border border-input bg-card p-1 max-sm:h-11"
                                    value={bandColor(value, b.key)} onChange={(e) => setBand(i, { color: e.target.value })} />
                                <Input className="w-20 shrink-0" value={b.key} aria-label={t('vx.cal.key')} onChange={(e) => setBand(i, { key: e.target.value.trim() })} />
                                <Input className="min-w-0 flex-1" value={b.name ?? ''} placeholder={t('vx.cal.name_placeholder')} aria-label={t('vx.cal.name')}
                                    onChange={(e) => setBand(i, { name: e.target.value })} />
                                <span className="w-16 shrink-0 whitespace-nowrap text-right text-sm text-muted-foreground max-sm:hidden">{t('vx.cal.hours_week', { n: hours[b.key] ?? 0 })}</span>
                                <IconButton icon={Trash2} label={t('common.delete')} disabled={value.bands.length <= 1} onClick={() => removeBand(i)} />
                            </li>
                        ))}
                    </ul>
                    <Button type="button" variant="outline" size="sm" onClick={addBand} disabled={value.bands.length >= 12}><Plus size={16} aria-hidden /> {t('vx.cal.add_band')}</Button>
                    <Field label={t('vx.cal.default_band')} htmlFor="cal-default" hint={t('vx.cal.default_hint')} className="max-w-sm">
                        <NativeSelect id="cal-default" className="w-full" value={value.default_band} onChange={(e) => {
                            // Changing the default keeps the week as it is drawn.
                            onChange(calendarWithGrid({ ...value, default_band: e.target.value }, grid));
                        }}>
                            {value.bands.map((b) => <option key={b.key} value={b.key}>{b.name && b.name !== b.key ? `${b.key} (${b.name})` : b.key}</option>)}
                        </NativeSelect>
                    </Field>
                </section>

                <section className="space-y-3">
                    <h3 className="text-base font-semibold">{t('vx.cal.holidays')}</h3>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('vx.cal.holiday_band')} htmlFor="cal-holiday-band">
                            <NativeSelect id="cal-holiday-band" className="w-full" value={value.holiday_band ?? ''}
                                onChange={(e) => onChange({ ...value, holiday_band: e.target.value || undefined })}>
                                <option value="">{t('vx.cal.holiday_as_day')}</option>
                                {value.bands.map((b) => <option key={b.key} value={b.key}>{t('vx.cal.holiday_all_day', { band: b.key })}</option>)}
                            </NativeSelect>
                        </Field>
                        {!value.holiday_band && (
                            <Field label={t('vx.cal.holiday_as')} htmlFor="cal-holiday-as">
                                <NativeSelect id="cal-holiday-as" className="w-full" value={value.holiday_as || 7}
                                    onChange={(e) => onChange({ ...value, holiday_as: Number(e.target.value) })}>
                                    {DAYS.map((d) => <option key={d} value={d}>{names[d - 1]}</option>)}
                                </NativeSelect>
                            </Field>
                        )}
                    </div>
                    {holidays.length > 0 ? (
                        <ul className="flex flex-wrap gap-1.5" aria-label={t('vx.cal.holidays')}>
                            {holidays.map(({ v, kind }) => (
                                <li key={kind + v} className="inline-flex h-7 items-center rounded-sm border bg-card pl-2 text-sm" title={kind === 'fixed' ? t('vx.cal.each_year') : undefined}>
                                    {v.split('-').reverse().join('/')}
                                    <button type="button" aria-label={t('common.delete')} title={t('common.delete')}
                                        className="grid h-full w-7 place-items-center text-muted-foreground hover:text-foreground"
                                        onClick={() => setHolidays({ [kind]: (kind === 'fixed' ? fixed : dates).filter((x) => x !== v) })}><X size={16} aria-hidden /></button>
                                </li>
                            ))}
                        </ul>
                    ) : <p className="text-sm text-muted-foreground">{t('vx.cal.no_holidays')}</p>}
                    <div className="flex flex-wrap gap-x-6 gap-y-2 text-sm">
                        <label className="flex items-center gap-3"><Switch checked={!!value.holidays?.easter} onCheckedChange={(v) => setHolidays({ easter: v })} /> {t('vx.cal.easter')}</label>
                        <label className="flex items-center gap-3"><Switch checked={!!value.holidays?.easter_monday} onCheckedChange={(v) => setHolidays({ easter_monday: v })} /> {t('vx.cal.easter_monday')}</label>
                    </div>
                    <Field label={t('vx.cal.add_holiday')} htmlFor="cal-holiday-add" hint={t('vx.cal.add_holiday_hint')} error={holidayError ? t('vx.cal.holiday_invalid') : undefined}>
                        <div className="flex flex-wrap gap-2">
                            <Input id="cal-holiday-add" className="w-36" placeholder="12-25" value={holiday} aria-invalid={holidayError}
                                onChange={(e) => { setHoliday(e.target.value); setHolidayError(false); }}
                                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addHoliday(); } }} />
                            <Button type="button" variant="outline" onClick={addHoliday} disabled={!holiday.trim()}>{t('vx.cal.add')}</Button>
                            <Button type="button" variant="outline" onClick={() => setHolidays({ fixed: [...new Set([...fixed, ...IT_HOLIDAYS])].sort(), easter_monday: true })}>
                                {t('vx.cal.it_holidays')}
                            </Button>
                        </div>
                    </Field>
                </section>
            </div>
        </div>
    );
}
