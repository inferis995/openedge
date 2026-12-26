import { describe, expect, it } from 'vitest';
import type { Booking, ChargesReport, Connector, Resource, ResourceAction, ResourceStatus } from '@/api/resources';
import {
    atText, bookingForm, bookingInput, bookingProblem, bookingState, byDay, connectorForm, connectorInput, figuresPeriod, isForced, lanes, lastActions, lastRun,
    manualBy, resourceForm, resourceInput, resourceProblem, runs, runState, segment, serviceForm, serviceInput, serviceProblem, settingsForm, settingsInput, sourceName,
    startDelay, today, totals, typedNumber, unitPrice, viewPeriod, whyNow,
} from './resources';

const t0 = Date.parse('2026-06-10T08:00:00Z');
const iso = (h: number) => new Date(t0 + h * 3600_000).toISOString();
const booking = (id: number, from: number, to: number, more: Partial<Booking> = {}): Booking => ({
    id, external_id: `B-${id}`, title: '', resource: 'ROOM-1', customer: '', status: '', cancelled: false, start: iso(from), end: iso(to),
    from: iso(from), to: iso(to), source: 'manual', updated_at: iso(-9), ...more,
});
const resource = (more: Partial<ResourceStatus> = {}): ResourceStatus => ({
    id: 1, code: 'ROOM-1', name: '', kind: 'room', site_id: null, command_tag_id: 7, on_value: 1, off_value: 0, off_mode: 'write', lead_min: null, lag_min: null,
    power_kw: 0, fixed_start: '05:00', fixed_end: '23:00', fixed_days: [], avail_tag_id: null, services: [], mode: 'auto', mode_until: null, mode_by: '', state: 'off',
    state_changed_at: null, enabled: true, desired: 'off', ...more,
});
const action = (h: number, what: 'on' | 'off', ok = true, more: Partial<ResourceAction> = {}): ResourceAction => ({
    id: h, resource_id: 1, resource: 'ROOM-1', action: what, reason: 'booking', ok, detail: '', attempts: 1, at: iso(h), ...more,
});

describe('how a resource stands', () => {
    it('is forced until the override ends', () => {
        expect(isForced({ mode: 'on', mode_until: null }, t0)).toBe(true);
        expect(isForced({ mode: 'on', mode_until: iso(1) }, t0)).toBe(true);
        expect(isForced({ mode: 'on', mode_until: iso(-1) }, t0)).toBe(false);
        expect(isForced({ mode: 'auto', mode_until: null }, t0)).toBe(false);
    });

    it('tells a command on its way from one that failed', () => {
        const r = resource({ desired: 'on' });
        expect(runState(r)).toBe('waiting');
        expect(runState(r, action(0, 'on', false))).toBe('failed');
        // The failure of the command before is not this one's.
        expect(runState(r, action(0, 'off', false))).toBe('waiting');
        expect(runState({ ...r, state: 'on' }, action(0, 'on'))).toBe('on');
        expect(runState({ ...r, command_tag_id: null })).toBe('uncommanded');
        expect(runState({ ...r, enabled: false })).toBe('suspended');
        expect(lastActions([action(0, 'on', false), action(1, 'on')]).get(1)?.ok).toBe(true);
    });

    it('says why: a hand, a booking under way, to come or over, nothing', () => {
        const window = { start: iso(-1), end: iso(5), bookings: [2, 1] };
        const known = new Map([[1, booking(1, 0, 1)], [2, booking(2, 3, 4)]]);
        const why = (h: number, r = resource({ window })) => { const w = whyNow(r, known, t0 + h * 3600_000); return [w.kind, w.booking?.id]; };
        expect(why(-0.5)).toEqual(['before', 1]);
        expect(why(0.5)).toEqual(['booking', 1]);
        expect(why(2)).toEqual(['before', 2]);
        expect(why(4.5)).toEqual(['after', 2]);
        expect(why(0.5, resource({ window, mode: 'off' }))).toEqual(['manual', undefined]);
        expect(why(0.5, resource())).toEqual(['none', undefined]);
        expect(whyNow(resource({ window }), new Map(), t0)).toEqual({ kind: 'booking' });
    });

    it('names who overrode it', () => {
        expect(manualBy('manual:anna')).toBe('anna');
        expect(manualBy('booking')).toBe('');
    });
});

describe('the timeline', () => {
    const to = t0 + 10 * 3600_000;

    it('keeps the part of a stretch that is in it', () => {
        expect(segment(iso(-5), iso(5), t0, to)).toEqual({ left: 0, width: 50 });
        expect(segment(iso(8), iso(20), t0, to)).toEqual({ left: 80, width: 20 });
        expect(segment(iso(11), iso(12), t0, to)).toBeNull();
    });

    it('draws when it ran from the commands that were sent', () => {
        const now = t0 + 9 * 3600_000;
        expect(runs([action(1, 'on'), action(2, 'off', false), action(3, 'off'), action(8, 'on')], '', t0, to, now)).toEqual([{ left: 10, width: 20 }, { left: 80, width: 10 }]);
        // On since before the first of them.
        expect(runs([], 'on', t0, to, now)).toEqual([{ left: 0, width: 90 }]);
        expect(runs([action(3, 'off')], 'on', t0, to, now)).toEqual([{ left: 0, width: 30 }]);
        // Never on, though its first command was to switch it off.
        expect(runs([action(3, 'off')], '', t0, to, now)).toEqual([]);
        expect(runs([], 'off', t0, to, now)).toEqual([]);
    });

    it('puts overlapping bookings on rows of their own', () => {
        const rows = lanes([booking(3, 2, 4), booking(1, 0, 2), booking(2, 1, 3)]);
        expect(rows.map((r) => r.map((b) => b.id))).toEqual([[1, 3], [2]]);
    });
});

describe('bookings', () => {
    it('stand where their times say', () => {
        const at = (b: Booking) => bookingState(b, t0);
        expect(at(booking(1, 1, 2))).toBe('planned');
        expect(at(booking(1, 1, 2, { start: iso(0.5), estimated_start: iso(1) }))).toBe('late');
        expect(at(booking(1, -1, 2))).toBe('under_way');
        expect(at(booking(1, -1, 2, { actual_end: iso(-0.1) }))).toBe('finished');
        expect(at(booking(1, -2, -1))).toBe('finished');
        expect(at(booking(1, 1, 2, { cancelled: true }))).toBe('cancelled');
        expect(startDelay(booking(1, 1, 2, { start: iso(0.5), estimated_start: iso(1) }))).toBe(30);
        expect(startDelay(booking(1, 1, 2, { start: iso(1), estimated_start: iso(0.5) }))).toBe(0);
    });

    it('come from a connector, the API or a person', () => {
        expect(sourceName({ source: 'connector:Portal' }, 'api')).toBe('Portal');
        expect(sourceName({ source: 'api' }, 'another system')).toBe('another system');
        expect(sourceName({ source: 'manual' }, 'api')).toBe('');
    });

    it('are read a day or a week, from Monday', () => {
        const day = new Date(2026, 5, 10, 15);
        expect(viewPeriod('day', day)).toEqual({ from: new Date(2026, 5, 10), to: new Date(2026, 5, 11) });
        expect(viewPeriod('week', day)).toEqual({ from: new Date(2026, 5, 8), to: new Date(2026, 5, 15) });
        const at = (id: number, d: number, h: number) => booking(id, 0, 1, { from: new Date(2026, 5, d, h).toISOString() });
        // One begun before the period is under its first day.
        expect(byDay([at(3, 10, 9), at(1, 7, 22), at(2, 8, 9)], new Date(2026, 5, 8)).map((g) => [g.day.getDate(), g.bookings.map((b) => b.id)])).toEqual([[8, [1, 2]], [10, [3]]]);
    });

    it('show the date only on another day', () => {
        const day = new Date(2026, 5, 10);
        expect(atText(new Date(2026, 5, 10, 9, 5).toISOString(), 'it', day)).toBe('09:05');
        expect(atText(new Date(2026, 5, 11, 9, 5).toISOString(), 'it', day)).toBe('11 giu, 09:05');
    });

    it('send what was filled in, or what changed', () => {
        const f = { ...bookingForm(), resource: ' room-1 ', start: '2026-06-10T09:00' };
        expect(bookingInput(f)).toEqual({ resource: 'ROOM-1', start: new Date('2026-06-10T09:00').toISOString() });
        const b = booking(1, 0, 1, { title: 'Visit', people: 4 });
        expect(bookingInput(bookingForm(b), b)).toEqual({});
        // An emptied field is emptied, never a 0.
        expect(bookingInput({ ...bookingForm(b), people: '', customer: 'Acme' }, b)).toEqual({ people: null, customer: 'Acme' });
    });

    it('need a resource and times in order', () => {
        const f = { ...bookingForm(), resource: 'ROOM-1', start: '2026-06-10T09:00', end: '2026-06-10T10:00' };
        expect(bookingProblem(f)).toBeNull();
        expect(bookingProblem({ ...f, resource: ' ' })).toBe('resource');
        expect(bookingProblem({ ...f, start: '', end: '' })).toBe('time');
        expect(bookingProblem({ ...f, end: f.start })).toBe('order');
        expect(bookingProblem({ ...f, start: '', end: '' }, booking(1, 0, 1, { actual_start: iso(0) }))).toBeNull();
    });
});

describe('forms', () => {
    it('read a number, or nothing', () => {
        expect(['', ' ', '0', '1.5', 'x'].map(typedNumber)).toEqual([null, null, 0, 1.5, null]);
        // A decimal comma, whatever the browser speaks.
        expect(['0,25', '-1,5', '1.234,5'].map(typedNumber)).toEqual([0.25, -1.5, null]);
    });

    it('send a resource with null where the settings hold', () => {
        const input = resourceInput({ ...resourceForm(), code: ' bay-2 ', lead_min: '0', lag_min: '' });
        expect(input).toMatchObject({ code: 'BAY-2', lead_min: 0, lag_min: null, power_kw: 0, on_value: 1, off_value: 0, command_tag_id: null, enabled: true });
        const r: Resource = resource({ services: [{ service_id: 3, code: 'POWER', name: 'Power', run_tag_id: null, power_tag_id: 9 }] });
        expect(resourceInput(resourceForm(r)).services).toEqual([{ service_id: 3, run_tag_id: null, power_tag_id: 9 }]);
    });

    it('say what a resource misses', () => {
        const f = { ...resourceForm(), code: 'A' };
        expect(resourceProblem(f)).toBeNull();
        expect(resourceProblem({ ...f, code: '' })).toBe('code');
        expect(resourceProblem({ ...f, services: [{ service_id: 0, run_tag_id: 1, power_tag_id: null }] })).toBe('service');
        expect(resourceProblem({ ...f, services: [{ service_id: 1, run_tag_id: null, power_tag_id: null }] })).toBe('service_tag');
        // What is no number is told, not taken for an empty field.
        expect(resourceProblem({ ...f, lead_min: '10m' })).toBe('number');
    });

    it('send the days of the fixed hours, none for every day', () => {
        const r: Resource = resource({ fixed_days: [1, 5] });
        expect(resourceInput(resourceForm(r)).fixed_days).toEqual([1, 5]);
        expect(resourceInput(resourceForm()).fixed_days).toEqual([]);
        expect(resourceInput({ ...resourceForm(), fixed_days: [0, 1, 2, 3, 4, 5, 6] }).fixed_days).toEqual([]);
    });

    it('tell a service at no price from one at the organization\'s', () => {
        const f = { ...serviceForm(), code: 'air' };
        expect(serviceInput(f)).toEqual({ code: 'AIR', name: '', rate_per_hour: 0, price_kwh: null, run_threshold_kw: 0.5 });
        expect(serviceInput({ ...f, price_kwh: '0', run_threshold_kw: '0' })).toMatchObject({ price_kwh: 0, run_threshold_kw: 0 });
        expect(serviceInput({ ...f, price_kwh: '0,2875' }).price_kwh).toBe(0.2875);
        expect([f, { ...f, code: ' ' }, { ...f, price_kwh: '0,25 €' }].map(serviceProblem)).toEqual([null, 'code', 'number']);
    });

    it('do not take an empty setting for a 0', () => {
        const f = settingsForm({ timezone: 'Europe/Rome', lead_min: 30, lag_min: 0, default_min: 60, merge_gap_min: 15, price_kwh: 0.2, energy_tag_id: null, currency: 'EUR' });
        expect(settingsInput(f)).toMatchObject({ lead_min: 30, lag_min: 0, price_kwh: 0.2 });
        expect(settingsInput({ ...f, lead_min: '' })).toBeNull();
        expect(settingsInput({ ...f, default_min: '0' })).toBeNull();
        expect(settingsInput({ ...f, price_kwh: '0,31' })?.price_kwh).toBe(0.31);
        expect(settingsInput({ ...f, timezone: '' })?.timezone).toBe('Europe/Rome');
    });
});

describe('connectors', () => {
    const c: Connector = {
        id: 1, name: 'Portal', kind: 'rest', mapping: { external_id: 'id', start: 'begin' }, enabled: true, has_secret: true, last_status: '',
        config: { url: 'https://example.com', items_path: 'data', interval_min: 10, format: { time_layout: '', date_layout: '', start_values: null, end_values: null, cancel_values: ['void', 'no show'] } },
    };

    it('go back as they came, the secret left alone', () => {
        const input = connectorInput(connectorForm(c));
        expect(input).toEqual({
            name: 'Portal', kind: 'rest', enabled: true, mapping: c.mapping,
            config: {
                url: 'https://example.com', items_path: 'data', interval_min: 10, auth_header: '', auth_prefix: '',
                format: { time_layout: '', date_layout: '', start_values: [], end_values: [], cancel_values: ['void', 'no show'] },
            },
        });
        expect(connectorInput({ ...connectorForm(c), secret: '' }).secret).toBe('');
    });

    it('send only the fields of the rows they read', () => {
        const f = { ...connectorForm(c), events: true, start_values: 'IN, arrival', mapping: { external_id: 'id', time: ' when ', title: ' ' } };
        const input = connectorInput(f);
        expect(input.mapping).toEqual({ external_id: 'id', time: 'when', event: 'event' });
        expect(input.config.format.start_values).toEqual(['IN', 'arrival']);
        // An event's row may also carry a time of the booking: it is never removed in silence.
        const both = { external_id: 'id', event: 'type', time: 't', end: 'expected_out' };
        expect(connectorInput(connectorForm({ ...c, mapping: both })).mapping).toEqual(both);
        expect(connectorInput({ ...f, events: false }).mapping).toEqual({ external_id: 'id' });
    });

    it('tell how the last run went', () => {
        expect(lastRun('')).toEqual({ state: 'never', note: '' });
        expect(lastRun('error: pull: the server answered 503')).toEqual({ state: 'failed', note: 'pull: the server answered 503' });
        expect(lastRun('3 records: 1 new, 1 updated, 1 unchanged, 0 errors')).toMatchObject({ state: 'ok', counts: { records: 3, created: 1, errors: 0 } });
        expect(lastRun('3 records: 0 new, 1 updated, 1 unchanged, 1 errors: record 2: no start')).toMatchObject({ state: 'errors', note: 'record 2: no start' });
    });
});

describe('figures', () => {
    const now = Date.parse('2026-06-10T15:00:00Z');
    const rome = (kind: Parameters<typeof figuresPeriod>[0], first = '', last = '', at = now) => figuresPeriod(kind, first, last, at, 'Europe/Rome');

    it('cover a period that never goes beyond now', () => {
        expect(rome('month')).toEqual({ from: '2026-05-31T22:00:00.000Z', to: '2026-06-10T15:00:00.000Z' });
        expect(rome('last_month')).toEqual({ from: '2026-04-30T22:00:00.000Z', to: '2026-05-31T22:00:00.000Z' });
        expect(rome('free', '2026-06-02', '2026-06-03')).toEqual({ from: '2026-06-01T22:00:00.000Z', to: '2026-06-03T22:00:00.000Z' });
        expect(rome('free', '2026-06-02', '2026-06-30')?.to).toBe('2026-06-10T15:00:00.000Z');
        expect(rome('free', '2026-06-03', '2026-06-02')).toBeNull();
        expect(rome('free', '2026-06-11', '2026-06-12')).toBeNull();
        expect(rome('free', '', '2026-06-02')).toBeNull();
    });

    it('follow the days of the site, also when they are not the browser\'s', () => {
        // Half past midnight of July in Rome, still June in London.
        const july = Date.parse('2026-06-30T22:30:00Z');
        expect(today(july, 'Europe/Rome')).toBe('2026-07-01');
        expect(today(july, 'America/New_York')).toBe('2026-06-30');
        expect(rome('month', '', '', july)?.from).toBe('2026-06-30T22:00:00.000Z');
        expect(figuresPeriod('last_month', '', '', Date.parse('2027-01-15T12:00:00Z'), 'America/New_York')).toEqual({ from: '2026-12-01T05:00:00.000Z', to: '2027-01-01T05:00:00.000Z' });
        // The days the clocks change are an hour longer and shorter.
        const after = Date.parse('2026-12-01T00:00:00Z');
        expect(rome('free', '2026-10-25', '2026-10-25', after)).toEqual({ from: '2026-10-24T22:00:00.000Z', to: '2026-10-25T23:00:00.000Z' });
        expect(rome('free', '2026-03-29', '2026-03-29', after)).toEqual({ from: '2026-03-28T23:00:00.000Z', to: '2026-03-29T22:00:00.000Z' });
        // Where they change at midnight, the day begins at one.
        expect(figuresPeriod('free', '2026-09-06', '2026-09-06', after, 'America/Santiago')).toEqual({ from: '2026-09-06T04:00:00.000Z', to: '2026-09-07T03:00:00.000Z' });
    });

    it('show a price by the kWh with its decimals', () => {
        expect([0.2875, 0.3, 0.004].map((v) => unitPrice(v, 'en', 'EUR'))).toEqual(['€0.2875', '€0.30', '€0.004']);
        expect(unitPrice(0.25, 'en', 'crediti')).toBe('0.25 crediti');
    });

    it('keep apart what nobody can be charged for', () => {
        expect(totals({ total: 30, by_customer: [{ customer: 'Acme', total: 20 }, { customer: '', total: 10 }] } as ChargesReport)).toEqual({ charged: 20, unattributed: 10 });
        expect(totals({ total: 0, by_customer: [] as ChargesReport['by_customer'] } as ChargesReport)).toEqual({ charged: 0, unattributed: 0 });
    });
});
