import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { connectionTestText } from './connectionTest';

describe('connectionTestText', () => {
    const say = (code: string | undefined, message: string, address?: string) =>
        connectionTestText({ success: false, code, message, address }, i18n.getFixedT('it'));

    it('says in Italian what the server found', () => {
        expect(say('no_answer', 'no answer from 10.0.0.5:102: i/o timeout', '10.0.0.5:102')).toBe('Nessuna risposta da 10.0.0.5:102');
        expect(say('opcua_failed', 'OPC UA connection failed: BadUserAccessDenied')).toContain('BadUserAccessDenied');
        for (const code of ['answers', 'opcua_session', 'simulated', 'only_driver', 'own_broker', 'blocked'])
            expect(say(code, 'in English', 'x:1')).not.toContain('English');
    });

    it('leaves what it does not know as it came', () => {
        expect(say(undefined, 'host is not set')).toBe('host is not set');
        expect(say('new_one', 'something else')).toBe('something else');
    });
});
