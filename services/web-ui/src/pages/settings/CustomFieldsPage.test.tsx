import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import i18n from '@/i18n';
import { customFieldsApi, type CustomFieldDef, type EntitiesResponse } from '@/api/customFields';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import CustomFieldsPage from './CustomFieldsPage';

const entities: EntitiesResponse = {
    entities: [
        { key: 'production_order', name: { it: 'Ordini di produzione', en: 'Production orders' }, description: { it: 'Dettaglio e nuovo ordine', en: 'Order detail' },
            module: 'production_orders', states: [{ key: 'running', name: { it: 'In corso', en: 'Running' } }, { key: 'completed', name: { it: 'Completato', en: 'Completed' } }],
            linkable: true, member_writes: false, path: '/production-orders', enabled: true, fields: 1 },
        { key: 'lot', name: { it: 'Lotti', en: 'Lots' }, description: { it: 'Lotti', en: 'Lots' }, module: 'traceability', states: [],
            linkable: true, member_writes: true, path: '/traceability', enabled: true, fields: 0 },
    ],
    types: ['text', 'number', 'choice'],
    link_targets: ['production_order', 'lot'],
    limits: { fields_per_entity: 100, options: 200, text: 1000, long_text: 10000 },
};

const commessa: CustomFieldDef = {
    id: 7, entity: 'production_order', key: 'commessa', label: 'Commessa', type: 'text', required: true, visible_roles: [], editable_roles: [],
    locked_states: ['completed'], position: 1, version: 2, created_at: '', updated_at: '',
};

const renderPage = (path = '/settings/modules/custom-fields') => render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <MemoryRouter initialEntries={[path]}><CustomFieldsPage /></MemoryRouter>
    </QueryClientProvider>,
);

beforeAll(async () => {
    await i18n.changeLanguage('it');
});

beforeEach(() => {
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'admin', role: 'admin', full_name: 'A', org_id: 3 } });
    useNavigationStore.setState({ selectedOrgId: 3 });
    vi.spyOn(customFieldsApi, 'entities').mockResolvedValue(entities);
    vi.spyOn(customFieldsApi, 'list').mockImplementation(async (entity) =>
        entity === 'production_order' ? { fields: [commessa], usage: { commessa: 12 } } : { fields: [], usage: {} as Record<string, number> });
});

afterEach(() => {
    vi.restoreAllMocks();
    useAuthStore.setState({ token: null, user: null });
});

describe('Impostazioni › Campi personalizzati', () => {
    it('opens the editor of a record that has no states, which the server sends as null', async () => {
        const noStates = { ...entities.entities[1], key: 'machine', states: null } as unknown as EntitiesResponse['entities'][number];
        vi.spyOn(customFieldsApi, 'entities').mockResolvedValue({ ...entities, entities: [noStates] });
        renderPage('/settings/modules/custom-fields?entity=machine');
        await screen.findByRole('heading', { level: 2 });
        fireEvent.click(screen.getByRole('button', { name: 'Nuovo campo' }));
        expect(await screen.findByRole('dialog')).toBeTruthy();
    });

    it('lists an entity\'s fields with their type, usage and lock', async () => {
        renderPage();
        const list = await screen.findByTestId('custom-field-list');
        expect(within(list).getByText('Commessa')).toBeTruthy();
        expect(within(list).getByText('commessa')).toBeTruthy();
        expect(within(list).getByText('12 record con un valore')).toBeTruthy();
        expect(within(list).getByText(/bloccato: Completato/)).toBeTruthy();
    });

    it('explains an empty entity with examples and offers the starter sets', async () => {
        renderPage('/settings/modules/custom-fields?entity=lot');
        expect(await screen.findByText('Nessun campo personalizzato per lotti')).toBeTruthy();
        expect(screen.getByText(/«Commessa».*«Colore».*«Stampo»/)).toBeTruthy();
        expect(screen.getAllByRole('button', { name: /Modelli pronti/ }).length).toBeGreaterThan(0);
    });

    it('creates a field with a key from its label, options and a live preview', async () => {
        const create = vi.spyOn(customFieldsApi, 'create').mockResolvedValue({ ...commessa, id: 8, key: 'colore', label: 'Colore', type: 'choice' });
        renderPage();
        await screen.findByTestId('custom-field-list');
        fireEvent.click(screen.getAllByRole('button', { name: /Nuovo campo/ })[0]);
        fireEvent.change(await screen.findByLabelText('Etichetta'), { target: { value: 'Colore finitura' } });
        expect((screen.getByLabelText('Chiave') as HTMLInputElement).value).toBe('colore_finitura');
        fireEvent.change(screen.getByLabelText('Tipo'), { target: { value: 'choice' } });
        fireEvent.click(screen.getByRole('button', { name: /Aggiungi opzione/ }));
        fireEvent.change(screen.getByPlaceholderText('es. Rosso'), { target: { value: 'Rosso' } });
        // The preview shows the field as it will be, with its option.
        const preview = screen.getByTestId('field-preview');
        expect(within(preview).getByText('Colore finitura')).toBeTruthy();
        expect(within(preview).getByRole('option', { name: 'Rosso' })).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Crea campo' }));
        await waitFor(() => expect(create).toHaveBeenCalled());
        const body = create.mock.calls[0][0];
        expect(body).toMatchObject({ entity: 'production_order', key: 'colore_finitura', label: 'Colore finitura', type: 'choice' });
        expect(body.options?.[0]).toMatchObject({ value: 'rosso', label: 'Rosso' });
    });

    it('says how many records keep their value before deleting', async () => {
        const remove = vi.spyOn(customFieldsApi, 'remove').mockResolvedValue({ deleted: 7, records_with_values: 12 });
        renderPage();
        await screen.findByTestId('custom-field-list');
        fireEvent.click(screen.getByRole('button', { name: 'Elimina Commessa' }));
        expect(await screen.findByText(/12 record hanno un valore in questo campo/)).toBeTruthy();
        expect(screen.getByText(/I valori restano salvati e tornano se lo ripristini/)).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Elimina campo' }));
        await waitFor(() => expect(remove).toHaveBeenCalledWith(7));
    });

    it('refuses a key that is not one', async () => {
        const create = vi.spyOn(customFieldsApi, 'create');
        renderPage();
        await screen.findByTestId('custom-field-list');
        fireEvent.click(screen.getAllByRole('button', { name: /Nuovo campo/ })[0]);
        fireEvent.change(await screen.findByLabelText('Etichetta'), { target: { value: 'Peso' } });
        fireEvent.change(screen.getByLabelText('Chiave'), { target: { value: '9peso' } });
        fireEvent.click(screen.getByRole('button', { name: 'Crea campo' }));
        expect(await screen.findByText(/Una lettera minuscola/)).toBeTruthy();
        expect(create).not.toHaveBeenCalled();
    });
});
