import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { i3xApi } from '@/api/i3x';
import i18n from '@/i18n';
import { confirmAction } from '@/lib/confirm';
import { valueToWrite } from './format';
import { ObjectPane } from './ObjectPane';

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
vi.mock('@/lib/confirm', () => ({ confirmAction: vi.fn() }));

describe('the value to write', () => {
    it('is read as the user writes numbers, and never made up', () => {
        expect(valueToWrite('21,5', 'Float', 'it')).toBe(21.5);
        expect(valueToWrite('21.5', 'Float', 'en')).toBe(21.5);
        expect(valueToWrite('0', 'Int32', 'it')).toBe(0);
        expect(valueToWrite(' ', 'Float', 'it')).toBeUndefined();
        expect(valueToWrite('abc', 'Int32', 'it')).toBeUndefined();
        expect(valueToWrite('TRUE', 'Boolean', 'it')).toBe(true);
        expect(valueToWrite('0', 'Boolean', 'it')).toBe(false);
        expect(valueToWrite('', 'Boolean', 'it')).toBeUndefined();
        expect(valueToWrite('', 'String', 'it')).toBe('');
    });
});

describe('the values of an object', () => {
    beforeEach(async () => {
        await i18n.changeLanguage('it');
        vi.mocked(confirmAction).mockReset().mockResolvedValue(true);
        vi.spyOn(i3xApi, 'writePropertyValue').mockReset().mockResolvedValue();
        vi.spyOn(i3xApi, 'listEquipmentProperties').mockResolvedValue({
            items: [{ id: 'tag-7', name: 'Setpoint', dataType: 'Float', current: { value: 1.234, quality: 192, timestamp: new Date().toISOString() } }],
        } as never);
    });

    it('writes what was typed after a confirmation, and nothing for an empty field', async () => {
        render(
            <QueryClientProvider client={new QueryClient()}>
                <ObjectPane node={{ id: 'gw-1', name: 'Forno', type: 'Equipment', children: [] } as never} writeAllowed onSelect={() => {}} />
            </QueryClientProvider>,
        );
        fireEvent.pointerDown(await screen.findByRole('button', { name: /Setpoint/ }), { button: 0, ctrlKey: false });
        fireEvent.click(await screen.findByRole('menuitem', { name: 'Scrivi un valore' }));
        const field = await screen.findByDisplayValue('1,234');

        fireEvent.change(field, { target: { value: '' } });
        fireEvent.click(screen.getByRole('button', { name: 'Scrivi' }));
        expect(confirmAction).not.toHaveBeenCalled();

        fireEvent.change(field, { target: { value: '2,5' } });
        fireEvent.click(screen.getByRole('button', { name: 'Scrivi' }));
        await waitFor(() => expect(i3xApi.writePropertyValue).toHaveBeenCalledWith('tag-7', 2.5));
        expect(vi.mocked(confirmAction).mock.calls[0][0].title).toContain('2,5');
    });
});
