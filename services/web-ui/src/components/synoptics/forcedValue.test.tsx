import { beforeAll, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import i18n from '@/i18n';
import type { SynopticWidget } from '@/api/synoptics';
import { ReadingList } from './ReadingList';
import { SynopticWidgetView, type LiveValue } from './SynopticWidget';

const w = (type: SynopticWidget['type'], extra: Partial<SynopticWidget> = {}): SynopticWidget =>
    ({ id: type, type, x: 0, y: 0, w: 100, h: 100, tagId: 1, label: '', config: {}, ...extra });
const FORCED = { value: 2, quality: 0, reason: 'manual' };
const mark = () => screen.queryByRole('img', { name: 'Forced by hand' });

beforeAll(async () => { await i18n.changeLanguage('en'); });

describe('a value forced by hand', () => {
    it.each(['value', 'setpoint', 'button', 'tank', 'pump'] as const)('is marked on a %s', (type) => {
        const { rerender } = render(<SynopticWidgetView widget={w(type)} live={FORCED} />);
        expect(mark()).not.toBeNull();
        expect(screen.getByTitle('A person set this value, it does not come from the device.')).toBeTruthy();
        rerender(<SynopticWidgetView widget={w(type)} live={{ value: 2, quality: 0 }} />);
        expect(mark()).toBeNull();
    });

    it('is marked where it is not the main tag of the widget', () => {
        const label = render(<SynopticWidgetView widget={w('label', { tagId: null, label: '{{value}}', config: { tagBinding: 7 } })} preview={false} liveSecondary={FORCED} />);
        expect(mark()).not.toBeNull();
        label.unmount();
        render(<SynopticWidgetView widget={w('html', { tagId: null, config: { bindings: [{ prop: 'p', tagId: 7 }] } })} preview={false} liveMap={new Map([[7, FORCED]])} />);
        expect(mark()).not.toBeNull();
    });

    it('keeps its mark beside the one of a value that is no longer live', () => {
        render(<SynopticWidgetView widget={w('tank')} live={{ ...FORCED, quality: 1 }} />);
        expect(mark()).not.toBeNull();
        expect(screen.getByText('?')).toBeTruthy();
    });

    it('keeps its mark off the value, but on the page', () => {
        const at = (x: number, y: number) => {
            const { unmount } = render(<SynopticWidgetView widget={w('label', { x, y, tagId: null, label: '{{value}}', config: { tagBinding: 7 } })} preview={false} liveSecondary={FORCED} />);
            const { left, top } = mark()!.parentElement!.parentElement!.style;
            unmount();
            return [left, top];
        };
        expect(at(200, 200)).toEqual(['-12px', '-10px']);
        expect(at(0, 4)).toEqual(['0px', '-4px']);
    });

    it('does not start again what a person is typing', () => {
        const { rerender } = render(<SynopticWidgetView widget={w('setpoint')} live={{ value: 2, quality: 0 }} />);
        const input = screen.getByRole('textbox');
        rerender(<SynopticWidgetView widget={w('setpoint')} live={FORCED} />);
        expect(screen.getByRole('textbox')).toBe(input);
    });

    it('is said in the list of a phone', () => {
        render(<ReadingList widgets={[w('value', { label: 'Pressure' })]} tags={[]} valueOf={() => FORCED} />);
        expect(screen.getByText('Forced by hand')).toBeTruthy();
    });
});

describe('a setpoint', () => {
    it('reads the number as the language writes it, and never sends one that can be two', async () => {
        await i18n.changeLanguage('it');
        const onWrite = vi.fn().mockResolvedValue(true);
        const sp = (live: LiveValue) => <SynopticWidgetView widget={w('setpoint', { config: { spMin: 0, spMax: 2000, spStep: 0.5 } })} live={live} onWrite={onWrite} />;
        const { rerender } = render(sp({ value: 2, quality: 0 }));
        const input = screen.getByRole<HTMLInputElement>('textbox');
        const send = (text: string) => { fireEvent.change(input, { target: { value: text } }); fireEvent.keyDown(input, { key: 'Enter' }); };
        send('1.500');
        expect(await screen.findByText(/senza separare le migliaia/)).toBeTruthy();
        expect(onWrite).not.toHaveBeenCalled();
        send('1500,5');
        await waitFor(() => expect(onWrite).toHaveBeenCalledWith(1500.5));
        await waitFor(() => expect(input.value).toBe(''));
        fireEvent.keyDown(input, { key: 'ArrowUp' });
        expect(input.value).toBe('2,5');

        expect(screen.queryByLabelText(i18n.t('synopticWidget.quality_uncertain'))).toBeNull();
        rerender(sp({ value: 2, quality: 1 }));
        expect(screen.getByRole('textbox')).toBe(input);
        expect(screen.getByLabelText(i18n.t('synopticWidget.quality_uncertain'))).toBeTruthy();
        await i18n.changeLanguage('en');
    });

    it('says a doubt on a label too', () => {
        const label = (quality: number) => <SynopticWidgetView widget={w('label', { tagId: null, label: '{{value}} bar', config: { tagBinding: 7 } })} preview={false} liveSecondary={{ value: 2, quality }} />;
        const { rerender } = render(label(0));
        const doubt = () => screen.queryByLabelText(i18n.t('synopticWidget.quality_uncertain'));
        expect(doubt()).toBeNull();
        rerender(label(1));
        expect(doubt()).not.toBeNull();
    });
});
