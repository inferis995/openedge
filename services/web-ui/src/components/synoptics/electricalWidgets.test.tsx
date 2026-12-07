import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import '@/i18n';
import { SynopticWidgetView } from './SynopticWidget';
import { ELECTRICAL_COLORS, electricalState } from '@/lib/electricalState';
import type { SynopticWidget } from '@/api/synoptics';

const w = (type: SynopticWidget['type'], config: SynopticWidget['config'] = {}): SynopticWidget =>
    ({ id: type, type, x: 0, y: 0, w: 60, h: 100, tagId: 1, label: 'Q1', config });

describe('single-line symbols', () => {
    it('reads the state of a tag', () => {
        expect(electricalState(true, 0)).toBe('energized');
        expect(electricalState(0, 0)).toBe('deenergized');
        expect(electricalState(1, 2)).toBe('unknown');
        expect(electricalState(undefined, undefined)).toBe('unknown');
        expect(electricalState(2, 0, { doublePoint: true })).toBe('energized');
        expect(electricalState(1, 0, { doublePoint: true })).toBe('deenergized');
        expect(electricalState(3, 0, { doublePoint: true })).toBe('unknown');
        expect(electricalState(12_000, 0, { threshold: 1000 })).toBe('energized');
        expect(electricalState(400, 0, { threshold: 1000 })).toBe('deenergized');
    });

    it.each(['breaker', 'disconnector', 'transformer', 'busbar', 'line', 'meter'] as const)('%s draws in each state', (type) => {
        const on = render(<SynopticWidgetView widget={w(type)} live={{ value: true, quality: 0 }} />);
        expect(on.container.querySelector('svg')?.getAttribute('data-state')).toBe('energized');
        expect(on.container.innerHTML).toContain(ELECTRICAL_COLORS.energized);
        on.unmount();
        const off = render(<SynopticWidgetView widget={w(type)} live={{ value: false, quality: 0 }} />);
        expect(off.container.querySelector('svg')?.getAttribute('data-state')).toBe('deenergized');
        off.unmount();
        const bad = render(<SynopticWidgetView widget={w(type)} live={{ value: true, quality: 2 }} />);
        expect(bad.container.querySelector('svg')?.getAttribute('data-state')).toBe('unknown');
        bad.unmount();
        const p = render(<SynopticWidgetView preview widget={w(type)} />);
        expect(p.container.querySelector('svg')).not.toBeNull();
    });

    it('an open breaker of a double point is drawn open', () => {
        const { container } = render(<SynopticWidgetView widget={w('breaker', { doublePoint: true })} live={{ value: 1, quality: 0 }} />);
        expect(container.querySelector('svg')?.getAttribute('data-state')).toBe('deenergized');
        expect(container.innerHTML).toContain(ELECTRICAL_COLORS.deenergized);
    });
});
