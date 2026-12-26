import { describe, expect, it } from 'vitest';
import { rightsOf } from '@/hooks/useProductionAccess';
import { typedQuantity, typeKey } from '@/lib/keypad';
import { allowedActions, cancellable } from '@/lib/mes';
import { changedOrder, orderForm } from '@/lib/orderForm';
import { quantityEntry } from '@/lib/quantityEntry';
import type { ProductionOrder } from '@/api/mes';

const type = (keys: string) => [...keys].reduce(typeKey, '');

describe('the keypad', () => {
    it('types a quantity, one comma, and takes the last key back', () => {
        expect(type('12,5')).toBe('12,5');
        expect(type(',5')).toBe('0,5');
        expect(type('1,2,3')).toBe('1,23');
        expect(type('07')).toBe('7');
        expect(type('12⌫')).toBe('1');
        expect(typedQuantity('12,5')).toBe(12.5);
        expect(typedQuantity('')).toBe(0);
    });
    it('stops a key held down', () => expect(type('1'.repeat(20))).toHaveLength(9));
});

describe('the form of an order', () => {
    const order = { id: 7, code: 'ODP-1', item: 'A', quantity: 100, uom: 'pz', asset_id: 3, status: 'running' } as ProductionOrder;
    it('sends nothing that did not change', () => expect(changedOrder(orderForm(order), order)).toEqual({}));
    it('sends what changed, and 0 for a machine taken away', () => {
        expect(changedOrder({ ...orderForm(order), quantity: '120', asset_id: '', notes: ' x ' }, order)).toEqual({ quantity: 120, asset_id: 0, notes: 'x' });
    });
    it('sends of a new one what was filled in, its unit too', () => {
        expect(changedOrder({ ...orderForm(), code: ' ODP-2 ', quantity: '5' })).toEqual({ code: 'ODP-2', uom: 'pz', quantity: 5 });
    });
});

describe('who may do what', () => {
    const none = { all: false, areas: [] };
    const a = { manager: none, planner: none, read_only: none };
    it('is an operator without a role', () => expect(rightsOf(a, false)).toEqual({ manage: false, manageAll: false, plan: false, operate: true }));
    it('manages an area, not the catalogs', () => {
        expect(rightsOf({ ...a, manager: { all: false, areas: [2] } }, false)).toEqual({ manage: true, manageAll: false, plan: true, operate: true });
    });
    it('only reads', () => expect(rightsOf({ ...a, read_only: { all: true, areas: [] } }, false).operate).toBe(false));
    it('is an administrator', () => expect(rightsOf(undefined, true)).toEqual({ manage: true, manageAll: true, plan: true, operate: true }));
});

describe('an order called off', () => {
    it('can only be reopened', () => expect(allowedActions('cancelled')).toEqual(['reopen']));
    it('cannot be a finished one', () => {
        expect(cancellable('running')).toBe(true);
        expect(cancellable('completed')).toBe(false);
        expect(cancellable('closed')).toBe(false);
    });
});

it('keeps why the pieces were scrapped with their count', () => {
    expect(quantityEntry(0, 2, '', { defect_id: 4 })).toMatchObject({ good: 0, scrap: 2, defect_id: 4 });
});
