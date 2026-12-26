import type { HistoryTag } from '@/api/history';
import { cn } from '@/lib/utils';

/** A tag as the chart shows it: the colour of its line, its name, its unit. */
export function PenName({ tag, color, unit = true, className }: {
    tag: Pick<HistoryTag, 'name' | 'path' | 'unit'>;
    color?: string;
    unit?: boolean;
    className?: string;
}) {
    return (
        <span className={cn('inline-flex min-w-0 max-w-full items-center gap-2', className)} title={tag.path ? `${tag.path} / ${tag.name}` : tag.name}>
            {color && <span className="h-3 w-1 shrink-0 rounded-sm" style={{ backgroundColor: color }} aria-hidden />}
            <span className="truncate font-medium">{tag.name}</span>
            {unit && tag.unit && <span className="shrink-0 font-normal text-muted-foreground">{tag.unit}</span>}
        </span>
    );
}
