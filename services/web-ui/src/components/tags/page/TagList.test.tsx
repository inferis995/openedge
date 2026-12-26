import { afterEach, expect, it, vi } from 'vitest';
import { act, cleanup, render, screen, within } from '@testing-library/react';
import i18n from '@/i18n';
import type { LiveValue } from '@/hooks/useRealtime';
import type { Tag } from '@/types';
import { NEW_TAG } from '../tagFields';
import { TagList, type TagRowData } from './TagList';

const row = (live: LiveValue): TagRowData => ({
    tag: { ...NEW_TAG, id: 1, gateway_id: 1, code: '40001', alias: 'cella', created_at: '', rev: 1, forced_value: null, forced_until: null, forced_by: '', forced_reason: '', forced_at: null } as Tag,
    name: 'cella', live, ready: true, inAlarm: false, alarmRules: 0, selected: false,
});
const show = (live: LiveValue) => {
    render(<TagList rows={[row(live)]} show={() => true} defaultMaxS={600} selectable={false} onSelectAll={() => {}} onSelect={() => {}} sort="" onSort={() => {}} actions={() => []} onHistory={() => {}} />);
    return within(screen.getByRole('table'));
};

afterEach(() => vi.useRealTimers());

it('goes on counting for how long a value has been bad, also when nothing arrives any more', async () => {
    await i18n.changeLanguage('it');
    vi.useFakeTimers();
    const table = show({ value: 4, quality: 2, reason: 'comm_failure', timestamp: Date.now() - 290_000 });
    expect(table.getByText('da 4 min')).toBeTruthy();
    act(() => vi.advanceTimersByTime(16_000));
    expect(table.getByText('da 5 min')).toBeTruthy();
});

it('says how old a good value is, and since when a bad one is so', async () => {
    const at = Date.now() - 3 * 3_600_000;
    for (const [lang, quality, text] of [['it', 0, '3 h fa'], ['it', 2, 'da 3 h'], ['en', 0, '3 hr. ago'], ['en', 2, 'for 3 h']] as const) {
        await i18n.changeLanguage(lang);
        expect(show({ value: 4, quality, timestamp: at }).getByText(text)).toBeTruthy();
        cleanup();
    }
});
