import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import '@/i18n';
import { QueryState } from './page-state';

describe('QueryState', () => {
    const view = (props: { isLoading: boolean; error?: unknown }) => <QueryState {...props} errorTitle="Not read" onRetry={() => undefined}>content</QueryState>;

    it('shows a skeleton, then the content', () => {
        const { container, rerender } = render(view({ isLoading: true }));
        expect(container.querySelector('[aria-busy]')).not.toBeNull();
        rerender(view({ isLoading: false }));
        expect(container.textContent).toBe('content');
    });

    it('keeps the error in sight while it is read again', () => {
        const { container, rerender } = render(view({ isLoading: false, error: new Error('down') }));
        expect(screen.getByRole('alert').textContent).toContain('Not read');
        rerender(view({ isLoading: true, error: null }));
        expect(screen.getByRole('alert').textContent).toContain('Not read');
        expect(screen.getByRole<HTMLButtonElement>('button').disabled).toBe(true);
        rerender(view({ isLoading: false }));
        expect(container.textContent).toBe('content');
        rerender(view({ isLoading: true }));
        expect(screen.queryByRole('alert')).toBeNull();
    });
});
