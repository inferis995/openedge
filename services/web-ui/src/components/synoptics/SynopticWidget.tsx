import { useEffect, useRef, useState, type ReactNode } from 'react';
import { SynopticWidget } from '@/api/synoptics';
import { valueLabel } from '@/lib/format';
import { numberOrNull, numberText, readNumber } from '@/lib/numbers';
import { qualityHint, qualityLabel } from '@/lib/quality';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { useTranslation } from 'react-i18next';
import HtmlWidget, { type HtmlBinding, type HtmlCommand, type HtmlCommandResult, type HtmlRequest, type HtmlRequestResult } from './HtmlWidget';
import { BoilerSymbol, ChillerSymbol, CoilSymbol, DamperSymbol, DuctSymbol, FilterSymbol, HumidifierSymbol, RecoverySymbol } from './HvacSymbols';
import { BreakerSymbol, BusbarSymbol, DisconnectorSymbol, LineSymbol, MeterSymbol, TransformerSymbol } from './ElectricalSymbols';
import { LightingSymbol, StateMark } from './SystemSymbols';
import { SYSTEM_COLORS, systemState } from '@/lib/systemState';
import { ELECTRICAL_COLORS, electricalState } from '@/lib/electricalState';
import {
    CompressorSymbol, ConveyorSymbol, FanSymbol, GaugeSymbol, HeaterSymbol, MixerSymbol, MotorSymbol, PipeSymbol,
    PumpSymbol, SiloSymbol, TankSymbol, ValveSymbol,
} from './PlantSymbols';
import { PLANT, plantScreen } from './plantColors';
import { AlertTriangle, Check, Hand, Loader2, Play, Power, RotateCcw, Send, Square, X } from '@/components/icons';

export interface LiveValue {
    value: unknown;
    quality: number;
    /** Why the value is not good, or not the device's (lib/quality). */
    reason?: string;
    /** Epoch ms of the sample itself — NOT the render time. Undefined when the
     *  tag has never reported. Used to show how old the reading really is. */
    timestamp?: number;
}

const num = (v: unknown): number | null => {
    if (v === null || v === undefined || v === '') return null;
    if (typeof v === 'boolean') return v ? 1 : 0;
    // A BOOL can arrive as text from some drivers; "true" used to read as NaN,
    // so a running machine showed as stopped.
    if (typeof v === 'string') {
        const s = v.trim().toLowerCase();
        if (s === 'true' || s === 'on') return 1;
        if (s === 'false' || s === 'off') return 0;
    }
    const n = Number(v);
    return Number.isFinite(n) ? n : null;
};

/**
 * Whether a state tag reads as "on".
 *
 * With the default onValue (1) anything from 1 up is on: a BOOL, or a speed
 * where any running speed counts. An explicit other onValue is a state code
 * and must match exactly — with ">=" a state tag whose "running" is 2 showed
 * fault (3) as running, and onValue 0 made every value on.
 */
const isOn = (n: number | null, cfg: SynopticWidget['config']): boolean => {
    if (n === null) return false;
    const target = typeof cfg?.onValue === 'number' && Number.isFinite(cfg.onValue) ? cfg.onValue : 1;
    return target === 1 ? n >= 1 : n === target;
};

/** Decimal places that toFixed accepts. A -1 or 101 typed in the editor threw
 *  a RangeError and blanked the whole page, the operator's view included. */
const dp = (d: unknown, fallback = 1): number => {
    const n = Math.trunc(Number(d ?? fallback));
    return Number.isFinite(n) ? Math.min(10, Math.max(0, n)) : fallback;
};

/** What takes the colour of a reading: a level or a bar, or the number itself.
 *  A normal reading has no colour of its own; colour says that someone should
 *  look. Red is for alarms only. */
const NUMERIC = {
    level: { normal: PLANT.level, warning: PLANT.warning, alarm: PLANT.alarm },
    text: { normal: PLANT.text, warning: PLANT.warningText, alarm: PLANT.alarmText },
};

// Resolve color for NUMERIC widgets: alarm → colorBands → warnAbove/critAbove → default
const resolveNumericColor = (
    n: number | null,
    cfg: SynopticWidget['config'],
    inAlarm: boolean,
    as: keyof typeof NUMERIC,
): string => {
    const { normal, warning, alarm } = NUMERIC[as];
    if (inAlarm) return alarm;
    if (n === null) return as === 'text' ? PLANT.muted : PLANT.idle;
    const bands = cfg?.colorBands;
    if (bands && bands.length > 0) {
        const sorted = [...bands].sort((a, b) => b.above - a.above);
        for (const band of sorted) {
            if (n >= band.above) return band.color;
        }
        // Below every band: the widget's own colour. It used to be the same
        // grey as "no data", so a low reading looked like a missing one.
        return cfg?.color || normal;
    }
    // Legacy warnAbove/critAbove
    if (cfg?.critAbove !== undefined && n >= cfg.critAbove) return alarm;
    if (cfg?.warnAbove !== undefined && n >= cfg.warnAbove) return warning;
    return cfg?.color || normal;
};

// Resolve color for BINARY widgets
const resolveBinaryColor = (
    on: boolean,
    cfg: SynopticWidget['config'],
    inAlarm: boolean,
): string => {
    if (inAlarm) return PLANT.alarm;
    if (on) return cfg?.colorOn ?? cfg?.color ?? PLANT.running;
    return cfg?.colorOff ?? PLANT.idle;
};

/** The words around a symbol: its name, and its state or position. */
function Caption({ name, state, color }: { name?: string; state?: ReactNode; color?: string }) {
    const hasState = state !== undefined && state !== null && state !== '';
    if (!name && !hasState) return null;
    return (
        <span className="flex flex-wrap items-baseline justify-center gap-x-1.5 text-xs leading-tight pt-0.5">
            {name && <span className="max-w-full truncate">{name}</span>}
            {hasState && <span className={cn('shrink-0', name && 'font-medium')} style={{ color }}>{state}</span>}
        </span>
    );
}

/** The sign beside a reading that is not good, where the drawing has no room for the words. */
function Doubt({ quality = 0 }: { quality?: number }) {
    const { t } = useTranslation();
    if (quality === 0) return null;
    const why = t(quality >= 2 ? 'synopticWidget.quality_bad' : 'synopticWidget.quality_uncertain');
    return <span title={why} className="shrink-0"><AlertTriangle size={14} aria-label={why} className={quality >= 2 ? 'text-status-critical' : 'text-status-warning'} /></span>;
}

/** The plate a reading or a control sits on. */
const PLATE = 'rounded-sm border bg-card text-card-foreground';

/**
 * The largest font size at which `text` still fits the box.
 *
 * Widgets used to take fontSize at its word. The clock did it with no guard at
 * all and ran its digits outside the widget; the value readout clipped instead,
 * which on a plant screen is worse than small — a reading cut from 12345 to
 * 1234 is not obviously wrong, it is just wrong.
 *
 * charRatio is the advance width of a character as a fraction of the em: 0.62
 * for the monospace stacks browsers pick, less for proportional text.
 */
const fitFontSize = (
    text: string,
    boxW: number,
    boxH: number,
    requested: number,
    charRatio = 0.62,
    minSize = 8,
): number => {
    const chars = Math.max(1, text.length);
    return Math.max(minSize, Math.min(requested, boxW / (chars * charRatio), boxH));
};

// ── Controls and readouts ───────────────────────────────────────────────────

function ButtonWidget({ widget, active, color, preview, stateKnown, onWrite, onNavigate }: {
    widget: SynopticWidget; active: boolean; color: string;
    preview: boolean;
    /** The tag's state is known (a value of good quality). */
    stateKnown: boolean;
    onWrite?: (v: number) => Promise<boolean>;
    onNavigate?: () => void;
}) {
    const { t } = useTranslation();
    const [sending, setSending] = useState(false);
    const [feedback, setFeedback] = useState<'ok' | 'err' | null>(null);
    const [confirmPending, setConfirmPending] = useState(false);
    const cfg = widget.config || {};
    const isPreview = preview;
    const isMomentary = !!cfg.momentary;
    // A toggle writes the opposite of what it reads. With no reading (no data,
    // bad quality) it wrote Start to a machine that might already be running.
    const blocked = !isPreview && !isMomentary && !!onWrite && !stateKnown;
    // Momentary: the OFF write must follow the ON write, and must happen
    // however the press ends. pressed says whether an ON went out unanswered.
    const pressed = useRef(false);
    const chain = useRef<Promise<unknown>>(Promise.resolve());
    const bShape = cfg.buttonShape as string | undefined;
    const radius = bShape === 'rect' ? 0 : bShape === 'circle' ? '50%' : 4;

    const doWrite = async (value: number) => {
        if (!onWrite || isPreview) return;
        setSending(true);
        try {
            if (await onWrite(value)) setFeedback('ok');
        } catch {
            setFeedback('err');
        } finally {
            setSending(false);
            setTimeout(() => setFeedback(null), 1500);
        }
    };

    const getWriteVal = () => active ? (cfg.writeOffValue ?? 0) : (cfg.writeValue ?? 1);

    const handleClick = async (e: React.MouseEvent) => {
        e.stopPropagation();
        if (isMomentary) return;
        if (!onWrite && onNavigate) { if (!isPreview) onNavigate(); return; }
        if (!onWrite || isPreview || blocked) return;
        // The question stays over the button: only its Yes writes.
        if (cfg.requireConfirm) { setConfirmPending((p) => !p); return; }
        await doWrite(getWriteVal());
    };

    const handlePointerDown = (e: React.PointerEvent) => {
        e.stopPropagation();
        if (!isMomentary || isPreview || !onWrite || pressed.current) return;
        (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
        pressed.current = true;
        chain.current = chain.current.then(() => doWrite(cfg.writeValue ?? 1));
    };
    // Release, cancel (a touch turned into a scroll) and a lost capture (the
    // window lost focus) all end the press. Only pointerup used to, and the
    // button was disabled while the ON write was in flight, so a release could
    // be missed altogether: a jog output stayed on.
    const release = (e: React.PointerEvent) => {
        e.stopPropagation();
        if (!isMomentary || !pressed.current) return;
        pressed.current = false;
        chain.current = chain.current.then(() => doWrite(cfg.writeOffValue ?? 0));
    };

    const Icon = { play: Play, stop: Square, power: Power, reset: RotateCcw }[String(cfg.buttonIcon ?? '')];

    return (
        <>
            <button onClick={handleClick} onPointerDown={handlePointerDown} onPointerUp={release}
                onPointerCancel={release} onLostPointerCapture={release}
                // A momentary button is never disabled mid-press: a disabled
                // control may not get the pointerup that sends OFF.
                disabled={isPreview || blocked || (sending && !isMomentary)}
                title={blocked ? t('synopticWidget.state_unknown') : undefined}
                className={cn('w-full h-full flex flex-col items-center justify-center gap-0.5 border-2 border-input bg-card text-card-foreground transition-colors font-medium select-none touch-none overflow-hidden',
                    !isPreview && !sending && !blocked && 'hover:bg-accent active:bg-muted',
                    (sending || blocked) && 'opacity-60')}
                style={{ borderColor: active ? color : undefined, fontSize: cfg.fontSize ?? 15, borderRadius: radius }}>
                {feedback === 'ok' ? <Check size={20} className="text-status-good" aria-label={t('synopticWidget.sent')} />
                    : feedback === 'err' ? <X size={20} className="text-status-critical" aria-label={t('common.error')} />
                    : <>
                        <span className="flex max-w-full items-center gap-1.5 px-1.5 leading-tight">
                            {Icon && <Icon size={16} className="shrink-0" />}
                            <span className="truncate">{widget.label || t('synopticWidget.button_default')}</span>
                        </span>
                        {!isPreview && onWrite && (
                            <span className="flex items-center gap-1 text-xs leading-tight text-muted-foreground">
                                {stateKnown && <span className="size-2 rounded-full" style={{ background: active ? color : PLANT.idle }} />}
                                {stateKnown ? t(active ? 'synopticWidget.on' : 'synopticWidget.off') : '?'}
                            </span>
                        )}
                    </>}
            </button>
            {confirmPending && !isMomentary && (
                // Over the button and as large as its words need: inside a
                // 90×44 box the question could not be read.
                <div className="absolute left-1/2 top-1/2 z-20 flex w-max max-w-64 -translate-x-1/2 -translate-y-1/2 flex-col items-center gap-2 rounded-md border border-input bg-popover p-3 text-popover-foreground">
                    <span className="text-center text-sm font-medium">{cfg.confirmText || t('synopticWidget.confirm_default')}</span>
                    <div className="flex gap-2">
                        <Button type="button" variant="outline" size="sm"
                            onClick={(e) => { e.stopPropagation(); setConfirmPending(false); }}>{t('common.no')}</Button>
                        <Button type="button" size="sm" disabled={sending}
                            onClick={(e) => { e.stopPropagation(); if (sending) return; setConfirmPending(false); void doWrite(getWriteVal()); }}>{t('common.yes')}</Button>
                    </div>
                </div>
            )}
        </>
    );
}

function ClockWidget({ widget }: { widget: SynopticWidget }) {
    const { i18n } = useTranslation();
    const cfg = widget.config ?? {};
    const [now, setNow] = useState(new Date());
    useEffect(() => {
        const id = setInterval(() => setNow(new Date()), 1000);
        return () => clearInterval(id);
    }, []);
    const use12h = cfg.clockFormat === '12h';
    const timeStr = now.toLocaleTimeString(use12h ? 'en-US' : i18n.language, {
        hour: '2-digit', minute: '2-digit', second: '2-digit',
        hour12: use12h,
    });
    const dateStr = now.toLocaleDateString(i18n.language, { weekday: 'short', day: '2-digit', month: '2-digit', year: '2-digit' });
    const showDate = cfg.showDate !== false;

    // Fit the text to the box instead of assuming it fits.
    //
    // The default was a fixed 22px in a 130x56 widget. "14:32:05" is eight
    // monospace characters — about 106px — so it just fitted; switch to 12-hour
    // and it becomes "02:32:05 PM", eleven characters and 145px, which ran
    // straight out of the widget. Raising fontSize did the same at any format.
    //
    // 0.62em is the advance width of a digit in the monospace stacks browsers
    // pick, and the height budget leaves room for the date line underneath.
    const padding = 16;
    const usableW = Math.max(24, widget.w - padding);
    const usableH = Math.max(16, widget.h - (showDate ? 18 : 8));
    const timeSize = fitFontSize(timeStr, usableW, usableH * (showDate ? 0.62 : 0.9),
        (cfg.fontSize as number) ?? 22);
    const dateSize = fitFontSize(dateStr, usableW, timeSize * 0.5,
        Math.round(timeSize * 0.5), 0.58);

    return (
        <div className="w-full h-full flex flex-col items-center justify-center overflow-hidden px-2">
            <span className="font-mono font-semibold whitespace-nowrap" style={{ fontSize: timeSize, color: cfg.color || undefined, lineHeight: 1.1 }}>{timeStr}</span>
            {showDate && (
                <span className="text-muted-foreground whitespace-nowrap" style={{ fontSize: dateSize, marginTop: 2 }}>{dateStr}</span>
            )}
        </div>
    );
}

function SetpointWidget({ widget, live, preview, onWrite, onRelease }: {
    widget: SynopticWidget; live?: LiveValue; preview: boolean; onWrite?: (v: number) => Promise<boolean>;
    /** BACnet: give the command back (the point returns to a lower priority). */
    onRelease?: () => Promise<boolean>;
}) {
    const { t } = useTranslation();
    const cfg = widget.config ?? {};
    const current = num(live?.value);
    const [input, setInput] = useState('');
    const [sending, setSending] = useState(false);
    const [feedback, setFeedback] = useState<'ok' | 'err' | null>(null);
    const [confirmPending, setConfirmPending] = useState<number | null>(null);
    const [errMsg, setErrMsg] = useState<string | null>(null);
    const isPreview = preview;
    const lim = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);
    const spMin = lim(cfg.spMin), spMax = lim(cfg.spMax);

    const doWrite = async (v: number) => {
        if (!onWrite || sending) return;
        setSending(true);
        setErrMsg(null);
        try {
            const confirmed = await onWrite(v);
            setInput('');
            if (confirmed) setFeedback('ok');
        } catch (e) {
            // Say why: a bare cross left the operator guessing whether the PLC
            // refused, the permission was missing, or the network failed.
            const ax = e as { response?: { data?: { error?: string } }; message?: string };
            setErrMsg(ax.response?.data?.error ?? ax.message ?? null);
            setFeedback('err');
        } finally {
            setSending(false);
            setConfirmPending(null);
            setTimeout(() => setFeedback(null), 1500);
        }
    };

    const refuse = (why: string, ms: number) => {
        setErrMsg(why);
        setFeedback('err');
        setTimeout(() => setFeedback(null), ms);
    };

    const handleSend = async () => {
        if (!onWrite || isPreview) return;
        const v = readNumber(input);
        if (v === null) return;
        if (Number.isNaN(v)) { refuse(t('tags.problem.bad_number'), 5000); return; }
        // Limits that are not numbers are ignored rather than compared: NaN
        // made every comparison false, so a broken limit let any value through.
        if ((spMin !== undefined && v < spMin) || (spMax !== undefined && v > spMax)) {
            refuse(t('synopticWidget.out_of_range', { min: spMin === undefined ? '–' : numberText(spMin), max: spMax === undefined ? '–' : numberText(spMax) }), 2500);
            return;
        }
        if (cfg.confirmWrite) { setConfirmPending(v); return; }
        await doWrite(v);
    };

    const rangeHint = (spMin !== undefined || spMax !== undefined)
        ? spMin === undefined ? `≤ ${numberText(spMax!)}` : spMax === undefined ? `≥ ${numberText(spMin)}` : `${numberText(spMin)} … ${numberText(spMax)}`
        : null;

    // The arrow keys of a number field, from the present value.
    const step = (by: number) => {
        const from = numberOrNull(input) ?? current;
        if (from === null) return;
        const to = Number((from + by * (lim(cfg.spStep) ?? 1)).toPrecision(12));
        setInput(numberText(Math.min(spMax ?? to, Math.max(spMin ?? to, to))));
    };

    return (
        // relative: the confirmation overlay below is absolute and must cover
        // this widget, not whatever positioned ancestor happens to be above it.
        <div className={cn('relative w-full h-full flex flex-col items-center justify-center gap-1 px-2 overflow-hidden', PLATE)}>
            {confirmPending !== null && (
                <div className="absolute inset-0 z-10 flex flex-col items-center justify-center gap-1.5 bg-card px-2">
                    <span className="text-xs font-medium text-center leading-tight">{t('synopticWidget.confirm_write', { value: `${numberText(confirmPending)}${cfg.unit ? ` ${cfg.unit}` : ''}` })}</span>
                    <div className="flex gap-1.5">
                        <button type="button" onClick={() => setConfirmPending(null)} className="h-7 rounded-sm border border-input px-2.5 text-xs font-medium hover:bg-accent">{t('common.no')}</button>
                        <button type="button" disabled={sending} onClick={() => void doWrite(confirmPending)} className="h-7 rounded-sm bg-primary px-2.5 text-xs font-medium text-primary-foreground disabled:opacity-50">{t('common.yes')}</button>
                    </div>
                </div>
            )}
            <span className="flex w-full items-baseline justify-center gap-1.5 text-xs">
                {widget.label && <span className="truncate text-muted-foreground">{widget.label}</span>}
                <span className={cn('font-mono font-semibold whitespace-nowrap', current !== null && (live?.quality ?? 0) > 0 && 'text-muted-foreground')}>
                    {current !== null ? current.toFixed(dp(cfg.decimals)) : '–'}{cfg.unit ? ` ${cfg.unit}` : ''}
                </span>
                {current !== null && <Doubt quality={live?.quality} />}
            </span>
            {feedback === 'err' && errMsg
                ? <span className="text-xs text-status-critical truncate w-full text-center" title={errMsg}>{errMsg}</span>
                : rangeHint && <span className="text-xs text-muted-foreground truncate max-w-full leading-tight">{rangeHint}</span>}
            <div className="flex gap-1 w-full">
                <input type="text" inputMode="decimal"
                    value={input}
                    onChange={e => setInput(e.target.value)}
                    disabled={isPreview || sending}
                    onKeyDown={e => {
                        if (e.key === 'Enter') void handleSend();
                        else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') { e.preventDefault(); step(e.key === 'ArrowUp' ? 1 : -1); }
                    }}
                    aria-label={t('synopticWidget.new_value', { name: widget.label })}
                    className="flex-1 h-9 sm:h-7 min-w-0 rounded-sm border border-input bg-transparent px-1 text-center text-sm"
                    placeholder={cfg.unit ? String(cfg.unit) : ''} />
                <button type="button" onClick={() => void handleSend()}
                    disabled={isPreview || sending || input === ''}
                    aria-label={t('synopticWidget.send')} title={t('synopticWidget.send')}
                    className="flex h-9 sm:h-7 w-8 shrink-0 items-center justify-center rounded-sm bg-primary text-primary-foreground disabled:opacity-40">
                    {feedback === 'err' ? <X size={16} /> : sending ? <Loader2 size={16} className="animate-spin" /> : feedback === 'ok' ? <Check size={16} /> : <Send size={16} />}
                </button>
            </div>
            {onRelease && !isPreview && (
                <button type="button" disabled={sending}
                    onClick={() => {
                        setSending(true);
                        onRelease().then((confirmed) => { if (confirmed) setFeedback('ok'); }, (e: unknown) => {
                            const ax = e as { response?: { data?: { error?: string } }; message?: string };
                            setErrMsg(ax.response?.data?.error ?? ax.message ?? null);
                            setFeedback('err');
                        }).finally(() => { setSending(false); setTimeout(() => setFeedback(null), 1500); });
                    }}
                    className="text-xs text-muted-foreground hover:text-foreground underline underline-offset-2 disabled:opacity-40">
                    {t('synopticWidget.release')}
                </button>
            )}
        </div>
    );
}

function ImageWidget({ cfg }: { cfg: SynopticWidget['config'] }) {
    const { t } = useTranslation();
    const url = cfg?.imageUrl;
    const opacity = cfg?.opacity !== undefined ? cfg.opacity / 100 : 1;
    if (!url) {
        return (
            <div className="w-full h-full flex items-center justify-center rounded-sm border-2 border-dashed border-input">
                <span className="text-xs text-muted-foreground">{t('synopticWidget.image_placeholder')}</span>
            </div>
        );
    }
    return (
        <img src={url} alt=""
            style={{ width: '100%', height: '100%', objectFit: (cfg?.imageObjectFit as 'fill' | 'contain' | 'cover') ?? 'fill', display: 'block', opacity }}
            draggable={false} />
    );
}

// ── Widget dispatcher ───────────────────────────────────────────────────────

interface WidgetProps {
    widget: SynopticWidget;
    live?: LiveValue;
    /** All live values on the canvas, for multi-tag widgets (html). */
    liveMap?: Map<number, LiveValue>;
    /** Whether the device confirmed it: only then the widget shows a tick. */
    onWrite?: (value: number) => Promise<boolean>;
    inAlarm?: boolean;
    liveSecondary?: LiveValue;
    onNavigate?: () => void;
    /** html widgets: alarm state (ACTIVE / ACKNOWLEDGED) and value labels by
     *  tag, and how to carry out the page's commands. */
    alarmStates?: Map<number, string>;
    valueLabels?: Map<number, Record<string, string> | undefined>;
    onHtmlCommand?: (binding: HtmlBinding, command: HtmlCommand) => Promise<HtmlCommandResult>;
    /** html widgets: the page's history, alarm and acknowledge requests, and
     *  a counter bumped whenever an alarm of the synoptic changes. */
    onHtmlRequest?: (request: HtmlRequest) => Promise<HtmlRequestResult>;
    alarmRevision?: number;
    /** Gives back a BACnet command on the widget's tag; offered by setpoint
     *  and button widgets when set. The answer is that of onWrite. */
    onRelease?: () => Promise<boolean>;
    /**
     * Drawing the widget for the editor or the palette, with sample values.
     * Omitted, it is inferred from the absence of a live value — which is why
     * it is passed explicitly now: a pipe or a label has no main tag, so in
     * the operator's view it was taken for a preview, its flow never animated
     * and its {{value}} was never filled in.
     */
    preview?: boolean;
}

// Widgets whose drawing already says what the reading is worth, or that show
// no reading at all.
const SHOWS_OWN_QUALITY = new Set(['value', 'setpoint', 'label', 'clock', 'image', 'pipe', 'button', 'html']);

/** Whether any reading the widget shows was put there by a person. */
function isForced({ widget, live, liveSecondary, liveMap }: WidgetProps): boolean {
    const bindings = widget.type === 'html' ? (widget.config?.bindings as HtmlBinding[] | undefined) ?? [] : [];
    return [live, liveSecondary, ...bindings.map((b) => (b.tagId == null ? undefined : liveMap?.get(b.tagId)))].some((v) => v?.reason === 'manual');
}

const MARK = 'rounded-sm border bg-card px-1 text-xs leading-tight whitespace-nowrap';

export function SynopticWidgetView(props: WidgetProps) {
    const { t } = useTranslation();
    const { widget, live } = props;
    const isPreview = props.preview ?? live === undefined;
    const body = <WidgetBody {...props} preview={isPreview} />;
    if (isPreview) return body;
    const forced = isForced(props);
    // A symbol drawn from a bad or missing reading must not look like the
    // plant. A pump fed {v:1, q:2} spun green as RUN, and a tank at q:3 showed
    // its last level in the normal colour: 18 of the 20 widget types ignored
    // the quality the value widget already showed.
    const quality = widget.tagId == null || live === undefined || SHOWS_OWN_QUALITY.has(widget.type) ? 0 : live.quality;
    const bad = quality >= 2;
    const uncertain = quality === 1;
    // The same elements around the body whatever the marks: a mark that comes
    // or goes would mount it again, and with it a setpoint half typed, a
    // button held down, a page of its own.
    return (
        <div className="relative w-full h-full"
            title={forced ? qualityHint(t, 0, 'manual') : bad ? t('synopticWidget.quality_bad') : uncertain ? t('synopticWidget.quality_uncertain') : undefined}>
            <div className="w-full h-full" style={{ filter: bad ? 'grayscale(1) opacity(.45)' : uncertain ? 'saturate(.5) opacity(.8)' : undefined }}>{body}</div>
            {/* The hand hangs off the corner, as far as the page goes: inside, it covers the first digits of a label. */}
            <span className="pointer-events-none absolute z-10 flex gap-0.5"
                style={{ top: forced ? -Math.min(10, widget.y) : 0, left: forced ? -Math.min(12, widget.x) : 0 }}>
                {forced && (
                    <span className={cn(MARK, 'pointer-events-auto flex items-center px-0.5 border-status-warning text-status-warning')}>
                        <Hand size={16} role="img" aria-label={qualityLabel(t, 0, 'manual')} />
                    </span>
                )}
                {(bad || uncertain) && (
                    <span className={cn(MARK, bad ? 'border-status-critical text-status-critical' : 'border-status-warning text-status-warning')}>
                        {bad ? t('synopticWidget.quality_bad') : '?'}
                    </span>
                )}
            </span>
        </div>
    );
}

function WidgetBody({ widget, live, liveMap, onWrite, inAlarm, liveSecondary, onNavigate, preview, alarmStates, valueLabels, onHtmlCommand, onHtmlRequest, alarmRevision, onRelease }: WidgetProps & { preview: boolean }) {
    const { t, i18n } = useTranslation();
    const cfg = widget.config || {};
    const n = num(live?.value);
    const badQuality = live !== undefined && live.quality >= 2;
    // Quality 1 is UNCERTAIN (stale OPC-UA sample, partially-failed Modbus read).
    // It used to render as an ordinary trustworthy number here, even though the
    // tag list shows it with a yellow dot — so the same reading looked suspect
    // on one screen and perfectly normal on the SCADA mimic the operator watches.
    const uncertainQuality = live !== undefined && live.quality === 1;
    const alarm = inAlarm ?? false;
    const blinkClass = alarm && cfg.blinkOnAlarm ? 'animate-pulse' : '';
    // In a preview there is no reading: the symbol shows itself at work.
    const levelColor = preview && n === null ? (cfg.color || PLANT.level) : resolveNumericColor(n, cfg, alarm, 'level');

    switch (widget.type) {
        case 'value': {
            const color = resolveNumericColor(n, cfg, alarm, 'text');
            const decimals = dp(cfg.decimals);
            const noDataText = (cfg.noDataText as string | undefined) ?? '–';
            // A multi-state or binary point shows its state's name ("Comfort")
            // where the tag has one, not the number.
            const stateText = widget.tagId != null ? valueLabel(valueLabels?.get(widget.tagId), live?.value) : null;
            const txt = stateText ?? (n === null ? (preview ? '123.4' : noDataText) : n.toFixed(decimals));
            const prefix = cfg.prefix as string | undefined;
            const n2 = num(liveSecondary?.value);
            const bgColor = (cfg.bgColor as string | undefined) ?? undefined;
            const extra = (n2 !== null ? 1 : 0) + (badQuality || uncertainQuality ? 1 : 0) + (cfg.showTimestamp && live !== undefined ? 1 : 0);
            return (
                // Its own background, light or dark, decides the colour of what is on it.
                <div className={cn('w-full h-full flex flex-col items-center justify-center px-2 overflow-hidden', PLATE, bgColor && plantScreen(bgColor),
                    alarm && 'border-2 border-signal-critical', blinkClass)}
                    style={{ background: bgColor }}>
                    {widget.label && <span className="text-xs text-muted-foreground truncate w-full text-center leading-tight">{widget.label}</span>}
                    <span className="font-mono font-semibold leading-none whitespace-nowrap"
                        style={{
                            color,
                            // Shrink rather than clip: overflow-hidden on the box
                            // meant a long reading lost its leading digits, which
                            // reads as a smaller number rather than as an error.
                            fontSize: fitFontSize(
                                `${prefix ?? ''}${txt}${cfg.unit ?? ''}`,
                                widget.w - 16,
                                (widget.h - (widget.label ? 18 : 4) - extra * 16) * 0.8,
                                cfg.fontSize ?? 24,
                            ),
                        }}>
                        {prefix ? <span className="text-muted-foreground font-normal text-[0.65em] mr-0.5">{prefix}</span> : null}
                        {txt}{cfg.unit ? <span className="text-muted-foreground font-normal text-[0.65em] ml-1">{cfg.unit}</span> : null}
                    </span>
                    {n2 !== null && <span className="text-xs text-muted-foreground leading-tight">{t('synopticWidget.setpoint_short', { value: n2.toFixed(decimals) })}</span>}
                    {badQuality && <span className="text-xs text-status-critical leading-tight">{t('synopticWidget.quality_bad')}</span>}
                    {uncertainQuality && <span className="text-xs text-status-warning leading-tight">{t('synopticWidget.quality_uncertain')}</span>}
                    {cfg.showTimestamp && live !== undefined && (
                        // The SAMPLE's timestamp, not the wall clock. This used
                        // to render new Date(), so it ticked forward even while
                        // the value was frozen — actively convincing the
                        // operator that a dead feed was live, which is the exact
                        // opposite of what this option is for.
                        <span className="text-xs text-muted-foreground leading-tight">
                            {live.timestamp ? new Date(live.timestamp).toLocaleTimeString(i18n.language) : '--:--:--'}
                        </span>
                    )}
                </div>
            );
        }
        case 'indicator': {
            const on = isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const shape = cfg.indicatorShape as string | undefined;
            const labelPos = cfg.labelPosition as string | undefined;
            const side = labelPos === 'right' || labelPos === 'left';
            // A lamp: lit it is full, off it is only its ring.
            const lamp = (
                <span className="block aspect-square shrink-0 border-2"
                    style={{
                        width: side ? undefined : '55%', height: side ? '60%' : undefined, maxWidth: 40, maxHeight: 40,
                        background: on || alarm || cfg.colorOff ? color : PLANT.body, borderColor: on || alarm ? color : PLANT.idle,
                        borderRadius: shape === 'square' ? 4 : shape === 'diamond' ? 0 : '50%',
                        transform: shape === 'diamond' ? 'rotate(45deg) scale(.8)' : undefined,
                    }} />
            );
            const name = widget.label && <span className={cn('text-xs truncate leading-tight', !side && 'w-full text-center')}>{widget.label}</span>;
            return (
                <div className={cn('w-full h-full flex items-center', side ? 'gap-2 px-2' : 'flex-col justify-center gap-1', blinkClass)}>
                    {labelPos === 'left' ? <>{name}{lamp}</> : <>{lamp}{name}</>}
                </div>
            );
        }
        case 'gauge': {
            const min = cfg.min ?? 0, max = cfg.max ?? 100;
            const unit = cfg.showUnit || !widget.label ? (cfg.unit ?? '') : '';
            return (
                <div className={cn('w-full h-full', blinkClass)}>
                    <GaugeSymbol value={n === null ? '–' : n.toFixed(dp(cfg.decimals ?? 1))}
                        pct={n === null ? (preview ? 0.6 : null) : Math.max(0, Math.min(1, (n - min) / ((max - min) || 1)))}
                        min={min} max={max} color={levelColor}
                        label={[widget.label, unit].filter(Boolean).join(', ')} cfg={cfg} />
                </div>
            );
        }
        case 'tank':
        case 'silo': {
            const min = cfg.min ?? 0, max = cfg.max ?? 100;
            const pct = n === null ? (preview ? 60 : 0) : ((n - min) / ((max - min) || 1)) * 100;
            const clamped = Math.max(0, Math.min(100, pct));
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 relative min-h-0">
                        {widget.type === 'silo' ? <SiloSymbol pct={clamped} color={levelColor} />
                            : <TankSymbol pct={clamped} color={levelColor} horizontal={cfg.tankOrientation === 'horizontal'} />}
                        {(cfg.showPercentage || cfg.showValue) && n !== null && (
                            <span className="absolute inset-0 flex items-center justify-center">
                                <span className="rounded-sm bg-card px-1 font-mono text-sm font-semibold leading-tight text-card-foreground whitespace-nowrap">
                                    {cfg.showPercentage ? `${clamped.toFixed(0)}%` : `${n.toFixed(dp(cfg.decimals))}${cfg.unit ? ` ${cfg.unit}` : ''}`}
                                </span>
                            </span>
                        )}
                    </div>
                    <Caption name={widget.label} />
                </div>
            );
        }
        case 'pump':
        case 'motor':
        case 'fan':
        case 'mixer':
        case 'compressor':
        case 'heater': {
            const on = preview ? true : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const Machine = { motor: MotorSymbol, fan: FanSymbol, mixer: MixerSymbol, compressor: CompressorSymbol, heater: HeaterSymbol, pump: PumpSymbol }[widget.type];
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0"><Machine on={on} color={color} spinSpeed={cfg.spinSpeed as string | undefined} /></div>
                    <Caption name={widget.label} state={cfg.showStatus && t(on ? 'synopticWidget.running' : 'synopticWidget.stopped')}
                        color={alarm ? PLANT.alarmText : undefined} />
                </div>
            );
        }
        case 'valve': {
            const on = preview ? true : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const posTag = num(liveSecondary?.value);
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0">
                        <ValveSymbol open={on || alarm} color={color} valveType={cfg.valveType as string | undefined}
                            positionPct={cfg.tagPosition != null ? posTag : on ? 100 : 0} />
                    </div>
                    <Caption name={widget.label} state={cfg.showPosition && posTag !== null && `${posTag.toFixed(0)}%`} />
                </div>
            );
        }
        case 'damper':
        case 'coil': {
            // The position: a separate tag, or the main one when it is a
            // number (a valve or damper output in %); a true/false tag is
            // open or closed.
            const raw = live?.value;
            const position = cfg.tagPosition != null ? num(liveSecondary?.value)
                : typeof raw === 'number' ? raw : null;
            const on = preview ? true : !badQuality && (position !== null ? position > 0 : isOn(n, cfg));
            const color = resolveBinaryColor(on, cfg, alarm);
            const pos = preview ? 60 : position;
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0">
                        {widget.type === 'damper'
                            ? <DamperSymbol open={on} color={color} positionPct={pos} />
                            : <CoilSymbol on={on} coilType={cfg.coilType as string | undefined} positionPct={pos} />}
                    </div>
                    <Caption name={widget.label} state={cfg.showPosition && pos !== null && `${pos.toFixed(0)}%`} />
                </div>
            );
        }
        case 'filter':
        case 'recovery':
        case 'humidifier':
        case 'chiller':
        case 'boiler': {
            const on = preview ? widget.type !== 'filter' : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const Machine = { filter: FilterSymbol, recovery: RecoverySymbol, humidifier: HumidifierSymbol, chiller: ChillerSymbol, boiler: BoilerSymbol }[widget.type];
            const state = widget.tagId != null ? valueLabel(valueLabels?.get(widget.tagId), live?.value) : null;
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0"><Machine on={on} color={color} /></div>
                    <Caption name={widget.label} state={cfg.showStatus && (state ?? t(on ? 'synopticWidget.on' : 'synopticWidget.off'))}
                        color={alarm ? PLANT.alarmText : undefined} />
                </div>
            );
        }
        case 'breaker':
        case 'disconnector':
        case 'transformer':
        case 'busbar':
        case 'line':
        case 'meter': {
            // Single-line diagram: energized (closed), de-energized (open) or
            // unknown, from the tag; a double point with doublePoint.
            const state = preview ? 'energized' : electricalState(live?.value, live?.quality,
                { doublePoint: cfg.doublePoint === true, threshold: typeof cfg.energizedAbove === 'number' ? cfg.energizedAbove : 0 });
            const color = state === 'energized' ? ((cfg.colorOn as string | undefined) ?? ELECTRICAL_COLORS.energized)
                : state === 'deenergized' ? ((cfg.colorOff as string | undefined) ?? ELECTRICAL_COLORS.deenergized)
                    : ELECTRICAL_COLORS.unknown;
            if (widget.type === 'meter') {
                const text = n === null ? (cfg.unit as string | undefined) ?? 'M' : `${n.toFixed(dp(cfg.decimals, 0))}${cfg.unit ? ` ${cfg.unit}` : ''}`;
                return <div className={cn('w-full h-full', blinkClass)} title={widget.label}><MeterSymbol state={state} color={color} text={text} /></div>;
            }
            const Part = { breaker: BreakerSymbol, disconnector: DisconnectorSymbol, transformer: TransformerSymbol,
                busbar: BusbarSymbol, line: LineSymbol }[widget.type];
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)} title={widget.label}>
                    <div className="flex-1 min-h-0"><Part state={state} color={color} /></div>
                    {(widget.type === 'breaker' || widget.type === 'disconnector' || widget.type === 'transformer') && <Caption name={widget.label} />}
                </div>
            );
        }
        case 'lighting':
        case 'conveyor': {
            // A conveyor's tag can also be a run bit or a speed, where 2 and 3
            // are no state: its warning and fault values count only when given.
            const isConveyor = widget.type === 'conveyor';
            const usual = isConveyor ? [] : undefined;
            const state = preview ? 'ok' : systemState(n, live?.quality, cfg.faultValues ?? usual, cfg.warnValues ?? usual);
            const on = preview || ((state === 'ok' || state === 'warning') && isOn(n, cfg));
            const color = state === 'ok' || alarm ? resolveBinaryColor(on, cfg, alarm) : SYSTEM_COLORS[state];
            const System = isConveyor ? ConveyorSymbol : LightingSymbol;
            const plain = isConveyor ? (on ? 'running' : 'stopped') : (on ? 'on' : 'off');
            // The state's name where the tag has one; a bad reading names none.
            const text = state === 'unknown' ? null
                : (widget.tagId != null ? valueLabel(valueLabels?.get(widget.tagId), live?.value) : null)
                ?? (cfg.showStatus && state === 'ok' ? t(`synopticWidget.${plain}`) : null);
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)} data-state={state}>
                    <div className="relative flex-1 min-h-0">
                        <System on={on} color={color} />
                        {/* On the lamps' light, not on a lamp. */}
                        <StateMark state={state} className={isConveyor ? 'top-0 right-0' : 'bottom-0 inset-x-0 mx-auto'} />
                    </div>
                    <Caption name={widget.label} state={text}
                        color={alarm || state === 'fault' ? PLANT.alarmText : state === 'warning' ? PLANT.warningText : undefined} />
                </div>
            );
        }
        case 'duct': {
            const flowTag = cfg.tagFlow != null ? liveSecondary : live;
            const flowOn = preview || (flowTag !== undefined && flowTag.quality < 2 && isOn(num(flowTag.value), cfg));
            const color = (cfg.colorOn as string | undefined) ?? PLANT.cold;
            return (
                <div className="w-full h-full">
                    <DuctSymbol flowOn={flowOn} color={color} supply={cfg.ductType !== 'extract'} />
                </div>
            );
        }
        case 'pipe': {
            const flowTagValue = liveSecondary && liveSecondary.quality < 2 ? num(liveSecondary.value) : null;
            const flowOn = cfg.flowEnabled ? (
                cfg.tagFlow != null ? isOn(flowTagValue, cfg) : true
            ) : false;
            return (
                <PipeSymbol color={cfg.color || PLANT.pipe}
                    pipeShape={cfg.pipeShape as string | undefined}
                    cfg={cfg}
                    w={widget.w}
                    h={widget.h}
                    flowOn={preview ? false : flowOn} />
            );
        }
        case 'label': {
            // The bound tag is config.tagBinding, delivered as liveSecondary: a
            // label has no main tag, so reading live left {{value}} unfilled.
            const boundValue = liveSecondary && liveSecondary.quality < 2 ? num(liveSecondary.value) : null;
            const rawText = widget.label || t('synopticWidget.label_default');
            const displayText = cfg.tagBinding != null && !preview
                ? rawText.split('{{value}}').join(boundValue !== null ? boundValue.toFixed(dp(cfg.decimals)) : '–')
                : rawText;
            const align = (cfg.textAlign as 'left' | 'center' | 'right' | undefined) ?? 'center';
            return (
                <div className={cn('w-full h-full flex items-center', align === 'left' ? 'justify-start' : align === 'right' ? 'justify-end' : 'justify-center')}
                    style={{
                        lineHeight: 1.3,
                        color: cfg.color || undefined,
                        fontSize: cfg.fontSize ?? 16,
                        fontWeight: cfg.bold ? 660 : 400,
                        fontStyle: cfg.italic ? 'italic' : 'normal',
                        textAlign: align,
                        background: (cfg.labelBgColor as string | undefined) ?? 'transparent',
                        borderRadius: 4,
                        padding: '2px 4px',
                    }}>
                    <span className="truncate">{displayText}</span>
                    {boundValue !== null && !preview && <span className="ml-1 flex"><Doubt quality={liveSecondary?.quality} /></span>}
                </div>
            );
        }
        case 'bargraph': {
            const min = cfg.min ?? 0, max = cfg.max ?? 100;
            const pct = Math.max(0, Math.min(100, n === null ? (preview ? 50 : 0) : ((n - min) / ((max - min) || 1)) * 100));
            const vertical = !!cfg.vertical;
            const text = cfg.showBarValue && n !== null ? `${n.toFixed(dp(cfg.decimals ?? 1))}${cfg.unit ? ` ${cfg.unit}` : ''}` : '';
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="relative flex-1 min-h-0 overflow-hidden rounded-sm border-2" style={{ background: PLANT.body, borderColor: PLANT.line }}>
                        <div className="absolute bottom-0 left-0" style={{ background: levelColor, width: vertical ? '100%' : `${pct}%`, height: vertical ? `${pct}%` : '100%' }} />
                        {text && (
                            <span className="absolute inset-0 flex items-center justify-center">
                                <span className={cn('rounded-sm bg-card px-1 font-mono text-xs font-semibold leading-tight whitespace-nowrap text-card-foreground', vertical && '-rotate-90')}>{text}</span>
                            </span>
                        )}
                    </div>
                    <Caption name={widget.label} />
                </div>
            );
        }
        case 'button': {
            const on = isOn(n, cfg);
            const color = alarm ? PLANT.alarm : (cfg.color || PLANT.running);
            return <ButtonWidget widget={widget} active={on} color={color} preview={preview}
                stateKnown={live !== undefined && !badQuality && n !== null}
                onWrite={onWrite} onNavigate={onNavigate} />;
        }
        case 'clock':
            return <ClockWidget widget={widget} />;
        case 'setpoint':
            return <SetpointWidget widget={widget} live={live} preview={preview} onWrite={onWrite} onRelease={onRelease} />;
        case 'image':
            return <ImageWidget cfg={cfg} />;
        case 'html': {
            const bindings = (cfg.bindings as HtmlBinding[] | undefined) ?? [];
            return (
                <HtmlWidget
                    htmlSource={cfg.htmlSource as string | undefined}
                    bindings={bindings}
                    tsProp={cfg.tsProp as string | undefined}
                    liveMap={preview ? undefined : liveMap}
                    alarms={preview ? undefined : alarmStates}
                    labels={valueLabels}
                    onCommand={preview ? undefined : onHtmlCommand}
                    onRequest={preview ? undefined : onHtmlRequest}
                    alarmRevision={alarmRevision}
                    title={widget.label || undefined}
                />
            );
        }
        default:
            return null;
    }
}

// label is an i18n key: render it with t(label). The catalog itself lives in
// ./widgetCatalog.ts so this file only exports components (fast refresh).
