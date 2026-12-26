import { forwardRef, type SelectHTMLAttributes } from 'react';
import { cn } from '@/lib/utils';

/**
 * The browser's own select with the look of ours: on a phone it opens the
 * system's wheel, and it copes with a list of two thousand tags. Width comes
 * from the caller (`w-full` in a form); height, border and arrow do not.
 */
export const NativeSelect = forwardRef<HTMLSelectElement, SelectHTMLAttributes<HTMLSelectElement>>(({ className, ...props }, ref) => (
    <select ref={ref}
        className={cn('h-9 max-w-full rounded-md border border-input bg-card pl-3 text-sm text-foreground focus:border-ring focus:outline-hidden focus:ring-1 focus:ring-ring disabled:cursor-not-allowed disabled:bg-muted disabled:opacity-70 aria-invalid:border-status-critical max-sm:h-11 max-sm:text-base', className)}
        {...props} />
));
NativeSelect.displayName = 'NativeSelect';
