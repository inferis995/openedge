import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Navigate, Route, Routes, useLocation } from 'react-router-dom';
import i18n from '@/i18n';
import SettingsLayout from './SettingsLayout';
import { LEGACY_SETTINGS_REDIRECTS } from './redirects';
import { allSettingsItems, navSections, settingsSections } from '@/components/layout/navigation';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { TimezoneField } from '@/components/settings/TimezoneField';
import { isValidTimeZone } from '@/components/settings/timezones';
import { InfluxDBSettings } from '@/pages/SystemPage';
import { systemApi, type GlobalSettings } from '@/api/system';
import { useAuthStore } from '@/stores/useAuthStore';

function Where() {
    const { pathname } = useLocation();
    return <p data-testid="where">{pathname}</p>;
}

const client = () => new QueryClient({ defaultOptions: { queries: { retry: false, enabled: false } } });

const as = (role: 'admin' | 'user', org_id: number | null) =>
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'u', role, full_name: 'U', org_id } });

beforeAll(async () => {
    await i18n.changeLanguage('it');
});

describe('where settings live', () => {
    afterEach(() => useAuthStore.setState({ token: null, user: null }));

    it('sends every old address to a settings entry', () => {
        const entries = new Set(allSettingsItems().map((i) => i.path));
        for (const [from, to] of Object.entries(LEGACY_SETTINGS_REDIRECTS)) {
            expect(entries.has(to), `${from} → ${to}`).toBe(true);
        }
    });

    it.each([
        ['/oee-profiles', '/settings/modules/oee-profiles'],
        ['/i3x', '/settings/integrations/i3x'],
        ['/i3x/explorer', '/settings/system/developer'],
        ['/energy/settings', '/settings/modules/energy'],
    ])('redirects %s to %s', async (from, to) => {
        as('admin', null);
        render(
            <QueryClientProvider client={client()}>
                <MemoryRouter initialEntries={[from]}>
                    <Routes>
                        {Object.entries(LEGACY_SETTINGS_REDIRECTS).map(([f, t]) => (
                            <Route key={f} path={f} element={<Navigate to={t} replace />} />
                        ))}
                        <Route path="/settings" element={<SettingsLayout />}>
                            <Route path="*" element={<Where />} />
                        </Route>
                    </Routes>
                </MemoryRouter>
            </QueryClientProvider>,
        );
        expect((await screen.findByTestId('where')).textContent).toBe(to);
    });

    it('keeps OEE profiles in the settings and operational data in Produzione', () => {
        const access = { isAdmin: true, isGlobalAdmin: true, isOrgScoped: false };
        const nav = navSections(access).flatMap((s) => s.items.map((i) => i.path));
        expect(nav).not.toContain('/oee-profiles');
        expect(nav).toContain('/shifts');
        expect(nav).toContain('/recipes');
        const modules = settingsSections(access).find((s) => s.key === 'settings.section.modules');
        expect(modules?.items.map((i) => i.path)).toContain('/settings/modules/oee-profiles');
    });

    it('shows the developer tools to administrators only', () => {
        const paths = (isAdmin: boolean) => settingsSections({ isAdmin, isGlobalAdmin: false, isOrgScoped: true })
            .flatMap((s) => s.items.map((i) => i.path));
        expect(paths(true)).toContain('/settings/system/developer');
        expect(paths(false)).not.toContain('/settings/system/developer');
        expect(paths(false)).toContain('/settings/integrations/i3x');
    });

    it('draws one header per entry, with the settings trail', async () => {
        as('admin', null);
        render(
            <QueryClientProvider client={client()}>
                <MemoryRouter initialEntries={['/settings/security']}>
                    <Routes>
                        <Route path="/settings" element={<SettingsLayout />}>
                            <Route path="security" element={<SettingsPageHeader title="Centro sicurezza" description="Stato" />} />
                        </Route>
                    </Routes>
                </MemoryRouter>
            </QueryClientProvider>,
        );
        const h1 = await screen.findAllByRole('heading', { level: 1 });
        expect(h1).toHaveLength(1);
        // The menu's name for the entry, the page's own line under it.
        expect(h1[0].textContent).toBe('Sicurezza');
        expect(screen.getByText('Stato')).toBeTruthy();
        const trail = screen.getByRole('navigation', { name: /percorso|breadcrumb/i });
        expect(trail.textContent).toContain('Impostazioni');
    });
});

describe('time zone field', () => {
    it('knows an IANA zone from anything else', () => {
        expect(isValidTimeZone('Europe/Rome')).toBe(true);
        expect(isValidTimeZone('UTC')).toBe(true);
        expect(isValidTimeZone('Local')).toBe(false);
        expect(isValidTimeZone('Europe/Atlantide')).toBe(false);
        expect(isValidTimeZone('')).toBe(false);
    });

    it('says what applies when empty and flags a wrong name', () => {
        const onChange = vi.fn();
        const { rerender } = render(<TimezoneField id="tz" value="" onChange={onChange} fallback="il fuso del server" />);
        expect(screen.getByText(/Non impostato: vale il fuso del server/)).toBeTruthy();
        fireEvent.change(screen.getByRole('combobox'), { target: { value: 'Europe/Rome' } });
        expect(onChange).toHaveBeenCalledWith('Europe/Rome');
        rerender(<TimezoneField id="tz" value="Marte/Olimpo" onChange={onChange} fallback="il fuso del server" />);
        expect(screen.getByRole('alert').textContent).toMatch(/IANA/);
        expect(screen.getByRole('combobox').getAttribute('aria-invalid')).toBe('true');
    });
});

describe('a settings form that saves as a whole', () => {
    const initial = {
        influx_enabled: 'false', influx_url: '', influx_token: '', influx_org: '', influx_bucket: '',
        influx_batch_size: '500', influx_flush_interval: '10',
    } as unknown as GlobalSettings;

    it('has nothing to save until something changes, checks as you type, puts back', async () => {
        const save = vi.spyOn(systemApi, 'updateSettings').mockResolvedValue(undefined as never);
        const onSaved = vi.fn();
        render(<InfluxDBSettings initial={initial} onSaved={onSaved} />);
        const saveBtn = screen.getByRole('button', { name: 'Salva modifiche' });
        expect((saveBtn as HTMLButtonElement).disabled).toBe(true);
        expect(screen.getByRole('region', { name: /salvataggio|salva/i }).textContent).toMatch(/salvat/i);

        // Turning the export on makes the form dirty and the empty fields required.
        fireEvent.click(screen.getByRole('switch', { name: /esportazione verso InfluxDB/i }));
        expect(screen.getByText(/modifiche non salvate/i)).toBeTruthy();
        expect(screen.getAllByRole('alert').length).toBeGreaterThan(0);
        expect((screen.getByRole('button', { name: 'Salva modifiche' }) as HTMLButtonElement).disabled).toBe(true);

        fireEvent.change(screen.getByLabelText('URL di InfluxDB'), { target: { value: 'https://influx.example:8086' } });
        fireEvent.change(screen.getByLabelText('Organizzazione'), { target: { value: 'acme' } });
        fireEvent.change(screen.getByLabelText('Bucket'), { target: { value: 'openedge' } });
        expect(screen.queryAllByRole('alert')).toHaveLength(0);
        fireEvent.click(screen.getByRole('button', { name: 'Salva modifiche' }));
        expect(save).toHaveBeenCalledWith({ integrations: expect.objectContaining({ influx_enabled: 'true', influx_url: 'https://influx.example:8086', influx_bucket: 'openedge' }) });

        await waitFor(() => expect(onSaved).toHaveBeenCalled());

        // Discard puts the saved values back.
        fireEvent.click(screen.getByRole('button', { name: 'Annulla modifiche' }));
        expect((screen.getByLabelText('URL di InfluxDB') as HTMLInputElement).value).toBe('');
        save.mockRestore();
    });
});
