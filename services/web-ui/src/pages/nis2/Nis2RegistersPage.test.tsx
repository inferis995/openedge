import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { assessmentApi } from '@/api/assessment';
import { nis2RegistersApi, type Duty, type Meta, type RegDocument, type Service, type Settings, type Summary, type Supplier } from '@/api/nis2Registers';
import { organizationsApi } from '@/api/organizations';
import { useAuthStore } from '@/stores/useAuthStore';
import Nis2RegistersPage from './Nis2RegistersPage';
import { today } from './shared';

const text = (s: string) => ({ it: s, en: s });
const ref = { source: 'law', ref: 'art. 7' };
const shift = (days: number) => { const d = new Date(`${today()}T12:00:00`); d.setDate(d.getDate() + days); return d.toISOString().slice(0, 10); };

const meta: Meta = {
    catalog: {
        version: '2026.1', updated: '2026-12-24', disclaimer: text('Not legal advice.'),
        sources: [{ key: 'law', title: 'D.Lgs. 138/2024', url: 'https://example.org/law' }],
        document_types: [{ key: 'policies', title: text('Security policies'), codes: ['GV.PO-01'], review_months: 12, ref },
            { key: 'continuity', title: text('Continuity plan'), codes: ['ID.IM-04'], review_months: 24, ref: { ...ref, uncertain: true } }],
        review_ref: ref,
        relevance: [{ key: 'ict', title: text('ICT supply'), ref }, { key: 'non_fungible', title: text('Non-fungible supply') }, { key: 'none', title: text('Not relevant') }],
        clauses: [{ key: 'incident_notice', title: text('Incident notice') }, { key: 'audit_right', title: text('Right to audit') }],
        role_groups: [{ key: 'management', title: text('Management') }, { key: 'staff', title: text('Staff') }],
        categories: [{ key: 'high', title: text('High impact') }, { key: 'medium', title: text('Medium impact') }],
        models: [{ key: 1, title: text('Annex 1'), description: text('') }], macro_ref: { ...ref, uncertain: true },
        macro_areas: [{ key: 'production', title: text('Production'), categories: { 1: 'medium', 2: 'medium' } }],
    },
    people: [{ id: 1, username: 'alice', name: 'Alice' }], sites: [{ id: 3, name: 'Plant A' }], assets: [], assets_on: false, incidents_on: true,
};
const settings: Settings = {
    listed_on: '', acn_model: 1, reminders: null, reminders_on: true, alert_days: [30, 7], alert_overdue: true, entity_type: 'important',
    alert_channels: ['email'], csirt_name: '', service_levels: [{ kind: 'service', name: 'Line 2', measure: 'stop', threshold: '4 h' }], entity_name: 'Acme',
};
const summary: Summary = {
    today: today(), overdue: 1, due_30: 0, duties: {}, expected_documents: 2, approved_documents: 1, missing_documents: ['continuity'], documents: 1,
    suppliers: 1, relevant_suppliers: 0, suppliers_to_assess: 1, supplier_reviews_overdue: 0, trained: 0, without_training: 1, services: 1, listed: false, reminders_on: true,
};
const duty = (d: Partial<Duty>): Duty => ({
    key: 'annual_update', occurrence: '2026', rule: 'yearly', title: text('Annual update'), description: text('Send the update'), refs: [{ ...ref, uncertain: true }],
    from: shift(-50), due: shift(-3), state: 'overdue', status: 'todo', reason: '', owner_id: null, owner_name: '', done_on: '', done_by: '', note: '', reference: '', receipts: [], ...d,
});
const version = { document_id: 5, location: '', change_note: '', created_by: 'alice', created_at: '2026-01-10T10:00:00Z', file: null };
const document_: RegDocument = {
    id: 5, doc_type: 'policies', type_label: '', title: 'Our policy', owner_id: null, owner_name: '', measure_codes: ['GV.PO-01'], next_review_on: shift(200), note: '', retired: false,
    state: 'approved', review_overdue: false, versions: [{ ...version, id: 12, version: '2.0', state: 'draft' },
        { ...version, id: 11, version: '1.0', state: 'approved', approver_name: 'Board', approver_role: 'Directors', approved_on: '2026-01-15', approval_kind: 'approval', recorded_by: 'alice' }],
};
const supplier: Supplier = {
    id: 9, name: 'ACME Srl', tax_code: '', vat_number: 'IT01', country: 'IT', cpv_codes: [], relevance: '', relevance_reason: '', services: 'SCADA', remote_access: true, remote_note: 'VPN',
    contact_name: '', contact_email: '', contact_phone: '', contract_ref: '', contract_end: '', clauses: {}, owner_id: null, owner_name: '', next_review_on: '', note: '', ended: false,
    assets: [], last_review: null, clauses_done: 0, review_overdue: false, reviews: [],
};
const service: Service = {
    id: 4, name: 'Bottling', description: '', macro_area: 'production', category: 'high', preassigned: 'medium', category_reason: 'only line', rto_hours: 4, rpo_hours: 1,
    level_name: 'Line 2', level: settings.service_levels[0], note: '', sites: [{ id: 3, name: 'Plant A' }],
};

function renderPage(at = '/nis2') {
    return render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={[at]}><Nis2RegistersPage /></MemoryRouter>
        </QueryClientProvider>,
    );
}
const asManager = (manager: boolean) => vi.spyOn(nis2RegistersApi, 'me').mockResolvedValue({ manager, member: true, user_id: 1, name: 'Alice' });

beforeEach(async () => {
    await i18n.changeLanguage('en');
    useAuthStore.setState({ token: 't', user: { id: 1, username: 'alice', role: 'admin', full_name: 'Alice', org_id: 2 } });
    vi.spyOn(organizationsApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(assessmentApi, 'me').mockResolvedValue({ role: 'admin', global_admin: false, home_org_id: 2, org_id: 2, writer: true, organizations: [{ id: 2, name: 'Acme' }], assigned: [] });
    asManager(true);
    vi.spyOn(nis2RegistersApi, 'meta').mockResolvedValue(meta);
    vi.spyOn(nis2RegistersApi, 'settings').mockResolvedValue(settings);
    vi.spyOn(nis2RegistersApi, 'summary').mockResolvedValue(summary);
    vi.spyOn(nis2RegistersApi, 'deadlines').mockResolvedValue([{ kind: 'document', item: 'document:5', title: text('Our policy'), due: shift(10), days_left: 10, overdue: false, owner_id: null, owner_name: '' }]);
    vi.spyOn(nis2RegistersApi, 'duties').mockResolvedValue([duty({ uncertain: true }), duty({ key: 'registration', title: text('Registration'), state: 'done', status: 'done', done_on: shift(-40), done_by: 'Alice' })]);
    vi.spyOn(nis2RegistersApi, 'documents').mockResolvedValue([document_]);
    vi.spyOn(nis2RegistersApi, 'suppliers').mockResolvedValue([supplier]);
    vi.spyOn(nis2RegistersApi, 'supplier').mockResolvedValue(supplier);
    vi.spyOn(nis2RegistersApi, 'services').mockResolvedValue([service]);
    vi.spyOn(nis2RegistersApi, 'training').mockResolvedValue([]);
    vi.spyOn(nis2RegistersApi, 'coverage').mockResolvedValue({ groups: [{ group: 'management', title: text('Management'), people: 2, valid: 1, expired: ['Bob'] }], users: 1, without: ['Alice'] });
});
afterEach(() => vi.restoreAllMocks());

describe('NIS2 registers', () => {
    it('opens on what is still to do, says what is late and that the listing date is missing', async () => {
        renderPage();
        const row = (await screen.findByRole('button', { name: /Annual update 2026/ })).closest('tr') as HTMLElement;
        expect(within(row).getByText('Overdue')).toBeTruthy();
        expect(within(row).getByText('3 days late')).toBeTruthy();
        expect(within(row).getByText('to be verified')).toBeTruthy();
        expect(screen.queryByRole('button', { name: /Registration/ })).toBeNull();
        expect(screen.getByText(/notice of inclusion in the NIS list is missing/)).toBeTruthy();
        expect(screen.getByText(/Not legal advice/)).toBeTruthy();
    });

    it('marks a duty done with the day and sends only what belongs to that state', async () => {
        const save = vi.spyOn(nis2RegistersApi, 'saveDuty').mockResolvedValue(duty({}));
        renderPage();
        fireEvent.click(await screen.findByRole('button', { name: /Annual update 2026/ }));
        const dialog = await screen.findByRole('dialog');
        fireEvent.change(within(dialog).getByLabelText('State'), { target: { value: 'done' } });
        expect((within(dialog).getByLabelText('Done on') as HTMLInputElement).value).toBe(today());
        fireEvent.change(within(dialog).getByLabelText('Reference'), { target: { value: 'PROT-1' } });
        fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
        await waitFor(() => expect(save).toHaveBeenCalled());
        expect(save.mock.calls[0][1]).toMatchObject({ key: 'annual_update', occurrence: '2026' });
        expect(save.mock.calls[0][2]).toEqual({ status: 'done', owner_id: 0, note: '', reference: 'PROT-1', done_on: today(), done_by: 'Alice' });
        await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    });

    it('goes from a deadline to its record and records an approval on the draft only', async () => {
        const approve = vi.spyOn(nis2RegistersApi, 'approve').mockResolvedValue({});
        renderPage();
        fireEvent.click(await screen.findByRole('button', { name: 'Our policy' }));
        const dialog = await screen.findByRole('dialog', { name: 'Our policy' });
        expect(within(dialog).getByText(/Approved by Board \(Directors\)/)).toBeTruthy();
        expect(within(dialog).getAllByRole('button', { name: 'Record approval' })).toHaveLength(1);
        fireEvent.click(within(dialog).getByRole('button', { name: 'Record approval' }));
        const form = within(dialog).getByRole('form', { name: 'Record approval' });
        fireEvent.change(within(form).getByLabelText('Approved by'), { target: { value: 'Board' } });
        fireEvent.change(within(form).getByLabelText('Role'), { target: { value: 'Directors' } });
        fireEvent.click(within(form).getByRole('button', { name: 'Record' }));
        await waitFor(() => expect(approve).toHaveBeenCalledWith(2, 5, 12, { approver_name: 'Board', approver_role: 'Directors', approved_on: today(), note: '', next_review_on: null }));
    });

    it('lists the document types still missing', async () => {
        renderPage('/nis2?tab=documents');
        expect(await screen.findByText(/1 of the documents listed in ACN's guide is missing/)).toBeTruthy();
        expect(screen.getByRole('button', { name: 'Add: Continuity plan' })).toBeTruthy();
    });

    it('gives the file to the new version, not to the document whose answer comes back', async () => {
        const plain = { ...document_, versions: [document_.versions[1]] };
        vi.spyOn(nis2RegistersApi, 'documents').mockResolvedValue([plain]);
        // The server answers with the document (id 5), its new draft among the versions.
        vi.spyOn(nis2RegistersApi, 'saveVersion').mockResolvedValue(document_);
        const put = vi.spyOn(nis2RegistersApi, 'putVersionFile').mockResolvedValue({ id: 1, filename: 'v2.pdf', content_type: '', size: 1, sha256: '', uploaded_by: '', uploaded_at: '' });
        renderPage('/nis2?tab=documents&open=5');
        const dialog = await screen.findByRole('dialog', { name: 'Our policy' });
        fireEvent.click(within(dialog).getByRole('button', { name: 'New version' }));
        // One thing to save at a time: the document's own Save waits.
        expect(within(dialog).queryByRole('button', { name: 'Save' })).toBeNull();
        const form = within(dialog).getByRole('form', { name: 'New version' });
        fireEvent.change(within(form).getByLabelText('Version'), { target: { value: '2.0' } });
        const file = new File(['x'], 'v2.pdf');
        fireEvent.change(within(form).getByLabelText('File'), { target: { files: [file] } });
        fireEvent.click(within(form).getByRole('button', { name: 'Save version' }));
        await waitFor(() => expect(put).toHaveBeenCalledWith(2, 5, 12, file));
    });

    it('offers no second draft while one waits for approval', async () => {
        renderPage('/nis2?tab=documents&open=5');
        const dialog = await screen.findByRole('dialog', { name: 'Our policy' });
        expect(within(dialog).queryByRole('button', { name: 'New version' })).toBeNull();
    });

    it('asks why a supplier is relevant and leaves the asset links alone without the inventory', async () => {
        const save = vi.spyOn(nis2RegistersApi, 'saveSupplier').mockResolvedValue(supplier);
        renderPage('/nis2?tab=suppliers&open=9');
        const dialog = await screen.findByRole('dialog', { name: 'ACME Srl' });
        expect(within(dialog).queryByLabelText('Why')).toBeNull();
        fireEvent.change(within(dialog).getByLabelText('Relevance'), { target: { value: 'ict' } });
        fireEvent.change(within(dialog).getByLabelText('Why'), { target: { value: 'runs the SCADA' } });
        fireEvent.change(within(dialog).getByLabelText('CPV codes'), { target: { value: '48000000-8; 72000000-5' } });
        fireEvent.click(within(dialog).getByRole('button', { name: 'Save' }));
        await waitFor(() => expect(save).toHaveBeenCalled());
        const [, body, id] = save.mock.calls[0];
        expect(id).toBe(9);
        expect(body).toMatchObject({ relevance: 'ict', relevance_reason: 'runs the SCADA', cpv_codes: ['48000000-8', '72000000-5'] });
        expect('asset_ids' in body).toBe(false);
    });

    it('checks a CSV before writing and writes nothing while a row is wrong', async () => {
        const run = vi.spyOn(nis2RegistersApi, 'importSuppliers')
            .mockResolvedValueOnce({ dry_run: true, rows: 2, created: 1, updated: 0, columns: ['name'], ignored: ['foo'], errors: [{ row: 3, name: 'X', error: 'country: two letters' }] })
            .mockResolvedValue({ dry_run: true, rows: 2, created: 2, updated: 0, columns: ['name'], ignored: null, errors: null });
        renderPage('/nis2?tab=suppliers');
        fireEvent.click(await screen.findByRole('button', { name: 'Import list' }));
        const dialog = await screen.findByRole('dialog');
        const input = within(dialog).getByLabelText('CSV or Excel file');
        fireEvent.change(input, { target: { files: [new File(['name'], 'a.csv')] } });
        expect(await within(dialog).findByText(/Write the country with two letters/)).toBeTruthy();
        expect((within(dialog).getByRole('button', { name: 'Import' }) as HTMLButtonElement).disabled).toBe(true);
        fireEvent.change(input, { target: { files: [new File(['name'], 'b.csv')] } });
        await waitFor(() => expect((within(dialog).getByRole('button', { name: 'Import' }) as HTMLButtonElement).disabled).toBe(false));
        expect(run.mock.calls.every((c) => c[2] === true)).toBe(true);
        fireEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
        await waitFor(() => expect(run).toHaveBeenLastCalledWith(2, expect.any(File), false));
    });

    it('shows a service whose category differs from the model, and who has no training', async () => {
        renderPage('/nis2?tab=services');
        expect(await screen.findByText('the model: Medium impact')).toBeTruthy();
        fireEvent.click(screen.getByRole('button', { name: 'Bottling' }));
        const dialog = await screen.findByRole('dialog', { name: 'Bottling' });
        expect((within(dialog).getByLabelText('Reason') as HTMLTextAreaElement).required).toBe(true);
        expect((within(dialog).getByLabelText('Expected service level') as HTMLSelectElement).value).toBe('Line 2');
    });

    it('shows a reader the training log without any way to write', async () => {
        asManager(false);
        renderPage('/nis2?tab=training');
        expect(await screen.findByText('1 of 2 with valid training')).toBeTruthy();
        expect(screen.getByText('Expired: Bob')).toBeTruthy();
        expect(screen.queryByRole('button', { name: 'Record training' })).toBeNull();
    });
});
