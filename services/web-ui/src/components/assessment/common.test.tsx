import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, describe, expect, it } from 'vitest';
import '@/i18n';
import { useAuthStore } from '@/stores/useAuthStore';
import { EvidenceLinks } from './common';

const links = [
    { page: '/alarms', label: { it: 'Allarmi', en: 'Alarms' } },
    { page: '/settings/users', label: { it: 'Utenti', en: 'Users' } },
    { page: '/settings/system/backup', label: { it: 'Backup', en: 'Backups' } },
];

afterEach(() => useAuthStore.setState({ user: null }));

describe('EvidenceLinks', () => {
    const shown = (role: string, org_id: number | null) => {
        useAuthStore.setState({ user: { id: 1, username: 'x', role, org_id } as never });
        const { container, unmount } = render(<MemoryRouter><EvidenceLinks org={2} links={links as never} modules={[]} /></MemoryRouter>);
        expect(screen.getAllByRole('listitem')).toHaveLength(3);
        const out = [...container.querySelectorAll('a')].map((a) => a.getAttribute('href'));
        unmount();
        return out;
    };

    it('links the pages each user may open, and names the others', () => {
        expect(shown('admin', null)).toEqual(['/alarms', '/settings/users', '/settings/system/backup']);
        expect(shown('admin', 2)).toEqual(['/alarms', '/settings/users']);
        expect(shown('operator', 2)).toEqual(['/alarms']);
        expect(shown('admin', 3)).toEqual([]); // an assessor from outside
    });
});
