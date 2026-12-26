import { describe, expect, it } from 'vitest';
import i18n from '@/i18n';
import { auditChange, auditName, auditReason, auditSubject, auditValue, recordName } from './auditRecord';

const e = (action: string, details?: Record<string, unknown>) => ({ action, details });

describe('what an audit record says', () => {
    it('finds what was touched: a name, then the id the action is about', () => {
        expect(auditSubject(e('cmms.work_order.create', { number: 'WO-2026-00012', work_order_id: 12 }))).toEqual({ name: 'WO-2026-00012' });
        expect(auditSubject(e('cmms.work_order.part', { qty: 1, org_id: 2, part_id: 3, work_order_id: 11 }))).toEqual({ id: '11', kind: 'work_order' });
        expect(auditSubject(e('batches.release.create', { route: '/api/batches/:id/release', params: { id: '5' }, status: 200 }))).toEqual({ id: '5' });
        expect(auditSubject(e('esign.sign', { record_type: 'batch', record_id: '5', printed_name: 'A' }))).toEqual({ kind: 'batch', id: '5' });
        expect(auditSubject(e('login', { role: 'admin' }))).toEqual({});
        expect(auditSubject(e('login'))).toEqual({});
    });

    it('reads old and new value, and does not take a period or an HTTP answer for one', () => {
        expect(auditChange(e('batch.state', { from: 'running', to: 'complete' }))).toEqual({ before: 'running', after: 'complete' });
        expect(auditChange(e('batch.parameter', { from: 0, to: 4.5 }))).toEqual({ before: '0', after: '4.5' });
        expect(auditChange(e('mes.order.release', { status: 'released' }))).toEqual({ before: '', after: 'released' });
        expect(auditChange(e('tags.create', { status: 201, method: 'POST' }))).toEqual({ before: '', after: '' });
        expect(auditChange(e('tenant_billing.statements.generate', { from: '2026-12-17', to: '2026-12-23' }))).toEqual({ before: '', after: '' });
    });

    it('gives the reason, or what made it fail', () => {
        expect(auditReason(e('batch.command', { reason: '', comment: 'fine turno' }))).toBe('fine turno');
        expect(auditReason(e('tag.write', { error: 'writes are off' }))).toBe('writes are off');
        expect(auditReason(e('login'))).toBe('');
    });

    it('names the actions of this area and leaves the others to the common names', async () => {
        await i18n.changeLanguage('it');
        expect(auditName('compliance.retention.holds.release.create', i18n.t)).toBe('Blocchi legali, rilascio');
        expect(auditName('haccp.reading', i18n.t)).toBe('HACCP, lettura');
        expect(auditName('tag.write', i18n.t)).toBe('Tag, scrittura');
        expect(auditName('something.odd', i18n.t)).toBe('something.odd');
    });

    it('names the states and the records it knows and leaves the others as written', async () => {
        await i18n.changeLanguage('it');
        expect(auditValue('batch.state', 'running', i18n.t)).toBe('In esecuzione');
        expect(auditValue('batch.state', 'nowhere', i18n.t)).toBe('nowhere');
        expect(auditValue('assessment.action.update', 'cancelled', i18n.t)).toBe('Annullata');
        expect(auditValue('incident.update', 'contained', i18n.t)).toBe('Contenuto');
        expect(auditValue('tag.write', '42', i18n.t)).toBe('42');
        expect(recordName('access_review', i18n.t)).toBe('Revisione degli accessi');
        expect(recordName('something_new', i18n.t)).toBe('something_new');
    });
});
