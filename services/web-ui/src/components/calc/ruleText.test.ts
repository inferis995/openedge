import { describe, expect, it } from 'vitest';
import '@/i18n';
import type { RuleAction } from '@/api/calc';
import { actionText, outcomeText, ruleTone } from './ruleText';
import { formatPeriod } from './format';

const name = (id: number) => (id === 14 ? 'Cella 1' : `t${id}`);

describe('rule texts', () => {
    it('names the tag of an action, not its number', () => {
        expect(actionText({ type: 'alarm', tag_id: 14, severity: 'critical' }, name)).toContain('Cella 1');
        expect(actionText({ type: 'write', tag_id: 14, value: false, when: 'cleared' }, name)).toMatch(/false.*Cella 1, /);
    });
    it('never shows an enum of another module', () => {
        expect(actionText({ type: 'fdd' } as unknown as RuleAction, name)).not.toContain('fdd');
    });
    it('reads what the server logged', () => {
        expect(outcomeText({ type: 'alarm', ok: true, detail: 'alarm 111 opened' }, name)).toMatch(/111/);
        expect(outcomeText({ type: 'write', ok: true, detail: 'wrote 1 to tag 14' }, name)).toContain('Cella 1');
        expect(outcomeText({ type: 'write', ok: false, detail: 'gateway offline' }, name)).toContain('gateway offline');
    });
    it('takes the colour of the most serious thing the rule raises', () => {
        expect(ruleTone({ severity: 'warning', actions: [{ type: 'alarm', severity: 'critical' }] })).toBe('critical');
        expect(ruleTone({ severity: 'info', actions: [] })).toBe('info');
    });
    it('writes a length of time in its largest parts', () => {
        expect(formatPeriod(90_000)).toMatch(/^1 min\D* 30/);
        expect(formatPeriod(500)).toMatch(/0[.,]5/);
        expect(formatPeriod(90_061_000, 2).split(' ')).toHaveLength(4);
    });
});
