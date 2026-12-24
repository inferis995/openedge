import { describe, expect, it } from 'vitest';
import { isNetworkOnly, notificationFromPush, routeRequest, safeTarget, shellCacheName, staleCaches } from './swCore';

const ORIGIN = 'https://scada.example.com';
const PRECACHED = new Set(['/index.html', '/assets/index-abc.js', '/icons/icon-192.png']);
const req = (url: string, mode = 'cors', method = 'GET', auth = false) => ({
    url, mode, method, headers: { has: (h: string) => auth && h.toLowerCase() === 'authorization' },
});

describe('service worker routing', () => {
    it('never answers the API or the server paths', () => {
        for (const p of ['/api/alarms/active', '/api/ws/x', '/oauth/authorize', '/.well-known/openid-configuration',
            '/health', '/ready', '/mqtt', '/swagger/index.html', '/metrics', '/widget-frame.html']) {
            expect(isNetworkOnly(p)).toBe(true);
            expect(routeRequest(req(ORIGIN + p, 'navigate'), ORIGIN, PRECACHED)).toBe('network');
        }
        expect(isNetworkOnly('/alarms')).toBe(false);
        expect(isNetworkOnly('/apidocs')).toBe(false);
    });

    it('gives the app shell to page navigations and the precache to its files', () => {
        expect(routeRequest(req(ORIGIN + '/alarms/42', 'navigate'), ORIGIN, PRECACHED)).toBe('shell');
        expect(routeRequest(req(ORIGIN + '/m?source=pwa', 'navigate'), ORIGIN, PRECACHED)).toBe('shell');
        expect(routeRequest(req(ORIGIN + '/assets/index-abc.js'), ORIGIN, PRECACHED)).toBe('precache');
        expect(routeRequest(req(ORIGIN + '/assets/other.js'), ORIGIN, PRECACHED)).toBe('network');
    });

    it('asks the server when another site shows the app in a frame', () => {
        expect(routeRequest({ ...req(ORIGIN + '/synoptics/1', 'navigate'), destination: 'document' }, ORIGIN, PRECACHED)).toBe('shell');
        expect(routeRequest({ ...req(ORIGIN + '/synoptics/1', 'navigate'), destination: 'iframe' }, ORIGIN, PRECACHED)).toBe('network');
    });

    it('leaves writes, other origins and credentialed requests to the network', () => {
        expect(routeRequest(req(ORIGIN + '/assets/index-abc.js', 'cors', 'POST'), ORIGIN, PRECACHED)).toBe('network');
        expect(routeRequest(req('https://tiles.example.org/1/2/3.png'), ORIGIN, PRECACHED)).toBe('network');
        expect(routeRequest(req(ORIGIN + '/assets/index-abc.js', 'cors', 'GET', true), ORIGIN, PRECACHED)).toBe('network');
        expect(routeRequest(req('not a url'), ORIGIN, PRECACHED)).toBe('network');
    });
});

describe('push notifications', () => {
    it('renders the server payload and opens the alarm', () => {
        const n = notificationFromPush({
            title: 'CRITICAL · reactor_temp', body: 'Temperature exceeded limit (102.3 / 95)', tag: 'alarm-42',
            url: '/alarms/42', alarm_id: 42, severity: 'critical', status: 'ACTIVE', ts: 1700000000000,
        });
        expect(n.title).toBe('CRITICAL · reactor_temp');
        expect(n.options.tag).toBe('alarm-42');
        expect(n.options.data).toEqual({ url: '/alarms/42', alarm_id: 42 });
        expect(n.options.requireInteraction).toBe(true);
        expect(n.options.renotify).toBe(true);
        expect(n.options.timestamp).toBe(1700000000000);
    });

    it('does not insist for warnings or returns to normal', () => {
        expect(notificationFromPush({ severity: 'warning', title: 'x' }).options.requireInteraction).toBe(false);
        expect(notificationFromPush({ severity: 'critical', status: 'CLEARED' }).options.requireInteraction).toBe(false);
    });

    it('always shows something, even for a payload it cannot read', () => {
        for (const bad of [null, 'text', 42, { title: 7 }]) {
            const n = notificationFromPush(bad);
            expect(n.title).toBe('OpenEdge');
            expect(n.options.data.url).toBe('/alarms');
        }
    });

    it('opens only paths of this application', () => {
        expect(safeTarget('/alarms/7')).toBe('/alarms/7');
        for (const bad of ['https://evil.example', '//evil.example/x', 'javascript:alert(1)', '/\\evil', 7, undefined]) {
            expect(safeTarget(bad)).toBe('/alarms');
        }
    });
});

describe('shell caches', () => {
    it('deletes the other versions only', () => {
        const cur = shellCacheName('v2');
        expect(staleCaches(['openedge-shell-v1', cur, 'someone-else'], cur)).toEqual(['openedge-shell-v1']);
    });
});
