import type { ComponentProps } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import i18n from '@/i18n';
import { tagsApi } from '@/api/tags';
import type { LiveValue } from '@/hooks/useRealtime';
import type { Tag } from '@/types';
import { NEW_TAG } from '../tagFields';
import { TagForceDialog } from './TagForceDialog';
import { TagWriteDialog } from './TagWriteDialog';
import { parseValue } from './tagValue';

const tag = (more: Partial<Tag>): Tag => ({
    ...NEW_TAG, id: 7, gateway_id: 2, code: '40001', alias: 'Velocità', data_type: 'INT', created_at: '2026-01-01T00:00:00Z', rev: 1,
    forced_value: null, forced_until: null, forced_by: '', forced_reason: '', forced_at: null, ...more,
});
const good = (value: unknown): LiveValue => ({ value, quality: 0, timestamp: 1 });
const write = (t: Partial<Tag>, live?: LiveValue) => render(<TagWriteDialog tag={tag(t)} driver="S7" live={live} onClose={() => {}} />);
const field = () => document.getElementById('tag-write-value') as HTMLInputElement;
const type = (el: Element, value: string) => fireEvent.change(el, { target: { value } });
const send = () => fireEvent.click(screen.getByRole('button', { name: 'Scrivi sul dispositivo' }));

let sent: MockInstance<typeof tagsApi.writeTag>;
beforeEach(async () => {
    await i18n.changeLanguage('it');
    sent = vi.spyOn(tagsApi, 'writeTag').mockResolvedValue({ confirmed: true });
});
afterEach(() => vi.restoreAllMocks());

describe('a figure', () => {
    it('is shown as it can be typed, and refused with a thousands separator', async () => {
        write({ write_min: 0, write_max: 15000, eu_unit: 'rpm' }, good(12000));
        expect(screen.getByText('12000')).toBeTruthy();
        expect(screen.getByText('Da 0 rpm a 15000 rpm')).toBeTruthy();
        type(field(), '10.000');
        send();
        expect(screen.getByRole('alert').textContent).toBe('Scrivi un numero, con la virgola per i decimali e senza separare le migliaia.');
        expect(sent).not.toHaveBeenCalled();
        type(field(), '10000');
        send();
        await waitFor(() => expect(sent).toHaveBeenCalledWith(7, 10000));
    });

    it('with three decimals is taken back as proposed', async () => {
        write({ data_type: 'REAL', eu_decimals: 3 }, good(1.234));
        expect(field().value).toBe('1,234');
        send();
        await waitFor(() => expect(sent).toHaveBeenCalledWith(7, 1.234));
    });
});

it('sends the digits of a figure too long for the browser as they are, with the dot the server reads', () => {
    expect(parseValue(tag({ data_type: 'LINT' }), '9007199254740993')).toEqual({ value: '9007199254740993' });
    expect(parseValue(tag({ data_type: 'LREAL' }), '1,5e20')).toEqual({ value: '1.5e20' });
});

describe('a switch', () => {
    const pressed = () => screen.queryAllByRole('radio', { checked: true }).map((r) => r.textContent);

    it('proposes the opposite of a known state', () => {
        write({ data_type: 'BOOL' }, good(true));
        expect(pressed()).toEqual(['Off']);
    });

    it.each<[string, LiveValue | undefined]>([['never read', undefined], ['not good', { value: true, quality: 2, reason: 'comm_failure', timestamp: 1 }]])(
        'proposes nothing for a state %s, and does not write without a choice', (_, live) => {
            write({ data_type: 'BOOL' }, live);
            expect(pressed()).toEqual([]);
            send();
            expect(screen.getByRole('alert').textContent).toBe('Manca un valore.');
            expect(sent).not.toHaveBeenCalled();
        });

    it('says that the value on show is not the present one', () => {
        write({ data_type: 'REAL' }, { value: 6.2, quality: 2, reason: 'comm_failure', timestamp: 1 });
        expect(screen.getByText('Non risponde')).toBeTruthy();
        expect(screen.getByText('6,2').className).toContain('text-muted-foreground');
    });

    it('is not forced either until one of the two is chosen', () => {
        const force = vi.spyOn(tagsApi, 'force');
        const props: ComponentProps<typeof TagForceDialog> = { tag: tag({ data_type: 'BOOL' }), onClose: () => {}, onChanged: () => {} };
        const { unmount } = render(<TagForceDialog {...props} live={good(true)} />);
        expect(pressed()).toEqual(['On']);
        unmount();
        render(<TagForceDialog {...props} live={{ value: true, quality: 2, reason: 'comm_failure', timestamp: 1 }} />);
        expect(pressed()).toEqual([]);
        type(document.getElementById('tag-force-reason')!, 'Prova');
        fireEvent.click(screen.getByRole('button', { name: 'Forza il valore' }));
        expect(force).not.toHaveBeenCalled();
    });
});

describe('a tag with named states', () => {
    const states = { value_labels: { '-1': 'Guasto', '0': 'Fermo' } };
    const other = () => screen.getByRole('textbox', { name: 'Nuovo valore' });

    it('starts from the present one, and takes any other figure', async () => {
        write(states, good(0));
        expect(field().value).toBe('0');
        expect(screen.queryByRole('textbox')).toBeNull();
        type(field(), 'other');
        send();
        expect(screen.getByRole('alert').textContent).toBe('Manca un valore.');
        type(other(), '7');
        send();
        await waitFor(() => expect(sent).toHaveBeenCalledWith(7, 7));
    });

    it('shows the figure when the present one has no name', () => {
        write({ ...states, data_type: 'REAL' }, good(23.5));
        expect((other() as HTMLInputElement).value).toBe('23,5');
        type(field(), '-1');
        expect(screen.queryByRole('textbox')).toBeNull();
    });

    it('does not write before a state is chosen when none is known', () => {
        write(states);
        expect(field().value).toBe('');
        send();
        expect(sent).not.toHaveBeenCalled();
    });
});
