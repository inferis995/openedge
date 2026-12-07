import { describe, expect, it } from 'vitest';
import { buildCalcExpression, buildThresholdRule } from './exprBuilder';

describe('calculated-tag builder', () => {
    it('writes sum, average and difference', () => {
        expect(buildCalcExpression('sum', { refs: ['a', 'b', 'c'], window: '' })?.expression).toBe('a + b + c');
        expect(buildCalcExpression('average', { refs: ['a', 'b'], window: '' })?.expression).toBe('(a + b) / 2');
        expect(buildCalcExpression('difference', { refs: ['in', 'out'], window: '' })?.expression).toBe('in - out');
    });

    it('waits for the tags it needs', () => {
        expect(buildCalcExpression('sum', { refs: ['a', ''], window: '' })).toBeNull();
        expect(buildCalcExpression('energy', { refs: [''], window: '15m' })).toBeNull();
    });

    it('integrates a power into energy, periodic on its window, in kWh', () => {
        expect(buildCalcExpression('energy', { refs: ['potenza'], window: '15m' })).toEqual({
            expression: 'integral(potenza, "15m")', trigger: 'periodic', period: '15m', unit: 'kWh',
        });
        expect(buildCalcExpression('energy', { refs: ['potenza'], window: 'un quarto' })).toBeNull();
    });

    it('measures a counter over its window, with the rollover when given', () => {
        expect(buildCalcExpression('counter', { refs: ['pezzi'], window: '1h' })?.expression).toBe('counter_delta(pezzi, "1h")');
        expect(buildCalcExpression('counter', { refs: ['pezzi'], window: '1h', counterMax: '65535' })?.expression)
            .toBe('counter_delta(pezzi, "1h", 65535)');
        expect(buildCalcExpression('counter', { refs: ['pezzi'], window: '1h', counterMax: 'tanto' })).toBeNull();
    });
});

describe('threshold rule builder', () => {
    it('writes the condition and the delay', () => {
        expect(buildThresholdRule({ ref: 'temperatura', op: '>', threshold: '80', duration: '5m' }))
            .toEqual({ condition: 'temperatura > 80', clearCondition: '', forText: '5m' });
    });

    it('turns a dead band into the clearing condition, on the right side', () => {
        expect(buildThresholdRule({ ref: 't', op: '>=', threshold: '8,5', duration: '30s', hysteresis: '0.5' })?.clearCondition).toBe('t < 8');
        expect(buildThresholdRule({ ref: 'p', op: '<', threshold: '4', duration: '0', hysteresis: '1' })?.clearCondition).toBe('p > 5');
    });

    it('refuses what the rule engine would refuse', () => {
        expect(buildThresholdRule({ ref: '', op: '>', threshold: '1', duration: '5m' })).toBeNull();
        expect(buildThresholdRule({ ref: 't', op: '>', threshold: 'alto', duration: '5m' })).toBeNull();
        expect(buildThresholdRule({ ref: 't', op: '>', threshold: '1', duration: 'cinque minuti' })).toBeNull();
        expect(buildThresholdRule({ ref: 't', op: '>', threshold: '1', duration: '5m', hysteresis: '-2' })).toBeNull();
    });
});
