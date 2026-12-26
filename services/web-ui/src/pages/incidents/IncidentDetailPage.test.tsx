import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { assessmentApi } from '@/api/assessment';
import { incidentsApi, type Draft, type Incident, type Meta } from '@/api/incidents';
import { organizationsApi } from '@/api/organizations';
import { useAuthStore } from '@/stores/useAuthStore';
import IncidentDetailPage from './IncidentDetailPage';

const text = (s: string) => ({ it: s, en: s });
const aware = new Date(Date.now() - 20 * 3600 * 1000).toISOString();
const incident: Incident = {
    id: 7, org_id: 2, number: 'INC-2026-0001', title: 'PLC reprogrammed', description: '', status: 'investigating', severity: 'high',
    category: 'intrusions', subcategory: '', root_cause: '', significant: null, significance: {}, drill: false,
    detected_at: aware, aware_at: aware, reporter: 'Bob', reporter_contact: '', affected: {}, impact: {}, iocs: [], lessons: {}, source: 'manual',
    source_ref: {}, created_by: 'bob', created_at: aware, updated_at: aware, assets: [], timezone: 'Europe/Rome', reports: [],
    deadlines: [
        { stage: 'early_warning', due_at: new Date(Date.now() + 4 * 3600 * 1000).toISOString(), state: 'pending', basis: '', required: true },
        { stage: 'notification', due_at: new Date(Date.now() + 52 * 3600 * 1000).toISOString(), state: 'pending', basis: '', required: true },
        { stage: 'intermediate', state: 'waiting', basis: '', required: false },
        { stage: 'final', due_at: new Date(Date.now() + 33 * 86400 * 1000).toISOString(), provisional: true, state: 'pending', basis: '', required: true },
    ],
};
const meta: Meta = {
    taxonomy: { key: 'enisa-rsit', name: text('RSIT'), source: 'ENISA', note: text(''), categories: [{ key: 'intrusions', name: text('Intrusions'), types: [] }],
        root_causes: [{ key: 'malicious_actions', name: text('Malicious actions'), types: [] }] },
    default_taxonomy: {} as Meta['taxonomy'],
    criteria: [{ key: 'op_disruption', group: 'directive', text: text('Severe operational disruption?'), ref: 'Art. 23(3)(a)', binding: true }],
    stages: [{ key: 'early_warning', name: text('Early warning'), ref: 'Art. 23(4)(a)', what: text('Within 24 hours of becoming aware') }],
    statuses: ['open', 'investigating', 'contained', 'recovered', 'closed', 'dismissed'], severities: ['low', 'medium', 'high', 'critical'],
    phases: ['containment', 'eradication', 'recovery', 'lessons'], ioc_types: ['ip'], event_kinds: ['note'], channels: ['acn_portal'],
    alert_channels: ['email'], entity_type: 'important',
};
const draft: Draft = {
    format: 'openedge-nis2-report-v1', stage: 'early_warning', stage_name: 'Early warning', reference: 'Dir. (EU) 2022/2555 Art. 23(4)(a)',
    purpose: '', language: 'en', number: 'INC-2026-0001', drill: false, timezone: 'Europe/Rome', recipient: 'CSIRT Italia', generated_at: aware,
    entity: [{ key: 'acn_code', label: 'ACN registration code', value: '', required: true, missing: true }],
    fields: [{ key: 'title', label: 'Title', value: 'PLC reprogrammed', required: true, missing: false },
        { key: 'malicious', label: 'Suspected unlawful or malicious act?', value: '', required: true, missing: true }],
    missing: ['acn_code', 'malicious'], complete: false, evidence: [], disclaimer: '',
};

function renderPage() {
    return render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={['/incidents/7']}>
                <Routes><Route path="/incidents/:id" element={<IncidentDetailPage />} /></Routes>
            </MemoryRouter>
        </QueryClientProvider>,
    );
}

beforeEach(async () => {
    await i18n.changeLanguage('en');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'alice', role: 'admin', full_name: 'Alice', org_id: 2 } });
    vi.spyOn(organizationsApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(assessmentApi, 'me').mockResolvedValue({ role: 'admin', global_admin: false, home_org_id: 2, org_id: 2, writer: true, organizations: [{ id: 2, name: 'Acme' }], assigned: [] });
    vi.spyOn(incidentsApi, 'me').mockResolvedValue({ manager: true, member: true, user_id: 1, name: 'Alice' });
    vi.spyOn(incidentsApi, 'meta').mockResolvedValue(meta);
    vi.spyOn(incidentsApi, 'get').mockResolvedValue(incident);
    vi.spyOn(incidentsApi, 'draft').mockResolvedValue(draft);
});
afterEach(() => vi.restoreAllMocks());

describe('incident page', () => {
    it('shows what to send now, by when, and what is missing', async () => {
        renderPage();
        const panel = (await screen.findByRole('heading', { name: /What to send now: Early warning/ })).closest('section') as HTMLElement;
        expect(within(panel).getByText(/Within 24 hours/)).toBeTruthy();
        await waitFor(() => expect(within(panel).getAllByText('Missing')).toHaveLength(2));
        expect(within(panel).getByText(/2 required fields are missing/)).toBeTruthy();
        // The countdown: about 4 hours left.
        expect(within(panel).getByText(/^[34] h \d\d min$/)).toBeTruthy();
        expect(screen.getByText(/Significance is not decided yet/)).toBeTruthy();
    });

    it('records a submission with its protocol', async () => {
        const submit = vi.spyOn(incidentsApi, 'submit').mockResolvedValue({ id: 1, stage: 'early_warning', language: 'en', sha256: 'ab'.repeat(32),
            submitted_at: new Date().toISOString(), submitted_by: 'Alice', channel: 'acn_portal', protocol: 'CSIRT-42', recipient: '', note: '', drill: false, created_at: '' });
        renderPage();
        fireEvent.click(await screen.findByRole('button', { name: /Record the submission/ }));
        const dialog = await screen.findByRole('dialog');
        expect(within(dialog).getByText(/required fields missing/)).toBeTruthy();
        fireEvent.change(within(dialog).getByLabelText('Protocol'), { target: { value: 'CSIRT-42' } });
        fireEvent.click(within(dialog).getByRole('button', { name: 'Record' }));
        await waitFor(() => expect(submit).toHaveBeenCalled());
        expect(submit.mock.calls[0][2]).toMatchObject({ stage: 'early_warning', protocol: 'CSIRT-42', channel: 'acn_portal', language: 'en' });
    });

    it('asks about personal data and prepares the notification to their authority', async () => {
        const due = new Date(Date.now() + 52 * 3600 * 1000).toISOString();
        const x: Incident = { ...incident, significant: false, reports: [], deadlines: [{ stage: 'gdpr', due_at: due, state: 'condition', basis: '', required: false }] };
        vi.spyOn(incidentsApi, 'get').mockResolvedValue(x);
        const update = vi.spyOn(incidentsApi, 'update').mockResolvedValue(x);
        renderPage();
        expect(await screen.findByText(/Are personal data involved/)).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Answer' }));
        await screen.findByLabelText('Personal data breach?');
        // Without an answer nothing asks what happened to them.
        expect(screen.queryByLabelText('Likely consequences for the people')).toBeNull();
        fireEvent.change(screen.getByLabelText('Personal data breach?'), { target: { value: 'yes' } });
        fireEvent.change(screen.getByLabelText('Likely consequences for the people'), { target: { value: 'Identity theft' } });
        fireEvent.click(screen.getByRole('button', { name: 'Save' }));
        await waitFor(() => expect(update).toHaveBeenCalled());
        const body = update.mock.calls[0][2];
        expect(body.impact).toMatchObject({ personal_data: 'yes', personal_data_consequences: 'Identity theft' });
        // Times nobody touched are not sent: the fields hold minutes only.
        expect(body.aware_at).toBeUndefined();
        expect(body.detected_at).toBeUndefined();
    });

    it('takes the same minute as the detection for the same time', async () => {
        // Opened by an alarm: the detection has seconds, the field does not.
        const x: Incident = { ...incident, reports: [], detected_at: '2026-12-24T08:05:32Z', aware_at: '2026-12-24T09:00:00Z' };
        vi.spyOn(incidentsApi, 'get').mockResolvedValue(x);
        const update = vi.spyOn(incidentsApi, 'update').mockResolvedValue(x);
        renderPage();
        fireEvent.click(await screen.findByRole('button', { name: 'Complete the details' }));
        const detected = await screen.findByLabelText<HTMLInputElement>('Detected at');
        fireEvent.change(screen.getByLabelText('Became aware at'), { target: { value: detected.value } });
        fireEvent.click(screen.getByRole('button', { name: 'Save' }));
        await waitFor(() => expect(update).toHaveBeenCalled());
        expect(update.mock.calls[0][2].aware_at).toBe('2026-12-24T08:05:32Z');
    });

    it('records the notice to the data protection authority on its own channel', async () => {
        const due = new Date(Date.now() + 52 * 3600 * 1000).toISOString();
        vi.spyOn(incidentsApi, 'get').mockResolvedValue({ ...incident, significant: false, deadlines: [{ stage: 'gdpr', due_at: due, state: 'pending', basis: '', required: true }] });
        const submit = vi.spyOn(incidentsApi, 'submit').mockResolvedValue({ id: 1, stage: 'gdpr', language: 'en', sha256: 'ab'.repeat(32),
            submitted_at: '', submitted_by: 'Alice', channel: 'garante_portal', protocol: '', recipient: '', note: '', drill: false, created_at: '' });
        renderPage();
        await screen.findByRole('heading', { name: /What to send now: Data protection authority/ });
        expect(screen.getByText(/sends nothing to the data protection authority/)).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: /Record the submission/ }));
        fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Record' }));
        await waitFor(() => expect(submit).toHaveBeenCalled());
        expect(submit.mock.calls[0][2]).toMatchObject({ stage: 'gdpr', channel: 'garante_portal' });
    });

    it('shows the thresholds the organization set next to the criterion they decide', async () => {
        const criterion = { ...meta.criteria[0], key: 'acn_service_levels', group: 'acn' as const, text: text('Expected service levels breached?') };
        vi.spyOn(incidentsApi, 'meta').mockResolvedValue({ ...meta, criteria: [criterion],
            service_levels: [{ kind: 'service', name: 'Line 1', measure: 'Stop', threshold: '4 hours' }, { kind: 'access', name: 'PLC admins', measure: '', threshold: 'one' }] });
        renderPage();
        fireEvent.click(await screen.findByRole('button', { name: 'Assess now' }));
        expect(await screen.findByText('Line 1')).toBeTruthy();
        expect(screen.queryByText('PLC admins')).toBeNull();
    });

    it('lets a reporter read but not manage', async () => {
        vi.spyOn(incidentsApi, 'me').mockResolvedValue({ manager: false, member: true, user_id: 2, name: 'Bob' });
        renderPage();
        await screen.findByRole('heading', { name: /What to send now/ });
        expect(screen.queryByRole('button', { name: /Record the submission/ })).toBeNull();
        expect(screen.queryByLabelText('Status')).toBeNull();
    });
});
