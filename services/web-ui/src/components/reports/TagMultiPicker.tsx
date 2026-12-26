import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { X } from '@/components/icons';

import { Checkbox } from '@/components/ui/checkbox';
import { SearchInput } from '@/components/ui/filters';
import type { TagWithHierarchy } from '@/types/trend';
import { gatewayText } from '@/lib/forecastUi';
import { tagLabel } from './shared';

const placeOf = (x: TagWithHierarchy) => [x.site_name, x.gateway_name && gatewayText(x.gateway_name)].filter(Boolean).join(', ');

/**
 * Picks tags: the chosen ones (removable), a search box and the tags to add.
 * `browse` keeps the whole list in sight with a tick on each, for a page with
 * the room; without it the list appears while searching.
 */
export default function TagMultiPicker({ tags, value, onChange, max, browse = false }: {
    tags: TagWithHierarchy[];
    value: number[];
    onChange: (ids: number[]) => void;
    max?: number;
    browse?: boolean;
}) {
    const { t } = useTranslation();
    const [q, setQ] = useState('');
    const found = useMemo(() => {
        const s = q.trim().toLowerCase();
        return tags
            .filter((x) => browse || !value.includes(x.id))
            .filter((x) => !s || `${x.alias ?? ''} ${x.code} ${x.gateway_name ?? ''} ${x.site_name ?? ''}`.toLowerCase().includes(s));
    }, [tags, value, q, browse]);
    const matches = found.slice(0, browse ? 200 : 50);
    const full = max !== undefined && value.length >= max;
    const toggle = (id: number) => onChange(value.includes(id) ? value.filter((v) => v !== id) : [...value, id]);
    return (
        <div className="space-y-2">
            {value.length > 0 ? (
                <ul className="flex flex-wrap gap-1.5">
                    {value.map((id) => (
                        <li key={id} className="inline-flex h-7 min-w-0 items-center rounded-sm border bg-card pl-2 text-sm">
                            <span className="truncate">{tagLabel(tags, id)}</span>
                            <button type="button" aria-label={t('common.delete')} title={t('common.delete')}
                                className="grid h-full w-7 place-items-center text-muted-foreground hover:text-foreground"
                                onClick={() => onChange(value.filter((v) => v !== id))}>
                                <X size={16} />
                            </button>
                        </li>
                    ))}
                </ul>
            ) : !browse && <p className="text-sm text-muted-foreground">{t('scheduledReports.editor.no_tags')}</p>}
            {(browse || !full) && (
                <SearchInput value={q} onValueChange={setQ} placeholder={t('scheduledReports.editor.search_tags')} className="sm:w-80" />
            )}
            {(browse || (!full && q.trim() !== '')) && (
                <div className={browse ? 'max-h-64 divide-y overflow-auto rounded-md border' : 'max-h-44 divide-y overflow-auto rounded-md border sm:max-w-xl'}>
                    {matches.length === 0 ? (
                        <p className="p-3 text-sm text-muted-foreground">{t(tags.length === 0 ? 'reportsPage.no_tags' : 'scheduledReports.editor.no_match')}</p>
                    ) : matches.map((x) => (browse ? (
                        <label key={x.id} className="flex cursor-pointer items-center gap-3 px-3 py-2 text-sm hover:bg-muted/60 max-sm:min-h-11">
                            <Checkbox checked={value.includes(x.id)} disabled={full && !value.includes(x.id)} onCheckedChange={() => toggle(x.id)} />
                            <span className="min-w-0 flex-1 truncate">{x.alias || x.code}</span>
                            <span className="max-w-[45%] shrink-0 truncate text-xs text-muted-foreground">{placeOf(x)}</span>
                        </label>
                    ) : (
                        <button key={x.id} type="button" className="flex w-full items-center gap-3 px-3 py-1.5 text-left text-sm hover:bg-muted/60 max-sm:min-h-11"
                            onClick={() => { onChange([...value, x.id]); setQ(''); }}>
                            <span className="min-w-0 flex-1 truncate">{x.alias || x.code}</span>
                            <span className="max-w-[45%] shrink-0 truncate text-xs text-muted-foreground">{placeOf(x)}</span>
                        </button>
                    )))}
                    {found.length > matches.length && (
                        <p className="p-3 text-xs text-muted-foreground">{t('scheduledReports.editor.more_tags', { count: found.length - matches.length })}</p>
                    )}
                </div>
            )}
        </div>
    );
}
