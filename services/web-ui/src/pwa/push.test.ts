import { afterEach, describe, expect, it, vi } from 'vitest';
import { pushApi } from '@/api/push';
import {
    defaultDeviceName, pushSupport, resyncPush, setUnsubscribeOnLogout, unsubscribeOnLogout, urlBase64ToUint8Array,
} from './push';

const UA_IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1';
const UA_PIXEL = 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Mobile Safari/537.36';

afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    localStorage.clear();
});

describe('push helpers', () => {
    it('decodes the server key from base64url', () => {
        // 0xfb 0xff 0xbf → "-_-_" in base64url, "+/+/" in base64.
        expect(Array.from(urlBase64ToUint8Array('-_-_'))).toEqual([0xfb, 0xff, 0xbf]);
        expect(urlBase64ToUint8Array('BA').length).toBe(1);
    });

    it('names a device from its browser', () => {
        expect(defaultDeviceName(UA_IPHONE)).toBe('Safari · iPhone');
        expect(defaultDeviceName(UA_PIXEL)).toBe('Chrome · Android');
    });

    it('says push needs HTTPS, and the home screen on iOS', () => {
        vi.stubGlobal('isSecureContext', false);
        expect(pushSupport()).toBe('insecure');
        vi.stubGlobal('isSecureContext', true);
        vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(UA_IPHONE);
        expect(pushSupport()).toBe('ios-needs-install');
    });

    it('remembers the sign-out choice per device', () => {
        expect(unsubscribeOnLogout()).toBe(false);
        setUnsubscribeOnLogout(true);
        expect(unsubscribeOnLogout()).toBe(true);
    });

    it('does not hand another user the subscription left on a shared phone', async () => {
        const subscribe = vi.spyOn(pushApi, 'subscribe').mockResolvedValue({ id: 1 });
        // A browser subscription exists, made for user 7.
        localStorage.setItem('openedge.push.subscribed', JSON.stringify({ userId: 7, endpoint: 'https://fcm.googleapis.com/old' }));
        vi.stubGlobal('isSecureContext', true);
        vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(UA_PIXEL);
        vi.stubGlobal('PushManager', function PushManager() {});
        vi.stubGlobal('Notification', { permission: 'granted' });
        const sub = { endpoint: 'https://fcm.googleapis.com/renewed', toJSON: () => ({ endpoint: 'https://fcm.googleapis.com/renewed', keys: {} }) };
        Object.defineProperty(navigator, 'serviceWorker', {
            configurable: true,
            value: { getRegistration: async () => ({ pushManager: { getSubscription: async () => sub } }) },
        });
        await resyncPush(8); // another user signed in
        expect(subscribe).not.toHaveBeenCalled();
        await resyncPush(7); // the owner: the renewed endpoint goes to the server
        expect(subscribe).toHaveBeenCalledTimes(1);
        expect(JSON.parse(localStorage.getItem('openedge.push.subscribed') || '{}').endpoint).toBe('https://fcm.googleapis.com/renewed');
        await resyncPush(7); // unchanged now: nothing to send
        expect(subscribe).toHaveBeenCalledTimes(1);
    });
});
