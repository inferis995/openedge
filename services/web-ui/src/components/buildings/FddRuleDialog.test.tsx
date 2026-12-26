import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import '@/i18n';
import i18n from '@/i18n';
import type { FddRule, FddRuleInstance } from '@/api/buildings';
import FddRuleDialog from './FddRuleDialog';
import { effectiveParams, paramOverrides, persistenceParts } from '@/lib/fddParams';

const def: FddRule = {
    key: 'ahu_filter_dp_high', templates: ['ahu'], name_it: 'Filtro intasato', name_en: 'Filter clogged',
    description_it: 'La pressione differenziale del filtro supera la soglia.', description_en: '', action_it: 'Sostituire il filtro.', action_en: '',
    severity: 'warning', for_s: 900, roles: ['filter_dp'], waste: { nominal: 0.05, fan: 0.1 },
    params: [{ key: 'dp_max', default: 250, unit: 'Pa', it: 'Pressione differenziale massima', en: 'Maximum differential pressure' }],
};
const rule: FddRuleInstance = {
    id: 7, equipment_id: 1, rule_key: 'ahu_filter_dp_high', name_it: 'Filtro intasato', name_en: 'Filter clogged',
    enabled: true, severity: 'warning', for_s: 900, params: {}, status: 'ok',
};

describe('FDD parameters', () => {
    it('stores only what differs from the default', () => {
        expect(effectiveParams(def.params, {})).toEqual({ dp_max: 250 });
        expect(effectiveParams(def.params, { dp_max: 300 })).toEqual({ dp_max: 300 });
        expect(paramOverrides(def.params, { dp_max: '250' })).toEqual({});
        expect(paramOverrides(def.params, { dp_max: '300,5' })).toEqual({ dp_max: 300.5 });
        expect(paramOverrides(def.params, { dp_max: '' })).toEqual({});
        expect(persistenceParts(900)).toEqual({ value: 15, unit: 'min' });
        expect(persistenceParts(45)).toEqual({ value: 45, unit: 's' });
    });

    it('edits a threshold and the persistence in minutes', async () => {
        await i18n.changeLanguage('it');
        const onSave = vi.fn();
        render(<FddRuleDialog rule={rule} def={def} canEdit onSave={onSave} onClose={() => {}} />);
        expect(screen.getByText(/predefinito 250 Pa/)).toBeTruthy();
        fireEvent.change(screen.getByLabelText('Pressione differenziale massima'), { target: { value: '320' } });
        fireEvent.change(screen.getByLabelText('Persistenza', { exact: false }), { target: { value: '20' } });
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        expect(onSave).toHaveBeenCalledWith({ enabled: true, severity: 'warning', for_s: 1200, params: { dp_max: 320 } });
    });

    it('does not save a threshold it cannot read', async () => {
        await i18n.changeLanguage('it');
        render(<FddRuleDialog rule={{ ...rule, params: { dp_max: 1.234 } }} def={def} canEdit onSave={() => {}} onClose={() => {}} />);
        const field = screen.getByLabelText('Pressione differenziale massima') as HTMLInputElement;
        expect(field.value).toBe('1,234');
        fireEvent.change(field, { target: { value: '1.500' } });
        expect(screen.getByRole('alert').textContent).toMatch(/senza separare le migliaia/);
        expect((screen.getByRole('button', { name: 'Salva' }) as HTMLButtonElement).disabled).toBe(true);
    });

    it('shows and keeps the unit\'s own threshold when the library of the rules comes after it opened', async () => {
        await i18n.changeLanguage('it');
        const onSave = vi.fn();
        const props = { rule: { ...rule, params: { dp_max: 300 } }, canEdit: true, onSave, onClose: () => {} };
        const { rerender } = render(<FddRuleDialog {...props} />);
        rerender(<FddRuleDialog {...props} def={def} />);
        expect((screen.getByLabelText('Pressione differenziale massima') as HTMLInputElement).value).toBe('300');
        fireEvent.click(screen.getByRole('button', { name: 'Salva' }));
        expect(onSave).toHaveBeenCalledWith(expect.objectContaining({ params: { dp_max: 300 } }));
    });
});
