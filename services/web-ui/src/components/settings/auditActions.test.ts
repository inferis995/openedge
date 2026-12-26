import { beforeAll, describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { auditActionName } from './auditActions';

describe('the names of the audit log', () => {
    beforeAll(async () => { await i18n.changeLanguage('it'); });
    const name = (code: string) => auditActionName(code, i18n.t);

    it('knows an object by its route too: plural, with hyphens', () => {
        expect(name('assessments.actions.create')).toBe('Assessment OT, creazione');
        expect(name('ot-zones.conduits.delete')).toBe('Zone e condotti, eliminazione');
        expect(name('production-orders.update')).toBe('Ordini di produzione, modifica');
        expect(name('utility.pv.plants.create')).toBe('Fotovoltaico, creazione');
    });

    it('does not call a creation what was only asked with a POST', () => {
        expect(name('gateways.test.create')).toBe('Gateway, prova');
        expect(name('batches.release.create')).toBe('Batch, rilascio');
        expect(name('alarms.return-to-service.create')).toBe('Allarmi, rimessa in servizio');
        expect(name('energy.meters.create')).toBe('Energia, creazione');
        expect(name('gateways.bacnet.discover.create')).toBe('Gateway');
    });

    it('does not say an interlock was deleted when its bypass was taken away', () => {
        expect(name('interlocks.bypass.delete')).toBe('Interblocchi');
        expect(name('interlocks.delete')).toBe('Interblocchi, eliminazione');
    });

    it('leaves a code it does not know to who asked', () => {
        expect(name('something.odd')).toBeNull();
    });
});
