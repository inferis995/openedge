import { useTranslation } from 'react-i18next';
import type { TagStorage } from '@/api/history';
import { Checkbox } from '@/components/ui/checkbox';
import { StatusBadge } from '@/components/ui/status-badge';
import { formatNumber } from '@/lib/historyFormat';
import { timeAgo } from '@/lib/relativeTime';
import { storageState, storageWords } from '@/lib/storageSettings';

/** The list on a phone: the settings in a sentence, instead of nine lines a tag. */
export function StorageCards({ rows, now, defaultMaxS, picked, onPick, onOpen }: {
    rows: TagStorage[];
    now: number;
    defaultMaxS: number;
    picked?: ReadonlySet<number>;
    onPick: (ids: number[], on: boolean) => void;
    onOpen: (tag: TagStorage) => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    return (
        <ul className="divide-y overflow-hidden rounded-lg border bg-card">
            {rows.map((r) => {
                const state = storageState(r, now, defaultMaxS);
                const facts = [
                    r.readings_24h > 0 && t('historyStorage.page.readings', { count: r.readings_24h, n: formatNumber(r.readings_24h, 0, lang) }),
                    r.last_at !== null && t('historyStorage.page.last', { ago: timeAgo(r.last_at, lang, now) }),
                ].filter(Boolean).join(', ');
                return (
                    <li key={r.id} className="flex items-start">
                        {picked && (
                            <label className="grid size-11 shrink-0 place-items-center">
                                <Checkbox checked={picked.has(r.id)} onCheckedChange={(on) => onPick([r.id], on)} aria-label={t('historyStorage.page.pick', { name: r.name })} />
                            </label>
                        )}
                        <button type="button" onClick={() => onOpen(r)} className={picked ? 'min-w-0 flex-1 py-2.5 pr-3 text-left' : 'min-w-0 flex-1 px-3 py-2.5 text-left'}>
                            <span className="flex items-center justify-between gap-2">
                                <span className="min-w-0 truncate font-medium">{r.name}</span>
                                {(state === 'never' || state === 'many' || state === 'silent') && <StatusBadge tone="warning">{t(`historyStorage.state.${state}`)}</StatusBadge>}
                            </span>
                            <span className="block truncate text-xs text-muted-foreground">{r.path}</span>
                            <span className="mt-1 block text-sm">{storageWords(r, r, defaultMaxS, lang, t)}</span>
                            {facts && <span className="block text-xs text-muted-foreground">{facts}</span>}
                        </button>
                    </li>
                );
            })}
        </ul>
    );
}
