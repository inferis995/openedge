import { useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Braces, CalendarDays, Plus, Trash2, X } from 'lucide-react';
import type { Calendar } from '@/api/reports';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import {
    DAYS, HOURS, bandColor, calendarWithGrid, gridCompatible, gridFromCalendar, hoursByBand, parseHoliday, type BandGrid,
} from '@/lib/bandCalendar';
import { cn } from '@/lib/utils';

const selectClass = 'h-9 rounded-md border border-input bg-background px-2 text-sm';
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
            <div className="space-y-2" data-testid="band-calendar-json">
                <div className="flex items-center justify-between gap-2">
                    <p className="text-xs text-muted-foreground">{t('vx.advanced_hint')}</p>
                    <Button type="button" variant="outline" size="sm" onClick={() => setAdvanced(false)} disabled={!!jsonError}>{t('vx.show_form')}</Button>
                </div>
                <Textarea rows={18} className="font-mono text-xs" value={json} onChange={(e) => editJson(e.target.value)} aria-label="JSON" />
                {jsonError && <p className="text-sm text-status-critical" role="alert">{t('vx.json_invalid', { error: jsonError })}</p>}
            </div>
        );
    }

    return (
        <div className="space-y-5" data-testid="band-calendar-editor">
            {/* Bands */}
            <section className="space-y-2">
                <div className="flex items-center justify-between">
                    <h4 className="text-sm font-semibold">{t('vx.cal.bands')}</h4>
                    <Button type="button" variant="ghost" size="sm" className="gap-1" onClick={openAdvanced}><Braces size={14} /> {t('vx.advanced')}</Button>
                </div>
                <div className="space-y-2">
                    {value.bands.map((b, i) => (
                        <div key={i} className="flex flex-wrap items-center gap-2">
                            <input type="color" aria-label={t('vx.cal.color', { band: b.key })} className="h-9 w-10 cursor-pointer rounded border bg-background p-0.5"
                                value={bandColor(value, b.key)} onChange={(e) => setBand(i, { color: e.target.value })} />
                            <Input className="w-24" value={b.key} aria-label={t('vx.cal.key')} onChange={(e) => setBand(i, { key: e.target.value.trim() })} />
                            <Input className="min-w-40 flex-1" value={b.name ?? ''} placeholder={t('vx.cal.name_placeholder')} aria-label={t('vx.cal.name')}
                                onChange={(e) => setBand(i, { name: e.target.value })} />
                            <span className="w-14 text-right text-xs tabular-nums text-muted-foreground">{t('vx.cal.hours_week', { n: hours[b.key] ?? 0 })}</span>
                            <Button type="button" variant="ghost" size="icon" aria-label={t('common.delete')} disabled={value.bands.length <= 1} onClick={() => removeBand(i)}><Trash2 size={14} /></Button>
                        </div>
                    ))}
                    <Button type="button" variant="outline" size="sm" className="gap-1" onClick={addBand} disabled={value.bands.length >= 12}><Plus size={14} /> {t('vx.cal.add_band')}</Button>
                </div>
                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="grid gap-1">
                        <Label htmlFor="cal-default">{t('vx.cal.default_band')}</Label>
                        <select id="cal-default" className={selectClass} value={value.default_band} onChange={(e) => {
                            // Changing the default keeps the week as it is drawn.
                            onChange(calendarWithGrid({ ...value, default_band: e.target.value }, grid));
                        }}>
                            {value.bands.map((b) => <option key={b.key} value={b.key}>{b.key}{b.name ? ` – ${b.name}` : ''}</option>)}
                        </select>
                        <p className="text-xs text-muted-foreground">{t('vx.cal.default_hint')}</p>
                    </div>
                </div>
            </section>

            {/* Week */}
            <section className="space-y-2">
                <h4 className="text-sm font-semibold">{t('vx.cal.week')}</h4>
                {!compatible ? (
                    <p className="flex items-start gap-2 rounded-md border border-status-warning/40 bg-status-warning/10 p-2 text-sm">
                        <AlertTriangle className="mt-0.5 size-4 shrink-0 text-status-warning" aria-hidden /> {t('vx.cal.not_hourly')}
                    </p>
                ) : (
                    <>
                        <div className="flex flex-wrap items-center gap-2" role="radiogroup" aria-label={t('vx.cal.brush')}>
                            <span className="text-xs text-muted-foreground">{t('vx.cal.brush')}</span>
                            {value.bands.map((b) => (
                                <button key={b.key} type="button" role="radio" aria-checked={activeBrush === b.key} onClick={() => setBrush(b.key)}
                                    className={cn('inline-flex min-h-9 items-center gap-2 rounded-md border px-3 text-sm', activeBrush === b.key && 'ring-2 ring-ring ring-offset-1')}>
                                    <span className="size-3 rounded-sm" style={{ background: bandColor(value, b.key) }} aria-hidden />
                                    {b.key}
                                </button>
                            ))}
                            <span className="ml-auto flex flex-wrap gap-1">
                                <Button type="button" variant="outline" size="sm" onClick={() => fillDays([1, 2, 3, 4, 5], activeBrush)}>{t('vx.cal.fill_weekdays')}</Button>
                                <Button type="button" variant="outline" size="sm" onClick={() => fillDays([6, 7], activeBrush)}>{t('vx.cal.fill_weekend')}</Button>
                            </span>
                        </div>
                        <p className="text-xs text-muted-foreground">{t('vx.cal.paint_hint')}</p>
                    </>
                )}
                <div className="overflow-x-auto">
                    <div className="inline-grid min-w-full select-none gap-px" style={{ gridTemplateColumns: '3.25rem repeat(24, minmax(1.4rem, 1fr))', touchAction: compatible ? 'none' : 'auto' }}
                        onPointerMove={move} onPointerUp={stop} onPointerLeave={stop} onPointerCancel={stop} data-testid="band-grid">
                        <span />
                        {HOURS.map((h) => <span key={h} className="text-center text-[10px] tabular-nums text-muted-foreground">{h}</span>)}
                        {grid.map((row, d) => (
                            <div key={d} className="contents">
                                <span className="pr-1 text-xs font-medium capitalize leading-7">{names[d]}</span>
                                {row.map((band, h) => (
                                    <button key={h} type="button" data-day={d} data-hour={h} disabled={!compatible}
                                        aria-label={`${names[d]} ${String(h).padStart(2, '0')}:00–${String(h + 1).padStart(2, '0')}:00: ${band}`}
                                        title={`${names[d]} ${h}:00–${h + 1}:00 · ${band}`}
                                        className="h-7 rounded-[3px] text-[9px] font-semibold text-white/90 focus-visible:outline-2 focus-visible:outline-ring disabled:cursor-not-allowed"
                                        style={{ background: bandColor(value, band) }}
                                        onPointerDown={(e) => { e.preventDefault(); start(d, h); }}
                                        onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); start(d, h); stop(); } }}>
                                        {h % 3 === 0 ? band : ''}
                                    </button>
                                ))}
                            </div>
                        ))}
                    </div>
                </div>
            </section>

            {/* Holidays */}
            <section className="space-y-2">
                <h4 className="flex items-center gap-2 text-sm font-semibold"><CalendarDays size={14} /> {t('vx.cal.holidays')}</h4>
                <div className="grid gap-3 sm:grid-cols-2">
                    <div className="grid gap-1">
                        <Label htmlFor="cal-holiday-band">{t('vx.cal.holiday_band')}</Label>
                        <select id="cal-holiday-band" className={selectClass} value={value.holiday_band ?? ''}
                            onChange={(e) => onChange({ ...value, holiday_band: e.target.value || undefined })}>
                            <option value="">{t('vx.cal.holiday_as_day')}</option>
                            {value.bands.map((b) => <option key={b.key} value={b.key}>{t('vx.cal.holiday_all_day', { band: b.key })}</option>)}
                        </select>
                    </div>
                    {!value.holiday_band && (
                        <div className="grid gap-1">
                            <Label htmlFor="cal-holiday-as">{t('vx.cal.holiday_as')}</Label>
                            <select id="cal-holiday-as" className={selectClass} value={value.holiday_as || 7}
                                onChange={(e) => onChange({ ...value, holiday_as: Number(e.target.value) })}>
                                {DAYS.map((d) => <option key={d} value={d} className="capitalize">{names[d - 1]}</option>)}
                            </select>
                        </div>
                    )}
                </div>
                <div className="flex flex-wrap gap-1.5" aria-label={t('vx.cal.holidays')}>
                    {[...fixed.map((v) => ({ v, kind: 'fixed' as const })), ...dates.map((v) => ({ v, kind: 'dates' as const }))].map(({ v, kind }) => (
                        <span key={kind + v} className="inline-flex items-center gap-1 rounded-full border bg-muted px-2 py-0.5 text-xs tabular-nums">
                            {kind === 'fixed' ? t('vx.cal.every_year', { date: v.split('-').reverse().join('/') }) : v.split('-').reverse().join('/')}
                            <button type="button" aria-label={t('common.delete')} className="rounded-full p-0.5 hover:bg-background"
                                onClick={() => setHolidays({ [kind]: (kind === 'fixed' ? fixed : dates).filter((x) => x !== v) })}><X size={12} /></button>
                        </span>
                    ))}
                    {fixed.length + dates.length === 0 && <span className="text-xs text-muted-foreground">{t('vx.cal.no_holidays')}</span>}
                </div>
                <div className="flex flex-wrap items-end gap-2">
                    <div className="grid gap-1">
                        <Label htmlFor="cal-holiday-add">{t('vx.cal.add_holiday')}</Label>
                        <Input id="cal-holiday-add" className="w-44" placeholder="12-25 / 2026-08-14" value={holiday} aria-invalid={holidayError}
                            onChange={(e) => { setHoliday(e.target.value); setHolidayError(false); }}
                            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addHoliday(); } }} />
                    </div>
                    <Button type="button" variant="outline" size="sm" onClick={addHoliday} disabled={!holiday.trim()}>{t('vx.cal.add')}</Button>
                    <Button type="button" variant="ghost" size="sm" onClick={() => setHolidays({ fixed: [...new Set([...fixed, ...IT_HOLIDAYS])].sort(), easter_monday: true })}>
                        {t('vx.cal.it_holidays')}
                    </Button>
                </div>
                {holidayError && <p className="text-xs text-status-critical" role="alert">{t('vx.cal.holiday_invalid')}</p>}
                <div className="flex flex-wrap gap-4 text-sm">
                    <label className="flex items-center gap-2"><Switch checked={!!value.holidays?.easter} onCheckedChange={(v) => setHolidays({ easter: v })} /> {t('vx.cal.easter')}</label>
                    <label className="flex items-center gap-2"><Switch checked={!!value.holidays?.easter_monday} onCheckedChange={(v) => setHolidays({ easter_monday: v })} /> {t('vx.cal.easter_monday')}</label>
                </div>
            </section>
        </div>
    );
}
