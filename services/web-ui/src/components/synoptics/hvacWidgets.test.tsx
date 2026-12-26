import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import '@/i18n';
import { SynopticWidgetView } from './SynopticWidget';
import { PLANT } from './plantColors';
import type { SynopticWidget } from '@/api/synoptics';

const w = (type: SynopticWidget['type'], extra: Partial<SynopticWidget> = {}): SynopticWidget =>
    ({ id: type, type, x: 0, y: 0, w: 100, h: 100, tagId: 1, label: '', config: {}, ...extra });

describe('building services widgets', () => {
    it.each(['damper', 'filter', 'coil', 'recovery', 'humidifier', 'chiller', 'boiler', 'duct'] as const)(
        '%s draws, live and in preview', (type) => {
            const { container, unmount } = render(<SynopticWidgetView widget={w(type)} live={{ value: true, quality: 0 }} />);
            expect(container.querySelector('svg')).not.toBeNull();
            unmount();
            const p = render(<SynopticWidgetView preview widget={w(type)} />);
            expect(p.container.querySelector('svg')).not.toBeNull();
        });

    it('a damper takes its position from a numeric tag', () => {
        const { container } = render(<SynopticWidgetView widget={w('damper', { config: { showPosition: true } })} live={{ value: 40, quality: 0 }} />);
        expect(container.textContent).toContain('40%');
        // 40% open: blades at 54° (90 closed, 0 open).
        expect(container.querySelector('g[transform^="rotate(54"]')).not.toBeNull();
    });

    it('a clogged filter turns red', () => {
        const { container } = render(<SynopticWidgetView widget={w('filter')} live={{ value: true, quality: 0 }} />);
        expect(container.innerHTML).toContain(PLANT.alarm);
    });
});

describe('state texts and release', () => {
    it('a value widget shows the state name', () => {
        render(<SynopticWidgetView widget={w('value')} live={{ value: 2, quality: 0 }}
            valueLabels={new Map([[1, { '1': 'Off', '2': 'Comfort' }]])} />);
        expect(screen.getByText('Comfort')).toBeTruthy();
    });

    it('a BACnet setpoint offers Release', async () => {
        const onRelease = vi.fn().mockResolvedValue(undefined);
        render(<SynopticWidgetView widget={w('setpoint')} live={{ value: 21, quality: 0 }} onWrite={vi.fn()} onRelease={onRelease} />);
        const btn = screen.getByRole('button', { name: /rilascia|release/i });
        fireEvent.click(btn);
        await waitFor(() => expect(onRelease).toHaveBeenCalledTimes(1));
    });

    it('other setpoints do not', () => {
        render(<SynopticWidgetView widget={w('setpoint')} live={{ value: 21, quality: 0 }} onWrite={vi.fn()} />);
        expect(screen.queryByRole('button', { name: /rilascia|release/i })).toBeNull();
    });

    it('a setpoint shows a tick only for what the device confirmed', async () => {
        const send = () => screen.getByRole('button', { name: /al plc|to the plc/i });
        const type = () => fireEvent.change(screen.getByRole('textbox'), { target: { value: '22' } });
        const onWrite = vi.fn().mockResolvedValue(false);
        const onRelease = vi.fn().mockResolvedValue(false);
        render(<SynopticWidgetView widget={w('setpoint')} live={{ value: 21, quality: 0 }} onWrite={onWrite} onRelease={onRelease} />);
        const idle = send().innerHTML;
        fireEvent.click(screen.getByRole('button', { name: /rilascia|release/i }));
        await waitFor(() => expect(send().innerHTML).toBe(idle));
        type();
        fireEvent.click(send());
        await waitFor(() => expect(screen.getByRole<HTMLInputElement>('textbox').value).toBe(''));
        expect(send().innerHTML).toBe(idle);

        onRelease.mockResolvedValue(true);
        fireEvent.click(screen.getByRole('button', { name: /rilascia|release/i }));
        await waitFor(() => expect(onRelease).toHaveBeenCalledTimes(2));
        await waitFor(() => expect(screen.getByRole<HTMLInputElement>('textbox').disabled).toBe(false));
        expect(send().innerHTML).not.toBe(idle);
    });

    it('and so does a button', async () => {
        const onWrite = vi.fn().mockResolvedValue(false);
        render(<SynopticWidgetView widget={w('button')} live={{ value: 0, quality: 0 }} onWrite={onWrite} />);
        const press = () => act(async () => { fireEvent.click(screen.getByRole('button')); });
        await press();
        expect(onWrite).toHaveBeenCalledTimes(1);
        expect(screen.queryByLabelText(/^(comando inviato|command sent)$/i)).toBeNull();
        onWrite.mockResolvedValue(true);
        await press();
        expect(screen.getByLabelText(/^(comando inviato|command sent)$/i)).toBeTruthy();
    });
});
