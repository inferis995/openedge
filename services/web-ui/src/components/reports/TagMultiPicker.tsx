import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { X } from '@/components/icons';

import { Input } from '@/components/ui/input';
import type { TagWithHierarchy } from '@/types/trend';
import { tagLabel } from './shared';

/**
 * Picks tags for a report section: the chosen ones as chips (removable), a
 * search box and the matching tags to add.
 */
export default function TagMultiPicker({ tags, value, onChange, max }: {
    tags: TagWithHierarchy[];
    value: number[];
    onChange: (ids: number[]) => void;
    max?: number;
}) {
    const { t } = useTranslation();
    const [q, setQ] = useState('');
    const matches = useMemo(() => {
        const s = q.trim().toLowerCase();
        return tags
            .filter((x) => !value.includes(x.id))
            .filter((x) => !s || `${x.alias ?? ''} ${x.code} ${x.gateway_name ?? ''} ${x.site_name ?? ''}`.toLowerCase().includes(s))
            .slice(0, 50);
    }, [tags, value, q]);
    const full = max !== undefined && value.length >= max;
    return (
        <div className="space-y-2">
            <div className="flex flex-wrap gap-1">
                {value.length === 0 && <span className="text-xs text-muted-foreground">{t('scheduledReports.editor.no_tags')}</span>}
                {value.map((id) => (
                    <span key={id} className="inline-flex items-center gap-1 rounded-md border bg-muted px-2 py-0.5 text-xs font-mono">
                        {tagLabel(tags, id)}
                        <button type="button" aria-label={t('common.delete')} onClick={() => onChange(value.filter((v) => v !== id))}>
                            <X size={16} />
                        </button>
                    </span>
                ))}
            </div>
            {!full && (
                <>
                    <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('scheduledReports.editor.search_tags')} className="h-8" />
                    {q.trim() !== '' && (
                        <div className="max-h-40 overflow-auto rounded-md border divide-y">
                            {matches.length === 0 ? (
                                <p className="p-2 text-xs text-muted-foreground">{t('scheduledReports.editor.no_match')}</p>
                            ) : matches.map((x) => (
                                <button key={x.id} type="button" className="flex w-full items-center gap-2 px-2 py-1 text-left text-xs hover:bg-muted/50"
                                    onClick={() => { onChange([...value, x.id]); setQ(''); }}>
                                    <span className="font-mono flex-1 truncate">{x.alias || x.code}</span>
                                    <span className="text-muted-foreground truncate">{[x.site_name, x.gateway_name].filter(Boolean).join(' / ')}</span>
                                </button>
                            ))}
                        </div>
                    )}
                </>
            )}
        </div>
    );
}
