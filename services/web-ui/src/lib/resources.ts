// Pure logic of the pages of Risorse e prenotazioni (docs/modules/RESOURCES.md):
// what they work out from the API's answers and what their forms send, kept
// apart so it is tested.
import { addDays, isSameDay, startOfDay, startOfWeek } from 'date-fns';

import type {
    Booking, BookingInput, ChargesReport, Connector, ConnectorInput, OnOff, Resource, ResourceAction, ResourceInput, ResourcePlan, ResourceStatus,
    ResourceSettings, RunWindow, Service, ServiceInput,
} from '@/api/resources';
import { fromLocalInput, toLocalInput } from '@/lib/incidents';

// ── now ─────────────────────────────────────────────────────────────────

/** Whether a hand holds the resource on or off at now. */
export function isForced(r: Pick<Resource, 'mode' | 'mode_until'>, now: number): boolean {
    return r.mode !== 'auto' && (!r.mode_until || Date.parse(r.mode_until) > now);
}

/**
 * How a resource stands: on or off as it should be, waiting for its command,
 * its command failed, not commanded (no point, or switched off by an
 * administrator).
 */
export type RunState = OnOff | 'waiting' | 'failed' | 'uncommanded' | 'suspended';

export function runState(r: ResourceStatus, last?: ResourceAction): RunState {
    if (!r.command_tag_id) return 'uncommanded';
    if (!r.enabled) return 'suspended';
    if (r.state === r.desired) return r.desired;
    return last && !last.ok && last.action === r.desired ? 'failed' : 'waiting';
}

/** The last command of each resource (actions come oldest first). */
export function lastActions(actions: ResourceAction[]): Map<number, ResourceAction> {
    return new Map(actions.map((a) => [a.resource_id, a]));
}

/** Why a resource should be as it should: a hand, a booking (under way, to come, just over), nothing. */
export interface Why { kind: 'manual' | 'booking' | 'before' | 'after' | 'none'; booking?: Booking }

export function whyNow(r: ResourceStatus, bookings: Map<number, Booking>, now: number): Why {
    if (isForced(r, now)) return { kind: 'manual' };
    if (!r.window) return { kind: 'none' };
    const list = bookingsOf(r.window, bookings);
    if (list.length === 0) return { kind: 'booking' };
    const current = list.find((b) => Date.parse(b.from) <= now && now < Date.parse(b.to));
    if (current) return { kind: 'booking', booking: current };
    const next = list.find((b) => Date.parse(b.from) > now);
    if (next) return { kind: 'before', booking: next };
    return { kind: 'after', booking: list[list.length - 1] };
}

/** The bookings that call for a window, among those at hand, by time. */
export function bookingsOf(w: RunWindow, bookings: Map<number, Booking>): Booking[] {
    return w.bookings.flatMap((id) => bookings.get(id) ?? []).sort((a, b) => Date.parse(a.from) - Date.parse(b.from));
}

/** What to call a booking: its title, else its identifier. */
export const bookingLabel = (b: Pick<Booking, 'title' | 'external_id'>) => b.title || b.external_id;

/** The words without the empty ones and the repeated ones, in order. */
export const distinct = (words: string[]) => [...new Set(words.filter(Boolean))].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));

/** The system a booking comes from: a connector's name, `api` for one sent with an API key, '' for one written here. */
export const sourceName = (b: Pick<Booking, 'source'>, api: string) =>
    (b.source.startsWith('connector:') ? b.source.slice('connector:'.length) : b.source === 'api' ? api : '');

/** Who overrode a resource, from a command's reason ("manual:anna"), '' for a booking. */
export const manualBy = (reason: string) => (reason.startsWith('manual:') ? reason.slice('manual:'.length) : '');

// ── the timeline ────────────────────────────────────────────────────────

/** A stretch of a timeline: left offset and width in % of the span. */
export interface Segment { left: number; width: number }

/** The part of start–end in [from, to] (ms), null when there is none. */
export function segment(start: string | number, end: string | number, from: number, to: number): Segment | null {
    const a = Math.max(from, new Date(start).getTime());
    const b = Math.min(to, new Date(end).getTime());
    if (!(b > a) || to <= from) return null;
    return { left: (100 * (a - from)) / (to - from), width: (100 * (b - a)) / (to - from) };
}

/**
 * When a resource ran, from the commands that were sent (oldest first) and
 * the last one before them: one still on ran until now.
 */
export function runs(actions: ResourceAction[], before: ResourcePlan['before'], from: number, to: number, now: number): Segment[] {
    const sent = actions.filter((a) => a.ok);
    const out: Segment[] = [];
    let start: string | number | null = before === 'on' ? from : null;
    const close = (end: string | number) => {
        const s = start !== null && segment(start, end, from, to);
        if (s) out.push(s);
        start = null;
    };
    for (const a of sent) {
        if (a.action === 'on') start ??= a.at;
        else if (start !== null) close(a.at);
    }
    if (start !== null) close(Math.min(now, to));
    return out;
}

/** Bookings on as few rows as keep the overlapping ones apart. */
export function lanes(bookings: Booking[]): Booking[][] {
    const out: Booking[][] = [];
    for (const b of [...bookings].sort((x, y) => Date.parse(x.from) - Date.parse(y.from))) {
        const free = out.find((lane) => Date.parse(lane[lane.length - 1].to) <= Date.parse(b.from));
        if (free) free.push(b);
        else out.push([b]);
    }
    return out;
}

// ── bookings ────────────────────────────────────────────────────────────

export type BookingState = 'cancelled' | 'finished' | 'under_way' | 'late' | 'planned';

export function bookingState(b: Booking, now: number): BookingState {
    if (b.cancelled) return 'cancelled';
    if (b.actual_end || Date.parse(b.to) <= now) return 'finished';
    if (Date.parse(b.from) <= now) return 'under_way';
    return startDelay(b) > 0 ? 'late' : 'planned';
}

/** How many minutes after its planned start it began, or is to begin (0: on time, early or not known). */
export function startDelay(b: Booking): number {
    const at = b.actual_start ?? b.estimated_start;
    return at && b.start ? Math.max(0, Math.round((Date.parse(at) - Date.parse(b.start)) / 60_000)) : 0;
}

/** Whether another system said when it is expected, or when it really was. */
export const hasLiveTimes = (b: Booking) => !!(b.estimated_start || b.estimated_end || b.actual_start || b.actual_end);

/** Two times as read on a day: the hour alone, with the date for what falls on another day. */
export function spanText(from: string, to: string, lang: string, day: Date): string {
    return `${atText(from, lang, day)} – ${atText(to, lang, day)}`;
}

export function atText(at: string, lang: string, day: Date): string {
    const d = new Date(at);
    const hour = { hour: '2-digit', minute: '2-digit' } as const;
    return isSameDay(d, day) ? d.toLocaleTimeString(lang, hour) : d.toLocaleString(lang, { day: 'numeric', month: 'short', ...hour });
}

export type BookingView = 'day' | 'week';

/** The day, or the week from Monday, that holds `day`: local midnights, the end excluded. */
export function viewPeriod(view: BookingView, day: Date): { from: Date; to: Date } {
    const from = view === 'week' ? startOfWeek(day, { weekStartsOn: 1 }) : startOfDay(day);
    return { from, to: addDays(from, view === 'week' ? 7 : 1) };
}

/** The bookings under the day they begin on (the first one for those begun before), the days without any left out. */
export function byDay(bookings: Booking[], from: Date): { day: Date; bookings: Booking[] }[] {
    const out: { day: Date; bookings: Booking[] }[] = [];
    for (const b of [...bookings].sort((x, y) => Date.parse(x.from) - Date.parse(y.from))) {
        const day = startOfDay(Math.max(Date.parse(b.from), from.getTime()));
        const last = out[out.length - 1];
        if (last && isSameDay(last.day, day)) last.bookings.push(b);
        else out.push({ day, bookings: [b] });
    }
    return out;
}

// ── forms ───────────────────────────────────────────────────────────────

/** A code as the server keeps it. */
export const asCode = (s: string) => s.trim().toUpperCase();

/**
 * The number typed, null for an empty field (never NaN, never 0 by accident).
 * The comma of a decimal is read here: a number field of a browser in
 * English drops it, and 0,25 becomes 25.
 */
export function typedNumber(s: string): number | null {
    const v = s.trim() === '' ? NaN : Number(s.trim().replace(',', '.'));
    return Number.isFinite(v) ? v : null;
}

/** Whether one of the fields holds something that is no number. */
const notNumbers = (...fields: string[]) => fields.some((s) => s.trim() !== '' && typedNumber(s) === null);

const typed = (v: number | null | undefined) => (v === null || v === undefined ? '' : String(v));

export interface ResourceForm {
    code: string; name: string; kind: string; site_id: number | null;
    command_tag_id: number | null; on_value: string; off_value: string; off_mode: ResourceInput['off_mode'];
    lead_min: string; lag_min: string; power_kw: string; fixed_start: string; fixed_end: string;
    /** The days chosen, all of them for every day. */
    fixed_days: number[];
    avail_tag_id: number | null; services: ResourceInput['services']; enabled: boolean;
}

/** The days of a week as they are read, from Monday (0 is Sunday). */
export const WEEK = [1, 2, 3, 4, 5, 6, 0];

/** The form of a resource, or of a new one with what the server would give it. */
export function resourceForm(r?: Resource): ResourceForm {
    return {
        code: r?.code ?? '', name: r?.name ?? '', kind: r?.kind ?? '', site_id: r?.site_id ?? null,
        command_tag_id: r?.command_tag_id ?? null, on_value: typed(r?.on_value ?? 1), off_value: typed(r?.off_value ?? 0), off_mode: r?.off_mode ?? 'write',
        lead_min: typed(r?.lead_min), lag_min: typed(r?.lag_min),
        power_kw: r?.power_kw ? typed(r.power_kw) : '', fixed_start: r?.fixed_start ?? '05:00', fixed_end: r?.fixed_end ?? '23:00',
        fixed_days: r?.fixed_days?.length ? r.fixed_days : WEEK,
        avail_tag_id: r?.avail_tag_id ?? null,
        services: (r?.services ?? []).map(({ service_id, run_tag_id, power_tag_id }) => ({ service_id, run_tag_id, power_tag_id })),
        enabled: r?.enabled ?? true,
    };
}

export function resourceInput(f: ResourceForm): ResourceInput {
    return {
        ...f, code: asCode(f.code), name: f.name.trim(), kind: f.kind.trim(),
        on_value: typedNumber(f.on_value) ?? 1, off_value: typedNumber(f.off_value) ?? 0,
        lead_min: typedNumber(f.lead_min), lag_min: typedNumber(f.lag_min), power_kw: typedNumber(f.power_kw) ?? 0,
        fixed_days: f.fixed_days.length === WEEK.length ? [] : f.fixed_days,
    };
}

/** What stops a resource from being saved, as the end of an i18n key. */
export function resourceProblem(f: ResourceForm): 'code' | 'number' | 'days' | 'service' | 'service_tag' | null {
    if (!f.code.trim()) return 'code';
    if (notNumbers(f.on_value, f.off_value, f.lead_min, f.lag_min, f.power_kw)) return 'number';
    if (f.fixed_days.length === 0) return 'days';
    if (f.services.some((s) => !s.service_id)) return 'service';
    if (f.services.some((s) => !s.run_tag_id && !s.power_tag_id)) return 'service_tag';
    return null;
}

export interface ServiceForm { code: string; name: string; rate_per_hour: string; price_kwh: string; run_threshold_kw: string }

/** The power over which a service runs when none is given, as the server's. */
export const RUN_THRESHOLD_KW = 0.5;

export const serviceForm = (s?: Service): ServiceForm => ({
    code: s?.code ?? '', name: s?.name ?? '', rate_per_hour: typed(s?.rate_per_hour ?? 0), price_kwh: typed(s?.price_kwh),
    run_threshold_kw: typed(s?.run_threshold_kw ?? RUN_THRESHOLD_KW),
});

/** An empty price is the organization's (null), 0 is a price. */
export const serviceInput = (f: ServiceForm): ServiceInput => ({
    code: asCode(f.code), name: f.name.trim(), rate_per_hour: typedNumber(f.rate_per_hour) ?? 0, price_kwh: typedNumber(f.price_kwh),
    run_threshold_kw: typedNumber(f.run_threshold_kw) ?? RUN_THRESHOLD_KW,
});

/** What stops a service from being saved, as the end of an i18n key. */
export function serviceProblem(f: ServiceForm): 'code' | 'number' | null {
    if (!f.code.trim()) return 'code';
    return notNumbers(f.rate_per_hour, f.price_kwh, f.run_threshold_kw) ? 'number' : null;
}

type Figures = 'lead_min' | 'lag_min' | 'default_min' | 'merge_gap_min' | 'price_kwh';
export type SettingsForm = Omit<ResourceSettings, Figures> & Record<Figures, string>;

export const settingsForm = (s: ResourceSettings): SettingsForm => ({
    ...s, lead_min: typed(s.lead_min), lag_min: typed(s.lag_min), default_min: typed(s.default_min), merge_gap_min: typed(s.merge_gap_min),
    price_kwh: typed(s.price_kwh),
});

/** The zone of an organization that chose none, as the server's. */
export const DEFAULT_TIMEZONE = 'Europe/Rome';

/** The settings to save, null while a value is missing: an empty field is not a 0. */
export function settingsInput(f: SettingsForm): ResourceSettings | null {
    const [lead_min, lag_min, default_min, merge_gap_min, price_kwh] =
        [f.lead_min, f.lag_min, f.default_min, f.merge_gap_min, f.price_kwh].map(typedNumber);
    if (lead_min === null || lag_min === null || !default_min || merge_gap_min === null || price_kwh === null || !f.currency.trim()) return null;
    return { timezone: f.timezone.trim() || DEFAULT_TIMEZONE, currency: f.currency.trim(), energy_tag_id: f.energy_tag_id, lead_min, lag_min, default_min, merge_gap_min, price_kwh };
}

export interface BookingForm { resource: string; start: string; end: string; title: string; customer: string; people: string }

/** The form of a booking, its times in the browser's zone. */
export const bookingForm = (b?: Partial<Booking>): BookingForm => ({
    resource: b?.resource ?? '', start: toLocalInput(b?.start), end: toLocalInput(b?.end),
    title: b?.title ?? '', customer: b?.customer ?? '', people: typed(b?.people),
});

/**
 * What to send of a booking's form: everything filled in for a new one, what
 * changed for one there (the rest may have been updated meanwhile by the
 * system it comes from). An emptied field is null.
 */
export function bookingInput(f: BookingForm, b?: Booking): BookingInput {
    const was = bookingForm(b);
    const sent: BookingInput = {
        resource: asCode(f.resource) || null, start: fromLocalInput(f.start) ?? null, end: fromLocalInput(f.end) ?? null,
        title: f.title.trim() || null, customer: f.customer.trim() || null, people: typedNumber(f.people),
    };
    const keep = (Object.keys(was) as (keyof BookingForm)[]).filter((k) => (b ? f[k] !== was[k] : sent[k] !== null));
    return Object.fromEntries(keep.map((k) => [k, sent[k]]));
}

/** What stops a booking from being saved, as the end of an i18n key. */
export function bookingProblem(f: BookingForm, b?: Booking): 'resource' | 'time' | 'order' | null {
    if (!f.resource.trim() && !b) return 'resource';
    if (!f.start && !f.end && !(b && hasLiveTimes(b))) return 'time';
    if (f.start && f.end && new Date(f.end) <= new Date(f.start)) return 'order';
    return null;
}

// ── connectors ──────────────────────────────────────────────────────────

/** The fields of a mapping most lists have, and those of a list with one row for each start and each end. */
export const MAIN_FIELDS = ['external_id', 'title', 'resource', 'customer', 'people', 'start', 'end', 'status'];
export const EVENT_FIELDS = ['event', 'time', 'estimated', 'actual'];
/** The times of a booking's row: an event's row has its own, and may have some of these too. */
export const SPAN_FIELDS = ['start', 'end', 'estimated_start', 'estimated_end', 'actual_start', 'actual_end'];

export interface ConnectorForm {
    name: string; kind: ConnectorInput['kind']; enabled: boolean;
    url: string; items_path: string; interval_min: string; auth_header: string; auth_prefix: string;
    /** null: the stored key stays; '' removes it. */
    secret: string | null;
    delimiter: string; time_layout: string; date_layout: string; start_values: string; end_values: string; cancel_values: string;
    /** One row for each start and each end, rather than for each booking. */
    events: boolean;
    mapping: Record<string, string>;
}

export function connectorForm(c?: Connector): ConnectorForm {
    const cfg = c?.config;
    const words = (l: string[] | null | undefined) => (l ?? []).join(', ');
    return {
        name: c?.name ?? '', kind: c?.kind ?? 'csv', enabled: c?.enabled ?? true,
        url: cfg?.url ?? '', items_path: cfg?.items_path ?? '', interval_min: cfg?.interval_min ? String(cfg.interval_min) : '',
        auth_header: cfg?.auth_header ?? '', auth_prefix: cfg?.auth_prefix ?? '', secret: null,
        delimiter: cfg?.delimiter === '\t' ? 'tab' : cfg?.delimiter || ';', time_layout: cfg?.format?.time_layout ?? '', date_layout: cfg?.format?.date_layout ?? '',
        start_values: words(cfg?.format?.start_values), end_values: words(cfg?.format?.end_values), cancel_values: words(cfg?.format?.cancel_values),
        events: !!c?.mapping.event, mapping: { ...c?.mapping },
    };
}

export function connectorInput(f: ConnectorForm): ConnectorInput {
    const words = (s: string) => s.split(',').map((w) => w.trim()).filter(Boolean);
    // The times of a booking mapped for an event's row are the form's too, which shows them.
    const mapping = Object.fromEntries(Object.entries(f.mapping).map(([k, v]) => [k, v.trim()]).filter(([k, v]) => v && (f.events || !EVENT_FIELDS.includes(k))));
    // The server reads the events only when their column is named.
    if (f.events) mapping.event ??= 'event';
    return {
        name: f.name.trim(), kind: f.kind, enabled: f.enabled, mapping,
        config: {
            ...(f.kind === 'csv' ? { delimiter: f.delimiter } : {
                url: f.url.trim(), items_path: f.items_path.trim(), interval_min: typedNumber(f.interval_min) ?? 0,
                auth_header: f.auth_header.trim(), auth_prefix: f.auth_prefix.trim(),
            }),
            format: {
                time_layout: f.time_layout.trim(), date_layout: f.date_layout.trim(), cancel_values: words(f.cancel_values),
                start_values: f.events ? words(f.start_values) : [], end_values: f.events ? words(f.end_values) : [],
            },
        },
        ...(f.secret === null ? {} : { secret: f.secret }),
    };
}

/** A connector's last run, read from the server's one line. */
export interface LastRun { state: 'never' | 'failed' | 'errors' | 'ok'; counts?: Record<'records' | 'created' | 'updated' | 'unchanged' | 'errors', number>; note: string }

export function lastRun(status: string): LastRun {
    if (!status) return { state: 'never', note: '' };
    const m = /^(\d+) records: (\d+) new, (\d+) updated, (\d+) unchanged, (\d+) errors(?:: ([\s\S]*))?$/.exec(status);
    if (!m) return { state: 'failed', note: status.replace(/^error: /, '') };
    const [records, created, updated, unchanged, errors] = m.slice(1, 6).map(Number);
    return { state: errors ? 'errors' : 'ok', counts: { records, created, updated, unchanged, errors }, note: m[6] ?? '' };
}

// ── charges ─────────────────────────────────────────────────────────────

export type PeriodKind = 'month' | 'last_month' | 'free';

const DAY = 86_400_000;

/** How far ahead of UTC a zone's clocks are at an instant, in ms. */
function zoneAhead(at: number, zone: string): number {
    const parts = new Intl.DateTimeFormat('en-US', {
        timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric',
    }).formatToParts(at);
    const [y, mo, d, h, mi, s] = (['year', 'month', 'day', 'hour', 'minute', 'second'] as const).map((k) => Number(parts.find((p) => p.type === k)?.value));
    return Date.UTC(y, mo - 1, d, h, mi, s) - Math.floor(at / 1000) * 1000;
}

/** The day it is in a zone, as YYYY-MM-DD. */
export const today = (now: number, zone: string) => new Date(now + zoneAhead(now, zone)).toISOString().slice(0, 10);

/** A day some days later, or earlier. */
export const dayAfter = (day: string, days = 1) => new Date(Date.parse(`${day}T00:00:00Z`) + days * DAY).toISOString().slice(0, 10);

/** The first day of a day's month. */
export const monthOf = (day: string) => `${day.slice(0, 8)}01`;

/** The instant a day begins in a zone (NaN for no day). */
function dayStart(day: string, zone: string): number {
    const wall = Date.parse(`${day}T00:00:00Z`);
    if (Number.isNaN(wall)) return NaN;
    // The clocks may change between the guess and the answer: asked again there.
    const at = wall - zoneAhead(wall - zoneAhead(wall, zone), zone);
    // A day whose midnight the change skips begins after it, not at 23:00 of the day before.
    return today(at, zone) === day ? at : wall - zoneAhead(at, zone);
}

/**
 * The instants of a period, never beyond now: hours to come saved nothing
 * yet. Its days and months are those of the zone; a free one is between two
 * days, both included; null when it has none.
 */
export function figuresPeriod(kind: PeriodKind, first: string, last: string, now: number, zone: string): { from: string; to: string } | null {
    const month = monthOf(today(now, zone));
    const from = dayStart(kind === 'month' ? month : kind === 'last_month' ? monthOf(dayAfter(month, -1)) : first, zone);
    const end = kind === 'month' ? now : kind === 'last_month' ? dayStart(month, zone) : last ? dayStart(dayAfter(last), zone) : NaN;
    if (!(from < end) || from >= now) return null;
    return { from: new Date(from).toISOString(), to: new Date(Math.min(end, now)).toISOString() };
}

/** A price by the kWh, with the decimals an amount has not. */
export function unitPrice(v: number, lang: string, currency = 'EUR'): string {
    const digits = { minimumFractionDigits: 2, maximumFractionDigits: 4 };
    try {
        return v.toLocaleString(lang, { style: 'currency', currency, ...digits });
    } catch {
        // The settings take any word for the currency, the browser only ISO codes.
        return `${v.toLocaleString(lang, digits)} ${currency}`;
    }
}

/** What the customers owe, and what was used that has none to charge. */
export function totals(r: ChargesReport): { charged: number; unattributed: number } {
    const nobody = r.by_customer.find((c) => c.customer === '')?.total ?? 0;
    return { charged: r.total - nobody, unattributed: nobody };
}
