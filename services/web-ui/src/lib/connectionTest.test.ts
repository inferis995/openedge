import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { connectionTestText } from './connectionTest';

// The sentences of TestConnection in internal/handlers/gateways.go.
describe('connectionTestText', () => {
    const say = (m: string) => connectionTestText(m, i18n.getFixedT('it'));

    it('says in Italian what the server says in English', () => {
        expect(say('Connection failed to 10.10.1.10:102')).toBe('Nessuna risposta da 10.10.1.10:102');
        expect(say('OPC UA connection failed to plc.local:4840')).toBe('Nessuna risposta da plc.local:4840');
        expect(say('Successfully connected to 10.10.1.10:502')).toBe('Risposta da 10.10.1.10:502');
        expect(say('Successfully connected to OPC UA server at plc.local:4840')).toBe('Risposta da plc.local:4840');
        expect(say('This server does not connect to that address (outbound policy). If the device is on the plant\'s network, start the gateway and read its health status instead.')).toMatch(/^Le regole di uscita/);
        expect(say('Modbus RTU on /dev/ttyUSB0. A serial port is opened by the driver container on the machine it is wired to, so it cannot be reached from here — start the gateway and read its health status.')).toMatch(/^La porta seriale \/dev\/ttyUSB0/);
    });

    it('leaves a sentence it does not know as it is', () => {
        expect(say('No route to host')).toBe('No route to host');
    });
});
