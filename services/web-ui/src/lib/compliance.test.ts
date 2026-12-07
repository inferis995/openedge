import { describe, expect, it } from 'vitest';

import { limitsText, parseReading, withinLimits } from './haccp';
import { RETRY_CODES, useSignatureStore, withSignature } from './signature';

describe('HACCP helpers', () => {
    it('writes the critical limits as an inspector reads them', () => {
        expect(limitsText({ limit_max: 4, unit: '°C' })).toBe('≤ 4 °C');
        expect(limitsText({ limit_min: 75, unit: '°C' })).toBe('≥ 75 °C');
        expect(limitsText({ limit_min: 0, limit_max: 4, unit: '°C' })).toBe('0 … 4 °C');
        expect(limitsText({})).toBe('');
    });
    it('keeps a value on the limit within it', () => {
        expect(withinLimits({ limit_max: 4 }, 4)).toBe(true);
        expect(withinLimits({ limit_max: 4 }, 4.01)).toBe(false);
        expect(withinLimits({ limit_min: 75 }, 74.9)).toBe(false);
        expect(withinLimits({ limit_min: 0, limit_max: 4 }, 0)).toBe(true);
    });
    it('reads an operator’s number with a comma or a dot', () => {
        expect(parseReading('3,5')).toBe(3.5);
        expect(parseReading(' -18.2 ')).toBe(-18.2);
        expect(parseReading('')).toBeNull();
        expect(parseReading('3,5,1')).toBeNull();
        expect(parseReading('abc')).toBeNull();
    });
});

describe('electronic signature', () => {
    const sig = { password: 'p', totp: '123456', meaning: 'approved', reason: '' };
    it('adds the signature to the request body, whatever its form', () => {
        expect(JSON.parse(withSignature('{"value":42}', sig))).toEqual({ value: 42, signature: sig });
        expect(JSON.parse(withSignature({ note: 'x' }, sig))).toEqual({ note: 'x', signature: sig });
        expect(JSON.parse(withSignature(undefined, sig))).toEqual({ signature: sig });
        expect(JSON.parse(withSignature('not json', sig))).toEqual({ signature: sig });
    });
    it('asks again only for what the signer can correct', () => {
        expect(RETRY_CODES.has('signature_reauth_failed')).toBe(true);
        expect(RETRY_CODES.has('signature_mfa_required')).toBe(true);
        expect(RETRY_CODES.has('signature_two_person')).toBe(false);
        expect(RETRY_CODES.has('signature_not_interactive')).toBe(false);
    });
    it('answers a pending request when another one comes, and on cancel', async () => {
        const store = useSignatureStore.getState();
        const first = store.ask({ action: 'recipe.load', meanings: ['performed'], mfa: false });
        const second = store.ask({ action: 'alarm.close', meanings: ['reviewed'], mfa: true }, 'wrong password');
        await expect(first).resolves.toBeNull();
        expect(useSignatureStore.getState().request?.error).toBe('wrong password');
        useSignatureStore.getState().settle(sig);
        await expect(second).resolves.toEqual(sig);
        expect(useSignatureStore.getState().request).toBeNull();
    });
});
