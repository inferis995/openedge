import { describe, expect, it } from 'vitest';
import { render } from '@testing-library/react';
import i18n from '@/i18n';
import { SynopticWidgetView } from './SynopticWidget';
import { SYSTEM_COLORS } from '@/lib/systemState';
import type { SynopticWidget } from '@/api/synoptics';

const w = (type: SynopticWidget['type'], config: SynopticWidget['config'] = {}): SynopticWidget =>
    ({ id: type, type, x: 0, y: 0, w: 160, h: 80, tagId: 1, label: 'L1', config });
const stateOf = (c: HTMLElement) => c.querySelector('[data-state]')?.getAttribute('data-state');

describe('lighting and conveyor symbols', () => {
    it.each(['lighting', 'conveyor'] as const)('%s draws in each state', (type) => {
        const widget = w(type, { warnValues: [2], faultValues: [3] });
        const draw = (value: unknown, quality = 0) => {
            const r = render(<SynopticWidgetView widget={widget} live={{ value, quality }} />);
            const out = { state: stateOf(r.container), html: r.container.innerHTML, svgs: r.container.querySelectorAll('svg').length };
            r.unmount();
            return out;
        };
        // A mark, a second drawing, only when something is wrong.
        expect(draw(1)).toMatchObject({ state: 'ok', svgs: 1 });
        const warning = draw(2);
        expect(warning).toMatchObject({ state: 'warning', svgs: 2 });
        expect(warning.html).toContain(SYSTEM_COLORS.warning);
        const fault = draw(3);
        expect(fault).toMatchObject({ state: 'fault', svgs: 2 });
        expect(fault.html).toContain(SYSTEM_COLORS.fault);
        expect(draw(1, 2)).toMatchObject({ state: 'unknown', svgs: 2 });
        const p = render(<SynopticWidgetView preview widget={widget} />);
        expect(stateOf(p.container)).toBe('ok');
    });

    it('a lighting circuit has its usual fault value, a conveyor has none: its tag may be a speed', () => {
        const light = render(<SynopticWidgetView widget={w('lighting')} live={{ value: 3, quality: 0 }} />);
        expect(stateOf(light.container)).toBe('fault');
        const belt = render(<SynopticWidgetView widget={w('conveyor', { showStatus: true })} live={{ value: 3, quality: 0 }} />);
        expect(stateOf(belt.container)).toBe('ok');
        expect(belt.container.textContent).toContain(i18n.t('synopticWidget.running'));
    });

    it('moves and lights up only when on', () => {
        const belt = (value: number) => render(<SynopticWidgetView widget={w('conveyor')} live={{ value, quality: 0 }} />).container.innerHTML;
        expect(belt(1)).toContain('animation');
        expect(belt(0)).not.toContain('animation:');
        const lamps = (value: number) => render(<SynopticWidgetView widget={w('lighting')} live={{ value, quality: 0 }} />).container.innerHTML;
        expect(lamps(1)).toContain('opacity="0.3"');
        expect(lamps(0)).not.toContain('opacity="0.3"');
    });

    it('says a circuit is on or off, not running', () => {
        const text = (value: number) => render(<SynopticWidgetView widget={w('lighting', { showStatus: true })} live={{ value, quality: 0 }} />).container.textContent;
        expect(text(1)).toContain(i18n.t('synopticWidget.on'));
        expect(text(0)).toContain(i18n.t('synopticWidget.off'));
    });

    it('shows the state\'s name', () => {
        const { container } = render(<SynopticWidgetView widget={w('lighting')} live={{ value: 2, quality: 0 }}
            valueLabels={new Map([[1, { '1': 'Acceso', '2': 'Lampade guaste' }]])} />);
        expect(container.textContent).toContain('Lampade guaste');
    });
});
