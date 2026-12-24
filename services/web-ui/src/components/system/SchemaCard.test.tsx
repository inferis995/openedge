import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import '@/i18n';
import type { SchemaInfo } from '@/api/diagnostics';
import SchemaCard from './SchemaCard';

const info = (schema: Partial<SchemaInfo['schema']>): SchemaInfo => ({
    schema: { state: 'ready', version: '4.0.0', failed: [], warnings: [], background: [], ...schema },
    runs: [{ app: 'core-api', version: '4.0.0', host: 'h', started_at: '2026-01-01T00:00:00Z', result: 'ready', executed: 5, failed: [] }],
});

describe('database schema card', () => {
    it('shows the statements of an upgrade that failed', () => {
        render(<SchemaCard info={info({ state: 'incomplete', reason: 'the upgrade is incomplete', failed: [{ statement: 'ALTER TABLE tags', error: 'lock timeout' }] })} />);
        expect(screen.getByText('the upgrade is incomplete')).toBeTruthy();
        expect(screen.getByText('ALTER TABLE tags')).toBeTruthy();
        expect(screen.getByText('lock timeout')).toBeTruthy();
    });

    it.each(['unmanaged', 'migrating', 'ready', 'incomplete', 'standby', 'newer'] as const)('has a sentence for the state %s', (state) => {
        const { container } = render(<SchemaCard info={info({ state })} />);
        expect(container.textContent).not.toContain('schema.state_');
    });

    it.each(['waiting', 'running', 'done', 'failed'] as const)('shows a background job that is %s', (state) => {
        const { container } = render(<SchemaCard info={info({ background: [{ name: 'index idx_a', state, detail: '40%' }] })} />);
        expect(container.textContent).toContain('index idx_a');
        expect(container.textContent).toContain('40%');
        expect(container.textContent).not.toContain('schema.job_');
    });
});
