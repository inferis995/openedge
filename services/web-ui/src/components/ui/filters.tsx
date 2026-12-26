// What stands above a list: search, filters, the view switch. One look and
// one height (36px, 40 and more under a finger) for every page that has them.
import { forwardRef, type ComponentPropsWithoutRef, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Search, X, type IconType } from '@/components/icons';
import { Input } from '@/components/ui/input';
import { cn } from '@/lib/utils';

/** The row of filters: it wraps, and on a phone the search takes the whole first line. */
export function Toolbar({ children, className }: { children: ReactNode; className?: string }) {
    return <div className={cn('flex flex-wrap items-center gap-2', className)} data-slot="toolbar">{children}</div>;
}

/** A search field: the lens, and a cross to empty it. */
export const SearchInput = forwardRef<HTMLInputElement, Omit<ComponentPropsWithoutRef<'input'>, 'value' | 'onChange'> & {
    value: string;
    onValueChange: (v: string) => void;
    /** On the wrapper: width and position. */
    className?: string;
}>(({ value, onValueChange, className, placeholder, ...props }, ref) => {
    const { t } = useTranslation();
    return (
        <div className={cn('relative w-full sm:w-64', className)}>
            <Search size={16} className="pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-muted-foreground" />
            <Input ref={ref} type="search" value={value} onChange={(e) => onValueChange(e.target.value)}
                placeholder={placeholder} aria-label={props['aria-label'] ?? placeholder}
                className="px-8 [&::-webkit-search-cancel-button]:hidden" {...props} />
            {value && (
                <button type="button" onClick={() => onValueChange('')} aria-label={t('common.clear_search')} title={t('common.clear_search')}
                    className="absolute right-0 top-0 flex h-full w-9 items-center justify-center text-muted-foreground hover:text-foreground">
                    <X size={16} />
                </button>
            )}
        </div>
    );
});
SearchInput.displayName = 'SearchInput';

/** A filter that is on or off, alone or in a group where several can be on. */
export function FilterChip({ pressed, onPressedChange, count, children, className, ...props }: {
    pressed: boolean;
    onPressedChange: (v: boolean) => void;
    /** How many rows it would leave. */
    count?: number;
    children: ReactNode;
} & Omit<ComponentPropsWithoutRef<'button'>, 'onClick' | 'children'>) {
    return (
        <button type="button" aria-pressed={pressed} onClick={() => onPressedChange(!pressed)}
            className={cn('inline-flex h-9 items-center gap-1.5 whitespace-nowrap rounded-md border px-2.5 text-sm transition-colors max-sm:h-10',
                pressed ? 'border-primary bg-primary/10 font-medium text-primary' : 'border-border bg-card text-foreground hover:bg-accent', className)}
            {...props}>
            {children}
            {count !== undefined && <span className={cn('tabular-nums', pressed ? '' : 'text-muted-foreground')}>{count}</span>}
        </button>
    );
}

/** One choice among a few, all in sight: a period, a view, a mode. */
export function Segmented<T extends string | number>({ value, onValueChange, options, label, className }: {
    value: T;
    onValueChange: (v: T) => void;
    options: { value: T; label: ReactNode; icon?: IconType; title?: string; disabled?: boolean }[];
    /** What is being chosen, for a screen reader. */
    label: string;
    className?: string;
}) {
    return (
        <div role="radiogroup" aria-label={label}
            className={cn('inline-flex h-9 max-w-full items-stretch overflow-x-auto rounded-md border border-input/80 bg-card [scrollbar-width:none] max-sm:h-10', className)}>
            {options.map((o) => {
                const on = o.value === value;
                return (
                    <button key={String(o.value)} type="button" role="radio" aria-checked={on} title={o.title} disabled={o.disabled}
                        aria-label={o.title && o.icon && !o.label ? o.title : undefined}
                        onClick={() => onValueChange(o.value)}
                        className={cn('inline-flex min-w-9 shrink-0 grow items-center justify-center gap-1.5 whitespace-nowrap border-r border-input/50 px-3 text-sm transition-colors last:border-r-0 focus-visible:-outline-offset-2 disabled:opacity-50',
                            on ? 'bg-primary font-medium text-primary-foreground' : 'hover:bg-accent')}>
                        {o.icon && <o.icon size={16} />}{o.label}
                    </button>
                );
            })}
        </div>
    );
}
