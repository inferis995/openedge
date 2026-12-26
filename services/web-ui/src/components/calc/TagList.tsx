import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { SearchInput } from '@/components/ui/filters';
import { gatewayText } from '@/lib/forecastUi';
import { useCalcTags, type CalcTag } from './useCalcTags';

/** The tags to choose from, by search: inside a popover, one press picks. */
export function TagList({ onPick, excludeTagId }: { onPick: (tag: CalcTag) => void; excludeTagId?: number }) {
    const { t } = useTranslation();
    const tags = useCalcTags();
    const [search, setSearch] = useState('');
    const shown = useMemo(() => {
        const q = search.trim().toLowerCase();
        return tags
            .filter((tg) => tg.id !== excludeTagId)
            .filter((tg) => !q || (tg.alias ?? '').toLowerCase().includes(q) || tg.code.toLowerCase().includes(q)
                || String(tg.id) === q || (tg.area_name ?? '').toLowerCase().includes(q))
            .slice(0, 200);
    }, [tags, search, excludeTagId]);
    return (
        <>
            <div className="border-b p-2">
                <SearchInput autoFocus value={search} onValueChange={setSearch} placeholder={t('calcPage.search_tag')} className="sm:w-full" />
            </div>
            {/* A popover opened from a dialog: the page behind must not swallow the wheel. */}
            <ul className="max-h-72 divide-y overflow-y-auto overscroll-contain" onWheel={(e) => e.stopPropagation()} onTouchMove={(e) => e.stopPropagation()}>
                {shown.length === 0 && <li className="px-3 py-4 text-center text-sm text-muted-foreground">{t('calcPage.no_tag')}</li>}
                {shown.map((tg) => (
                    <li key={tg.id}>
                        <button type="button" onClick={() => onPick(tg)}
                            className="flex w-full items-baseline justify-between gap-3 px-3 py-1.5 text-left text-sm hover:bg-accent focus-visible:-outline-offset-2 max-sm:py-2.5">
                            <span className="min-w-0">
                                <span className="block truncate font-medium">{tg.alias || tg.code}</span>
                                <span className="block truncate text-xs text-muted-foreground">
                                    {[tg.site_name, tg.area_name, tg.gateway_name && gatewayText(tg.gateway_name)].filter(Boolean).join(', ')}
                                </span>
                            </span>
                            <span className="shrink-0 text-right text-xs text-muted-foreground">
                                <span className="block font-mono">t{tg.id}</span>
                                {tg.eu_unit && <span className="block">{tg.eu_unit}</span>}
                            </span>
                        </button>
                    </li>
                ))}
            </ul>
        </>
    );
}
