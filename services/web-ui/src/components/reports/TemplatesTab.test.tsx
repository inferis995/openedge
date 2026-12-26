import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { reportsApi, type Definition } from '@/api/reports';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import i18n from '@/i18n';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { canPrint, templateProblems } from './shared';
import TemplatesTab from './TemplatesTab';

vi.mock('@/hooks/useOrgModules', () => ({ useOrgModules: () => null }));

vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });

const text = (over: Partial<Definition> = {}): Definition =>
    ({ title: 'Turno', header: { show_organization: true, show_logo: true }, sections: [{ type: 'text', text: 'Note' }], ...over });

beforeEach(async () => {
    await i18n.changeLanguage('it');
    useAuthStore.setState({ user: { id: 1, username: 'x', role: 'admin', org_id: 2 } as never });
    useNavigationStore.setState({ selectedOrgId: 2 });
    vi.spyOn(reportsApi, 'meta').mockResolvedValue({ aggregates: [], preset_calendars: {}, shipped_templates: {}, server_timezone: 'UTC' });
    vi.spyOn(reportsApi, 'calendars').mockResolvedValue({ calendars: [], presets: {} } as never);
    vi.spyOn(reportsApi, 'templates').mockResolvedValue([{ id: 5, name: 'Turni', description: '', definition: text(), created_by: '', created_at: '2026-12-01T06:00:00Z', updated_at: '2026-12-01T06:00:00Z' }]);
    vi.spyOn(reportsApi, 'saveTemplate').mockReset().mockResolvedValue({} as never);
    vi.spyOn(reportsApi, 'previewDefinition').mockReset().mockRejectedValue(new Error('no'));
    vi.spyOn(tagsApi, 'getAllWithHierarchy').mockResolvedValue([]);
    vi.spyOn(sitesApi, 'getByOrg').mockResolvedValue([]);
});

async function openNew() {
    render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter><TemplatesTab onArchive={() => {}} /></MemoryRouter>
        </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByRole('button', { name: 'Nuovo modello' }));
    return within(await screen.findByRole('dialog'));
}

describe('a report template', () => {
    it('marks what is missing instead of sending it', async () => {
        const form = await openNew();
        expect(form.queryByRole('alert')).toBeNull();
        fireEvent.click(form.getByRole('button', { name: 'Salva modello' }));
        expect(form.getByText('Scrivi il nome del modello.')).toBeTruthy();
        expect(form.getByText('Scrivi il titolo che si legge sul report.')).toBeTruthy();
        expect(document.activeElement).toBe(form.getByLabelText('Nome del modello'));
        expect(reportsApi.saveTemplate).not.toHaveBeenCalled();

        fireEvent.change(form.getByLabelText('Nome del modello'), { target: { value: 'Mattina' } });
        expect(form.queryByText('Scrivi il nome del modello.')).toBeNull();
        expect(form.getByLabelText('Titolo del report').getAttribute('aria-invalid')).toBe('true');
    });

    it('needs no name for a preview, which is of the document alone', async () => {
        const form = await openNew();
        fireEvent.click(form.getByRole('button', { name: 'Anteprima PDF' }));
        expect(form.getByText('Scrivi il titolo che si legge sul report.')).toBeTruthy();
        expect(form.queryByText('Scrivi il nome del modello.')).toBeNull();
        expect(reportsApi.previewDefinition).not.toHaveBeenCalled();
    });

    it('saves one that has everything', async () => {
        render(
            <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
                <MemoryRouter><TemplatesTab onArchive={() => {}} /></MemoryRouter>
            </QueryClientProvider>,
        );
        fireEvent.keyDown(await screen.findByTestId('row-actions'), { key: 'Enter' });
        fireEvent.click(await screen.findByRole('menuitem', { name: 'Modifica' }));
        fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Salva modello' }));
        await waitFor(() => expect(reportsApi.saveTemplate).toHaveBeenCalledWith(expect.objectContaining({ id: 5, name: 'Turni' })));
    });
});

describe('what a template still needs', () => {
    const of = (d: Partial<Definition>) => templateProblems('x', text(d));

    it('is said for each section', () => {
        expect(of({ sections: [{ type: 'table', tags: [] }, { type: 'chart', tags: [1] }, { type: 'kpi', tiles: [] }, { type: 'text', text: '  ' }, { type: 'alarms' }] }).sections)
            .toEqual(['tags', undefined, 'tiles', 'text', undefined]);
        expect(of({ sections: [{ type: 'kpi', tiles: [{ label: '', tag_id: 0, aggregate: 'avg' }] }] }).sections).toEqual(['tile_tags']);
    });

    it('is a calendar where something is split by time band', () => {
        const sections: Definition['sections'] = [{ type: 'table', tags: [1], by_band: true }, { type: 'kpi', tiles: [{ label: '', tag_id: 1, aggregate: 'avg', band: 'F1' }] }];
        expect(of({ sections }).sections).toEqual(['calendar', 'calendar']);
        expect(canPrint(of({ sections, calendar: 'it-arera-f123' }))).toBe(true);
    });

    it('is a title and something in it', () => {
        expect(of({ title: ' ', sections: [] })).toMatchObject({ name: false, title: true, empty: true });
        expect(templateProblems('', text())).toMatchObject({ name: true });
        expect(canPrint(templateProblems('', text()))).toBe(true);
    });
});
