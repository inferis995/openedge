import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import type { SynopticWidget } from '@/api/synoptics';
import { valueLabel } from '@/lib/format';
import { qualityLabel } from '@/lib/quality';
import { cn } from '@/lib/utils';
import type { TagWithHierarchy } from '@/types/trend';
import type { LiveValue } from './SynopticWidget';

/**
 * A page as a list of its readings, for a phone. Only what is tied to a tag:
 * pipes, texts and decoration carry no value and would be noise in a list.
 * An html widget has its tags in its bindings, so each tied property is a row
 * of its own.
 */
export function ReadingList({ widgets, tags, valueOf, className }: {
    widgets: SynopticWidget[];
    tags: TagWithHierarchy[];
    valueOf: (tagId: number) => LiveValue | undefined;
    className?: string;
}) {
    const { t } = useTranslation();
    const rows = useMemo(() => {
        const nameOf = (id: number) => tags.find((x) => x.id === id)?.alias || `Tag ${id}`;
        const out: { key: string; tagId: number; label: string; of?: string; unit: string; decimals: number }[] = [];
        for (const w of widgets) {
            if (w.type === 'html') {
                for (const b of (w.config?.bindings as { prop: string; tagId: number | null }[] | undefined) ?? []) {
                    if (b.tagId == null) continue;
                    out.push({ key: `${w.id}:${b.prop}`, tagId: b.tagId, label: w.label ? b.prop : nameOf(b.tagId), of: w.label || b.prop, unit: '', decimals: 2 });
                }
            } else if (w.tagId != null) {
                out.push({ key: w.id, tagId: w.tagId, label: w.label || nameOf(w.tagId), unit: w.config?.unit ?? '', decimals: w.config?.decimals ?? 1 });
            }
        }
        return out;
    }, [widgets, tags]);

    if (rows.length === 0) return <p className={cn('py-8 text-center text-sm text-muted-foreground', className)}>{t('synopticEditor.list_empty')}</p>;
    return (
        <dl className={cn('divide-y rounded-lg border bg-card', className)}>
            {rows.map((r) => {
                const live = valueOf(r.tagId);
                const v = live?.value;
                const text = v === undefined || v === null ? '–'
                    : valueLabel(tags.find((x) => x.id === r.tagId)?.value_labels, v)
                    ?? (typeof v === 'number' ? v.toFixed(r.decimals) : typeof v === 'boolean' ? t(v ? 'synopticWidget.on' : 'synopticWidget.off') : String(v));
                return (
                    <div key={r.key} className="flex items-center justify-between gap-3 px-4 py-3">
                        <dt className="min-w-0">
                            <span className="block truncate">{r.label}</span>
                            {r.of && <span className="block truncate text-xs text-muted-foreground">{r.of}</span>}
                        </dt>
                        <dd className={cn('shrink-0 text-right text-lg font-semibold tabular-nums', live?.quality !== 0 && 'text-muted-foreground')}>
                            {text}{r.unit && <span className="ml-1 text-sm font-normal text-muted-foreground">{r.unit}</span>}
                            {live?.reason === 'manual' && <span className="block text-xs font-medium text-status-warning">{qualityLabel(t, live.quality, live.reason)}</span>}
                        </dd>
                    </div>
                );
            })}
        </dl>
    );
}
