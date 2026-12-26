import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import '@/i18n';
import { systemApi } from '@/api/system';
import HistoryRetentionCard from './HistoryRetentionCard';

vi.mock('@/api/system', () => ({ systemApi: { updateSettings: vi.fn().mockResolvedValue(undefined) } }));

const field = () => screen.getByRole('spinbutton');
const save = () => screen.getByRole('button', { name: /salva|save/i });

describe('history retention', () => {
    beforeEach(() => vi.mocked(systemApi.updateSettings).mockClear());

    it('saves a longer window straight away', async () => {
        render(<HistoryRetentionCard current="365" />);
        fireEvent.change(field(), { target: { value: '730' } });
        fireEvent.click(save());
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalledWith({ historian_retention_days: 730 }));
    });

    it.each([['365', '90'], ['0', '3650']])('asks before going from %s to %s days', async (from, to) => {
        render(<HistoryRetentionCard current={from} />);
        fireEvent.change(field(), { target: { value: to } });
        fireEvent.click(save());
        const dialog = await screen.findByRole('dialog');
        expect(systemApi.updateSettings).not.toHaveBeenCalled();
        fireEvent.click(dialog.querySelectorAll('button')[1]);
        await waitFor(() => expect(systemApi.updateSettings).toHaveBeenCalledWith({
            historian_retention_days: Number(to), confirm_retention_reduction: true,
        }));
    });

    it('cannot be saved while the current window is unknown', () => {
        render(<HistoryRetentionCard />);
        expect(field()).toHaveProperty('disabled', true);
        expect(save()).toHaveProperty('disabled', true);
    });
});
