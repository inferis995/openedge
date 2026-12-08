import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import '@/i18n';
import i18n from '@/i18n';
import { assessmentApi, type Interview, type Question, type SaveResult } from '@/api/assessment';
import { organizationsApi } from '@/api/organizations';
import { useAuthStore } from '@/stores/useAuthStore';
import InterviewPage from './InterviewPage';

const text = (s: string) => ({ it: s, en: s });
const q = (id: string, extra: Partial<Question> = {}): Question => ({
    id, domain: 'net', refs: [{ source: 'iec', ref: 'SR 5.1' }], weight: 3, answer: 'ynp', text: text(`Question ${id}?`),
    guidance: text('How to check'), evidence: text('Diagram'), remediation: text('Segment'), effort: 'low', cost: 'low', ...extra,
});

function interview(status: 'in_progress' | 'frozen' = 'in_progress'): Interview {
    return {
        assessment: {
            id: 7, org_id: 2, organization: 'Acme', number: 'VA-2026-001', title: 'Quick check Acme', status, scope: { site_ids: [], area_ids: [], lines: [] },
            method: '', language: 'en', lead: 'Carlo', assessors: ['Carlo'], started_at: '2026-12-08T09:00:00Z',
            summary: { compliance: null, maturity: null, coverage: 0, answered: 0, applicable: 3, unanswered: 3, gaps: 0, high_gaps: 0, effort_days: 0, frameworks: {} },
            frameworks: [], zones: [], created_by: 'carlo', created_at: '', updated_at: '', can_write: status === 'in_progress',
        },
        frameworks: [{
            key: 'quickcheck', version: '2026.1', name: text('Quick check'), description: text(''), zone_scoped: false, notes: text(''), sources: [],
            domains: [{ key: 'net', name: text('Network') }],
            questions: [q('QC-08'), q('QC-09'), q('QC-05', { answer: 'maturity' })],
        }],
        zones: [],
        answers: [],
        score: { overall: { compliance: null, maturity: null, applicable: 3, answered: 0, na: 0, flagged: 0, coverage: 0 }, frameworks: [], gaps: [], roadmap: [], effort_days: 0, unanswered: 3 },
    };
}

const saved: SaveResult = { saved: [], conflicts: [], summary: interview().assessment.summary };

function renderPage() {
    return render(
        <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
            <MemoryRouter initialEntries={['/assessments/7/interview']}>
                <Routes><Route path="/assessments/:id/interview" element={<InterviewPage />} /></Routes>
            </MemoryRouter>
        </QueryClientProvider>,
    );
}

function setOnline(v: boolean) {
    Object.defineProperty(window.navigator, 'onLine', { value: v, configurable: true });
    window.dispatchEvent(new Event(v ? 'online' : 'offline'));
}

beforeEach(async () => {
    await i18n.changeLanguage('en');
    localStorage.clear();
    setOnline(true);
    useAuthStore.setState({ token: 't', user: { id: 4, username: 'carlo', role: 'assessor', full_name: 'Carlo', org_id: 2 } });
    vi.spyOn(organizationsApi, 'getAll').mockResolvedValue([]);
    vi.spyOn(assessmentApi, 'me').mockResolvedValue({ role: 'assessor', global_admin: false, home_org_id: 2, org_id: 2, writer: true,
        organizations: [{ id: 2, name: 'Acme' }], assigned: [] });
    vi.spyOn(assessmentApi, 'evidence').mockResolvedValue([]);
});

afterEach(() => {
    vi.restoreAllMocks();
    setOnline(true);
});

describe('interview mode', () => {
    it('answers from the keyboard, advances, shows the progress and autosaves', async () => {
        vi.spyOn(assessmentApi, 'interview').mockResolvedValue(interview());
        const save = vi.spyOn(assessmentApi, 'saveAnswers').mockResolvedValue(saved);
        renderPage();
        expect(await screen.findByRole('heading', { name: 'Question QC-08?' }, { timeout: 5000 })).toBeTruthy();
        expect(screen.getByTestId('progress').textContent).toContain('0/3');
        fireEvent.keyDown(window, { key: 'y' });
        // Auto-advance to the next question.
        expect(await screen.findByRole('heading', { name: 'Question QC-09?' }, { timeout: 5000 })).toBeTruthy();
        expect(screen.getByTestId('progress').textContent).toContain('1/3');
        await waitFor(() => expect(save).toHaveBeenCalled(), { timeout: 3000 });
        const [org, id, batch] = save.mock.calls[0];
        expect([org, id]).toEqual([2, 7]);
        expect(batch).toEqual([expect.objectContaining({ framework: 'quickcheck', question_id: 'QC-08', zone_id: 0, value: 'yes' })]);
        // Partial with P, flag with F, back with the left arrow.
        fireEvent.keyDown(window, { key: 'f' });
        expect(screen.getByRole('button', { name: /^Flag$/ }).getAttribute('aria-pressed')).toBe('true');
        fireEvent.keyDown(window, { key: 'ArrowLeft' });
        expect(await screen.findByRole('heading', { name: 'Question QC-08?' }, { timeout: 5000 })).toBeTruthy();
        expect(screen.getByRole('radio', { name: /^Yes/ }).getAttribute('aria-checked')).toBe('true');
        // A maturity question takes a digit.
        fireEvent.keyDown(window, { key: 'u' });
        expect(await screen.findByRole('heading', { name: 'Question QC-09?' }, { timeout: 5000 })).toBeTruthy();
        fireEvent.keyDown(window, { key: 'ArrowRight' });
        expect(await screen.findByRole('heading', { name: 'Question QC-05?' }, { timeout: 5000 })).toBeTruthy();
        fireEvent.keyDown(window, { key: '3' });
        expect(screen.getByRole('radio', { name: /^3/ }).getAttribute('aria-checked')).toBe('true');
        expect(screen.getByTestId('progress').textContent).toContain('2/3');
        await waitFor(() => expect(screen.getByTestId('sync-state').textContent).toMatch(/Saved/), { timeout: 3000 });
        expect(localStorage.getItem('oe.asm.queue.2.7')).toBeNull();
    });

    it('keeps the answers on the device without network and sends them when it is back', async () => {
        vi.spyOn(assessmentApi, 'interview').mockResolvedValue(interview());
        const save = vi.spyOn(assessmentApi, 'saveAnswers').mockResolvedValue(saved);
        renderPage();
        await screen.findByRole('heading', { name: 'Question QC-08?' }, { timeout: 5000 });
        setOnline(false);
        fireEvent.click(screen.getByRole('radio', { name: /^No/ }));
        await waitFor(() => expect(screen.getByTestId('sync-state').textContent).toMatch(/Offline · 1 waiting/), { timeout: 3000 });
        expect(save).not.toHaveBeenCalled();
        expect(JSON.parse(localStorage.getItem('oe.asm.queue.2.7') ?? '[]')).toEqual([expect.objectContaining({ question_id: 'QC-08', value: 'no' })]);
        setOnline(true);
        await waitFor(() => expect(save).toHaveBeenCalledTimes(1), { timeout: 3000 });
        await waitFor(() => expect(screen.getByTestId('sync-state').textContent).toMatch(/Saved/));
        expect(localStorage.getItem('oe.asm.queue.2.7')).toBeNull();
    });

    it('opens from the device when the server cannot be reached', async () => {
        localStorage.setItem('oe.asm.interview.2.7', JSON.stringify(interview()));
        vi.spyOn(assessmentApi, 'interview').mockRejectedValue(new Error('Network Error'));
        renderPage();
        expect(await screen.findByRole('heading', { name: 'Question QC-08?' }, { timeout: 5000 })).toBeTruthy();
    });

    it('is read only once the assessment is frozen', async () => {
        vi.spyOn(assessmentApi, 'interview').mockResolvedValue(interview('frozen'));
        const save = vi.spyOn(assessmentApi, 'saveAnswers').mockResolvedValue(saved);
        renderPage();
        await screen.findByRole('heading', { name: 'Question QC-08?' }, { timeout: 5000 });
        expect((screen.getByRole('radio', { name: /^Yes/ }) as HTMLButtonElement).disabled).toBe(true);
        fireEvent.keyDown(window, { key: 'y' });
        await new Promise((r) => setTimeout(r, 900));
        expect(save).not.toHaveBeenCalled();
        expect(screen.getByText(/the answers do not change/)).toBeTruthy();
        // The waits above add up to 5.9 s, past vitest's 5 s default for the
        // whole test: on a slow runner the first render alone used it up.
    }, 15000);
});
