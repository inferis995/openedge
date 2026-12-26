import { beforeAll, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import type { CustomFieldDef } from '@/api/customFields';
import { CustomFieldsForm } from './CustomFieldsForm';
import { CustomFieldValue } from './CustomFieldValue';

const def = (p: Partial<CustomFieldDef>): CustomFieldDef => ({
    id: 1, entity: 'production_order', key: 'f', label: 'F', type: 'text', required: false, visible_roles: [], editable_roles: [],
    locked_states: [], position: 1, version: 1, created_at: '', updated_at: '', ...p,
});

const wrap = (ui: React.ReactNode) => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false, enabled: false } } })}>
        <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
);

const defs = [
    def({ key: 'commessa', label: 'Commessa', required: true, help: 'Il numero di commessa', position: 1 }),
    def({ key: 'peso', label: 'Peso', type: 'number', unit: 'kg', position: 2, section: 'Tecnico' }),
    def({ key: 'colore', label: 'Colore', type: 'choice', position: 3, options: [{ value: 'rosso', label: 'Rosso', color: '#dc2626' }, { value: 'blu', label: 'Blu' }] }), // design-ok: a colour saved with the data
    def({ key: 'finiture', label: 'Finiture', type: 'multi_choice', position: 4, options: [{ value: 'lucida', label: 'Lucida' }, { value: 'satinata', label: 'Satinata' }] }),
    def({ key: 'urgente', label: 'Urgente', type: 'boolean', position: 5 }),
    def({ key: 'stampo', label: 'Stampo', position: 6, locked_states: ['running'] }),
    def({ key: 'nota_op', label: 'Nota operatore', position: 7, editable_roles: ['admin', 'user'] }),
];

beforeAll(async () => {
    await i18n.changeLanguage('it');
});

describe('the custom fields renderer', () => {
    it('renders every field with its label, required mark, unit, help, section and error', () => {
        wrap(<CustomFieldsForm defs={defs} values={{}} onChange={() => {}} role="admin" lang="it" errors={{ commessa: { code: 'required' } }} />);
        expect(screen.getByLabelText(/Commessa/)).toBeTruthy();
        expect(screen.getByText('kg')).toBeTruthy();
        expect(screen.getByText('Tecnico')).toBeTruthy();
        expect(screen.getByText('Obbligatorio.')).toBeTruthy();
        expect(screen.getByRole('option', { name: 'Rosso' })).toBeTruthy();
        expect(screen.getByRole('button', { name: /Lucida/ })).toBeTruthy();
    });

    it('answers each change in the stored form', () => {
        const onChange = vi.fn();
        wrap(<CustomFieldsForm defs={defs} values={{ finiture: ['lucida'] }} onChange={onChange} role="admin" lang="it" />);
        fireEvent.change(screen.getByLabelText(/Peso/), { target: { value: '1.234,5' } });
        expect(onChange).toHaveBeenCalledWith('peso', 1234.5);
        fireEvent.change(screen.getByLabelText(/Colore/), { target: { value: 'blu' } });
        expect(onChange).toHaveBeenCalledWith('colore', 'blu');
        fireEvent.click(screen.getByRole('button', { name: /Satinata/ }));
        expect(onChange).toHaveBeenCalledWith('finiture', ['lucida', 'satinata']);
        fireEvent.click(screen.getByRole('button', { name: /Lucida/ }));
        expect(onChange).toHaveBeenCalledWith('finiture', null);
    });

    it('shows a field the user may not change, or locked in the state, read-only', () => {
        wrap(<CustomFieldsForm defs={defs} values={{ commessa: 'C-1', stampo: 'ST-7' }} onChange={() => {}} role="user" lang="it" state="running" />);
        // An operator fills the operators' field only.
        expect(screen.getByLabelText(/Nota operatore/)).toHaveProperty('disabled', false);
        expect(screen.queryByRole('textbox', { name: /Commessa/ })).toBeNull();
        expect(screen.getByText('C-1')).toBeTruthy();
        expect(screen.getByText(/Bloccato: il record è in corso/)).toBeTruthy();
    });

    it('reads values with their colours, marks and links', () => {
        const { container } = wrap(<>
            <CustomFieldValue def={defs[2]} value="rosso" lang="it" />
            <CustomFieldValue def={def({ type: 'url' })} value="https://example.com/disegno.pdf" lang="it" />
            <CustomFieldValue def={defs[0]} value={null} lang="it" />
        </>);
        // The saved colour is a name: the swatch beside the label draws the theme's own hue.
        expect((screen.getByText('Rosso').previousElementSibling as HTMLElement).getAttribute('style')).toContain('--signal-critical');
        expect(container.querySelector('a[href="https://example.com/disegno.pdf"]')).not.toBeNull();
        expect(screen.getByText('–')).toBeTruthy();
    });
});
